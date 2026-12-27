package router

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"ks-wholesale-api/internal/auth"
	"ks-wholesale-api/internal/config"
	"ks-wholesale-api/internal/handlers"
	"ks-wholesale-api/internal/mailer"
	"ks-wholesale-api/internal/middleware"
	"ks-wholesale-api/internal/repository"
)

const defaultMaxJSONBodyBytes int64 = 1 << 20 // 1 MB

func New(cfg config.Config, repos repository.Repositories) *gin.Engine {
	engine, _ := NewWithShutdown(cfg, repos)
	return engine
}

func NewWithShutdown(cfg config.Config, repos repository.Repositories) (*gin.Engine, func(context.Context)) {
	mailSender := mailer.NewResendMailer(cfg.ResendAPIKey, cfg.EmailFrom, cfg.Env)
	orderNotifier := mailer.NewOrderNotifier(mailSender, cfg.AdminNotifyEmail)
	return newWithDeps(cfg, repos, mailSender, orderNotifier), orderNotifier.Close
}

// NewWithMailer constructs the Gin engine using a custom mailer.Sender (used in tests).
func NewWithMailer(cfg config.Config, repos repository.Repositories, mailSender mailer.Sender) *gin.Engine {
	return newWithDeps(cfg, repos, mailSender, mailer.NewOrderNotifier(mailSender, cfg.AdminNotifyEmail))
}

