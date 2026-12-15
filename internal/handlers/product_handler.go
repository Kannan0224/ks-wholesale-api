package handlers

import (
	"crypto/rand"
	"encoding/hex"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"ks-wholesale-api/internal/factory"
	"ks-wholesale-api/internal/middleware"
	"ks-wholesale-api/internal/models"
	"ks-wholesale-api/internal/repository"
)

const maxUploadBytes = 5 << 20 // 5 MB

var allowedImageMimes = map[string]string{
	"image/jpeg": ".jpg",
	"image/png":  ".png",
	"image/webp": ".webp",
	"image/gif":  ".gif",
}

type ProductHandler struct {
	products   repository.ProductRepository
	categories repository.CategoryRepository
	offers     repository.OfferRepository
	uploadDir  string
}

func NewProductHandler(
	products repository.ProductRepository,
	categories repository.CategoryRepository,
	offers repository.OfferRepository,
	uploadDir string,
) *ProductHandler {
	return &ProductHandler{
		products:   products,
		categories: categories,
		offers:     offers,
		uploadDir:  uploadDir,
	}
}

func (h *ProductHandler) ListCategories(c *gin.Context) {
	items, err := h.categories.List()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load categories"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (h *ProductHandler) List(c *gin.Context) {
	inStockOnly := c.Query("inStock") == "true"
	featured := c.Query("featured") == "true"

	items, err := h.products.List(repository.ProductFilter{
		Category:    c.Query("category"),
		Search:      c.Query("q"),
		InStockOnly: inStockOnly,
		Featured:    featured,
		SortBy:      c.DefaultQuery("sort", "popular"),
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load products"})
		return
	}

	viewer := viewerFromContext(c)
	if viewer.Authenticated {
		c.Header("Vary", "Authorization")
		c.Header("Cache-Control", "private, no-store")
	}
	var activeOffers []models.SpecialOffer
	if h.offers != nil {
		activeOffers, _ = h.offers.List(repository.OfferFilter{ActiveOnly: true})
	}
	resolved := make([]models.Product, len(items))
	for i, p := range items {
		resolved[i] = factory.ResolveProductForViewer(p, viewer, activeOffers)
	}

	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "50"))
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 50
	}

	total := len(resolved)
	start := (page - 1) * pageSize
	if start > total {
		start = total
	}
	end := start + pageSize
	if end > total {
		end = total
	}

	c.JSON(http.StatusOK, gin.H{
		"items":    resolved[start:end],
		"total":    total,
		"page":     page,
		"pageSize": pageSize,
	})
}

func (h *ProductHandler) GetByID(c *gin.Context) {
	item, err := h.products.FindByID(c.Param("id"))
	if err != nil {
		if err == repository.ErrNotFound {
			c.JSON(http.StatusNotFound, gin.H{"error": "product not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load product"})
		return
	}
	viewer := viewerFromContext(c)
	if viewer.Authenticated {
		c.Header("Vary", "Authorization")
		c.Header("Cache-Control", "private, no-store")
	}
	var activeOffers []models.SpecialOffer
	if h.offers != nil {
		activeOffers, _ = h.offers.List(repository.OfferFilter{ProductID: item.ID, ActiveOnly: true})
	}
	resolved := factory.ResolveProductForViewer(item, viewer, activeOffers)
	c.JSON(http.StatusOK, gin.H{"product": resolved})
}

type productVariantReq struct {
	ID            string              `json:"id" binding:"max=64"`
	PackUnit      string              `json:"packUnit" binding:"required,min=1,max=40"`
	UnitSize      string              `json:"unitSize" binding:"max=40"`
	SKU           string              `json:"sku" binding:"max=40"`
	MRP           float64             `json:"mrp" binding:"required,gt=0"`
	DiscountType  models.DiscountType `json:"discountType"`
	DiscountValue float64             `json:"discountValue" binding:"gte=0"`
	StockQty      int                 `json:"stockQty" binding:"gte=0,lte=1000000"`
	IsDefault     bool                `json:"isDefault"`
}

type upsertProductRequest struct {
	NameEn        string              `json:"nameEn" binding:"required,min=2,max=120"`
	NameTa        string              `json:"nameTa"`
	Brand         string              `json:"brand"`
	Category      string              `json:"category" binding:"required"`
	CategoryID    string              `json:"categoryId"`
	PackUnit      string              `json:"packUnit" binding:"max=40"`
	UnitSize      string              `json:"unitSize" binding:"max=40"`
	SKU           string              `json:"sku"`
	MRP           float64             `json:"mrp" binding:"gte=0"`
	DiscountType  models.DiscountType `json:"discountType"`
	DiscountValue float64             `json:"discountValue" binding:"gte=0"`
	LabelText     string              `json:"labelText" binding:"max=40"`
	LabelColor    models.LabelColor   `json:"labelColor"`
	ImageURL      string              `json:"imageUrl" binding:"required,max=500"`
	StockQty      int                 `json:"stockQty" binding:"gte=0,lte=1000000"`
	Featured      bool                `json:"featured"`
	Description   string              `json:"description" binding:"max=1000"`
	GSTSlab       int                 `json:"gstSlab" binding:"gte=0,lte=28"`
	HSN           string              `json:"hsn" binding:"max=20"`
	Variants      []productVariantReq `json:"variants" binding:"max=20"`
}

func buildProductInputFromReq(req upsertProductRequest, defaultBrand, defaultSKU string) (factory.ProductInput, string) {
	if !isSafeImageURL(req.ImageURL) {
		return factory.ProductInput{}, "imageUrl must be an https://, http://, or /uploads/ path"
	}

	variants := make([]models.ProductVariant, 0, len(req.Variants))
	if len(req.Variants) > 0 {
		for _, v := range req.Variants {
			pack := strings.TrimSpace(v.PackUnit)
			if pack == "" || v.MRP <= 0 {
				return factory.ProductInput{}, "each package size option requires a packUnit and mrp (>0)"
			}
			variants = append(variants, models.ProductVariant{
				ID:            strings.TrimSpace(v.ID),
				PackUnit:      pack,
				UnitSize:      strings.TrimSpace(v.UnitSize),
				SKU:           strings.TrimSpace(v.SKU),
				MRP:           v.MRP,
				DiscountType:  v.DiscountType,
				DiscountValue: v.DiscountValue,
				StockQty:      v.StockQty,
				IsDefault:     v.IsDefault,
			})
		}
	} else {
		if strings.TrimSpace(req.PackUnit) == "" || req.MRP <= 0 {
			return factory.ProductInput{}, "packUnit and mrp (>0) are required when no package size variants are provided"
		}
	}

	return factory.ProductInput{
		NameEn:        req.NameEn,
		NameTa:        req.NameTa,
		Brand:         defaultStr(req.Brand, defaultBrand),
		Category:      req.Category,
		CategoryID:    req.CategoryID,
		PackUnit:      req.PackUnit,
		UnitSize:      req.UnitSize,
		SKU:           defaultStr(req.SKU, defaultSKU),
		MRP:           req.MRP,
		DiscountType:  req.DiscountType,
		DiscountValue: req.DiscountValue,
		LabelText:     req.LabelText,
		LabelColor:    req.LabelColor,
		ImageURL:      req.ImageURL,
		StockQty:      req.StockQty,
		Featured:      req.Featured,
		Description:   req.Description,
		GSTSlab:       req.GSTSlab,
		HSN:           req.HSN,
		Variants:      variants,
	}, ""
}

func (h *ProductHandler) Create(c *gin.Context) {
	var req upsertProductRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid product fields: name, category, imageUrl, and pack size / pricing are required"})
		return
	}
	in, errMsg := buildProductInputFromReq(req, "KS Selected", "")
	if errMsg != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": errMsg})
		return
	}

	product := factory.BuildProduct(in)
	created, err := h.products.Create(product)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create product"})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"product": created})
}