func newWithDeps(cfg config.Config, repos repository.Repositories, mailSender mailer.Sender, orderNotifier *mailer.OrderNotifier) *gin.Engine {
	if cfg.Env == "production" {
		gin.SetMode(gin.ReleaseMode)
	}

	r := gin.New()
	_ = r.SetTrustedProxies(nil)
	r.Use(
		gin.Recovery(),
		middleware.AccessLog(cfg.Env),
		middleware.SecurityHeaders(cfg.Env),
		middleware.CORS(cfg.CORSOrigin),
	)

	jwtMgr := auth.NewJWTManager(cfg.JWTSecret, cfg.JWTTTL)

	authHandler := handlers.NewAuthHandler(repos.Users, repos.RefreshTokens, repos.Merchants, repos.Addresses, mailSender, jwtMgr, cfg.RefreshTTL, cfg.Env)
	productHandler := handlers.NewProductHandler(repos.Products, repos.Categories, repos.Offers, cfg.UploadDir)
	cartHandler := handlers.NewCartHandler(repos.Carts, repos.Products, repos.Users, repos.Merchants, repos.Offers)
	orderHandler := handlers.NewOrderHandler(repos.Orders, repos.Products, repos.Users, repos.Merchants, repos.Offers, repos.Addresses, repos.Carts, orderNotifier)
	merchantHandler := handlers.NewMerchantHandler(repos.Merchants, repos.Users, repos.Addresses)
	offerHandler := handlers.NewOfferHandler(repos.Offers, repos.Products, repos.Merchants, repos.Users)
	addressHandler := handlers.NewAddressHandler(repos.Addresses, repos.Users)

	otpSendLimiter := middleware.NewRateLimiter(10, time.Minute)
	authVerifyLimiter := middleware.NewRateLimiter(20, time.Minute)
	writeLimiter := middleware.NewRateLimiter(60, time.Minute)
	apiLimiter := middleware.NewRateLimiter(240, time.Minute)

	// Lightweight liveness probe for container orchestrators.
	r.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	if cfg.UploadDir != "" {
		r.Static("/uploads", cfg.UploadDir)
	}

	v1 := r.Group("/api/v1")
	v1.Use(middleware.RequestTimeout(cfg.RequestTimeout), middleware.OriginCSRFGuard(cfg.CORSOrigin), apiLimiter.LimitByIP(cfg.Env))
	{
		v1.GET("/health", func(c *gin.Context) {
			if repos.HealthCheck != nil {
				if err := repos.HealthCheck(); err != nil {
					c.JSON(http.StatusServiceUnavailable, gin.H{
						"status":  "degraded",
						"service": "ks-wholesale-api",
					})
					return
				}
			}
			c.JSON(http.StatusOK, gin.H{"status": "ok", "service": "ks-wholesale-api"})
		})

		authGroup := v1.Group("/auth")
		authGroup.Use(middleware.NoCache(), middleware.MaxBodyBytes(defaultMaxJSONBodyBytes))
		{
			authGroup.POST("/send-otp", otpSendLimiter.LimitByIP(cfg.Env), authHandler.SendOTP)
			authGroup.POST("/signup", authVerifyLimiter.LimitByIP(cfg.Env), authHandler.Signup)
			authGroup.POST("/login", authVerifyLimiter.LimitByIP(cfg.Env), authHandler.Login)
			authGroup.POST("/login-password", authVerifyLimiter.LimitByIP(cfg.Env), authHandler.LoginWithPassword)
			authGroup.POST("/reset-password", authVerifyLimiter.LimitByIP(cfg.Env), authHandler.ResetPassword)
			authGroup.POST("/refresh", authVerifyLimiter.LimitByIP(cfg.Env), authHandler.Refresh)
			authGroup.POST("/session", authVerifyLimiter.LimitByIP(cfg.Env), authHandler.Session)
			authGroup.POST("/logout", authHandler.Logout)
		}

		// Public catalog endpoints (OptionalAuth resolves persona/merchant special pricing when signed in)
		v1.GET("/categories", productHandler.ListCategories)
		v1.GET("/products", middleware.OptionalAuth(jwtMgr), productHandler.List)
		v1.GET("/products/:id", middleware.OptionalAuth(jwtMgr), productHandler.GetByID)

		// Authenticated user & merchant endpoints
		authed := v1.Group("")
		authed.Use(middleware.AuthRequired(jwtMgr), writeLimiter.LimitWritesByIP(cfg.Env), middleware.NoCache(), middleware.MaxBodyBytes(defaultMaxJSONBodyBytes))
		{
			authed.GET("/auth/me", authHandler.Me)
			authed.PATCH("/auth/me", authHandler.UpdateMe)
			authed.PATCH("/auth/password", authVerifyLimiter.LimitByIP(cfg.Env), authHandler.ChangePassword)
			authed.GET("/merchant/profile", merchantHandler.MyProfile)

			authed.GET("/addresses", addressHandler.ListMyAddresses)
			authed.POST("/addresses", addressHandler.CreateAddress)
			authed.PATCH("/addresses/:id", addressHandler.UpdateAddress)
			authed.PATCH("/addresses/:id/default", addressHandler.SetDefaultAddress)
			authed.DELETE("/addresses/:id", addressHandler.DeleteAddress)

			authed.GET("/cart", cartHandler.GetCart)
			authed.POST("/cart/items", cartHandler.AddItem)
			authed.PATCH("/cart/items", cartHandler.UpdateItem)
			authed.POST("/cart/merge", cartHandler.MergeCart)
			authed.DELETE("/cart/items/:productId", cartHandler.RemoveItem)
			authed.DELETE("/cart", cartHandler.ClearCart)

			authed.POST("/orders", orderHandler.PlaceUserOrder)
			authed.GET("/orders", orderHandler.ListMyOrders)
			authed.GET("/orders/:id", orderHandler.GetMyOrder)
		}

		// Admin-only endpoints
		admin := v1.Group("/admin")
		admin.Use(middleware.AuthRequired(jwtMgr), middleware.AdminRequired(), writeLimiter.LimitWritesByIP(cfg.Env), middleware.NoCache())
		{
			admin.POST("/uploads", productHandler.UploadImage)

			adminJSON := admin.Group("")
			adminJSON.Use(middleware.MaxBodyBytes(defaultMaxJSONBodyBytes))
			{
				adminJSON.GET("/overview", orderHandler.Overview)

				adminJSON.POST("/products", productHandler.Create)
				adminJSON.PATCH("/products/:id", productHandler.Update)
				adminJSON.DELETE("/products/:id", productHandler.Delete)

				adminJSON.GET("/orders", orderHandler.ListAdminOrders)
				adminJSON.POST("/orders", orderHandler.CreateAdminOrder)
				adminJSON.PATCH("/orders/:id/status", orderHandler.UpdateOrderStatus)

				adminJSON.GET("/merchants", merchantHandler.List)
				adminJSON.POST("/merchants", merchantHandler.Create)
				adminJSON.PATCH("/merchants/:id", merchantHandler.Update)
				adminJSON.GET("/merchants/:id/ledger", merchantHandler.ListLedger)
				adminJSON.POST("/merchants/:id/ledger", merchantHandler.RecordLedgerEntry)

				adminJSON.GET("/users", offerHandler.ListUsers)
				adminJSON.GET("/offers", offerHandler.List)
				adminJSON.POST("/offers", offerHandler.Create)
				adminJSON.PATCH("/offers/:id", offerHandler.Update)
				adminJSON.DELETE("/offers/:id", offerHandler.Delete)
			}
		}
	}

	return r
}