func (h *ProductHandler) Update(c *gin.Context) {
	existing, err := h.products.FindByID(c.Param("id"))
	if err != nil {
		if err == repository.ErrNotFound {
			c.JSON(http.StatusNotFound, gin.H{"error": "product not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load product"})
		return
	}

	var req upsertProductRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid product payload"})
		return
	}
	in, errMsg := buildProductInputFromReq(req, existing.Brand, existing.SKU)
	if errMsg != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": errMsg})
		return
	}

	updated := factory.BuildProduct(in)
	updated.ID = existing.ID

	saved, err := h.products.Update(updated)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update product"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"product": saved})
}

func (h *ProductHandler) Delete(c *gin.Context) {
	if err := h.products.Delete(c.Param("id")); err != nil {
		if err == repository.ErrNotFound {
			c.JSON(http.StatusNotFound, gin.H{"error": "product not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete product"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"deleted": true})
}

// UploadImage safely validates MIME type via magic bytes and stores image files with random names.
func (h *ProductHandler) UploadImage(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxUploadBytes)
	file, _, err := c.Request.FormFile("image")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "image file (max 5MB) is required under field 'image'"})
		return
	}
	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, maxUploadBytes+1))
	if err != nil || len(data) > maxUploadBytes {
		c.JSON(http.StatusBadRequest, gin.H{"error": "image exceeds 5MB limit"})
		return
	}

	mimeType := http.DetectContentType(data)
	ext, ok := allowedImageMimes[mimeType]
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "only JPEG, PNG, WebP, or GIF images are allowed"})
		return
	}

	if err := os.MkdirAll(h.uploadDir, 0o750); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to prepare upload storage"})
		return
	}

	nameBytes := make([]byte, 12)
	if _, err := rand.Read(nameBytes); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to generate filename"})
		return
	}
	filename := hex.EncodeToString(nameBytes) + ext
	destPath := filepath.Join(h.uploadDir, filename)
	if err := os.WriteFile(destPath, data, 0o640); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save uploaded image"})
		return
	}

	c.JSON(http.StatusCreated, gin.H{
		"imageUrl": "/uploads/" + filename,
		"mimeType": mimeType,
	})
}

func defaultStr(v, fallback string) string {
	if strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return fallback
}

func isSafeImageURL(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsAny(trimmed, "\\\r\n") {
		return false
	}
	if strings.HasPrefix(trimmed, "/uploads/") {
		return !strings.Contains(trimmed, "..")
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return scheme == "https" || scheme == "http"
}

func viewerFromContext(c *gin.Context) factory.ViewerContext {
	uid := c.GetString(middleware.ContextUserIDKey)
	if uid == "" {
		return factory.ViewerContext{}
	}
	acctVal, _ := c.Get(middleware.ContextAccountTypeKey)
	acct, _ := acctVal.(models.AccountType)
	if acct == "" {
		acct = models.AccountTypeUser
	}
	return factory.ViewerContext{
		Authenticated: true,
		UserID:        uid,
		AccountType:   acct,
		MerchantID:    c.GetString(middleware.ContextMerchantIDKey),
	}
}
