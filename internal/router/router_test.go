package router_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"ks-wholesale-api/internal/config"
	"ks-wholesale-api/internal/factory"
	"ks-wholesale-api/internal/mailer"
	"ks-wholesale-api/internal/models"
	"ks-wholesale-api/internal/router"
)

func setupTestServer(t *testing.T) (http.Handler, *noopMailer) {
	t.Helper()
	cfg := config.Config{
		Env:        "development",
		JWTSecret:  "test-jwt-secret-for-unit-tests-only",
		CORSOrigin: "http://localhost:4200",
		StoreType:  "memory",
	}
	repos, err := factory.NewRepositoryFactory(cfg).Create()
	if err != nil {
		t.Fatalf("failed to create test repos: %v", err)
	}

	now := time.Now().UTC()
	_ = repos.Categories.Upsert(models.Category{ID: "cat-1", Slug: "salt-sugar", Label: "Salt & Spices", SortOrder: 1})
	_, _ = repos.Users.Create(models.User{
		ID: "usr-admin-test", Name: "Test Admin", Phone: "9999999999", Email: "admin@example.com", EmailVerified: true, Role: models.RoleAdmin, AccountType: models.AccountTypeUser, Language: "en", CreatedAt: now,
	})
	_, _ = repos.Users.Create(models.User{
		ID: "usr-user-test", Name: "Test User", Phone: "9876543210", Email: "user@example.com", EmailVerified: true, Role: models.RoleUser, AccountType: models.AccountTypeUser, Language: "en", CreatedAt: now,
	})
	prod := factory.BuildProduct(factory.ProductInput{
		NameEn: "Test Ponni Rice", Category: "Rice & Flours", PackUnit: "25kg Bag", MRP: 1450,
		DiscountType: models.DiscountPercent, DiscountValue: 10, ImageURL: "https://example.com/rice.jpg", StockQty: 50, Featured: true,
	})
	prod.ID = "prod-001"
	_, _ = repos.Products.Create(prod)

	m, _ := repos.Merchants.CreateWithOpeningDebt(models.Merchant{
		ID: "merch-test-1", BusinessName: "Test Super Market", OwnerName: "Owner", Phone: "9876501122", City: "Madurai", CreditLimit: 100000, Status: models.MerchantActive,
	}, 5000, "Opening", "usr-admin-test")
	_, _ = repos.Orders.Create(models.Order{
		MerchantID: m.ID, BuyerName: m.BusinessName, BuyerPhone: m.Phone, BuyerType: models.AccountTypeMerchant,
		Items: []models.OrderItem{{ProductID: prod.ID, SKU: prod.SKU, NameEn: prod.NameEn, PackUnit: prod.PackUnit, Qty: 2, MRP: prod.MRP, UnitPrice: prod.SellingPrice, LineTotal: prod.SellingPrice * 2}},
		ItemCount: 2, Subtotal: prod.SellingPrice * 2, Total: prod.SellingPrice * 2, PaymentMode: "debt", Status: models.OrderConfirmed, MonthKey: now.Format("2006-01"), CreatedAt: now,
	})

	mailMock := &noopMailer{}
	return router.NewWithMailer(cfg, repos, mailMock), mailMock
}

func doJSON(t *testing.T, h http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func loginWithMailOTP(t *testing.T, h http.Handler, mailer *noopMailer, phone string) string {
	t.Helper()
	otpRec := doJSON(t, h, http.MethodPost, "/api/v1/auth/send-otp", "", map[string]string{
		"phone":   phone,
		"purpose": "login",
	})
	if otpRec.Code != http.StatusOK {
		t.Fatalf("expected 200 send-otp for %s, got %d: %s", phone, otpRec.Code, otpRec.Body.String())
	}
	return loginAndGetToken(t, h, phone, mailer.code)
}

func loginAndGetToken(t *testing.T, h http.Handler, phone, otp string) string {
	t.Helper()
	rec := doJSON(t, h, http.MethodPost, "/api/v1/auth/login", "", map[string]string{
		"phone": phone,
		"otp":   otp,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 login for %s, got %d: %s", phone, rec.Code, rec.Body.String())
	}
	var resp struct {
		Token string      `json:"token"`
		User  models.User `json:"user"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.Token == "" {
		t.Fatalf("missing jwt token in login response: %s", rec.Body.String())
	}
	return resp.Token
}

func TestGuestBrowseAndCheckoutRequiresJWT(t *testing.T) {
	h, _ := setupTestServer(t)

	catRec := doJSON(t, h, http.MethodGet, "/api/v1/categories", "", nil)
	if catRec.Code != http.StatusOK {
		t.Fatalf("guest category list failed: %d", catRec.Code)
	}

	prodRec := doJSON(t, h, http.MethodGet, "/api/v1/products", "", nil)
	if prodRec.Code != http.StatusOK {
		t.Fatalf("guest product list failed: %d", prodRec.Code)
	}

	orderRec := doJSON(t, h, http.MethodPost, "/api/v1/orders", "", map[string]any{
		"items":       []map[string]any{{"productId": "prod-001", "qty": 1}},
		"paymentMode": "upi",
	})
	if orderRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when placing order without JWT, got %d", orderRec.Code)
	}
}

func TestCustomerSignupAndCheckoutFlow(t *testing.T) {
	h, mailMock := setupTestServer(t)

	otpRec := doJSON(t, h, http.MethodPost, "/api/v1/auth/send-otp", "", map[string]string{
		"phone":   "9812345678",
		"email":   "kavitha@gmail.com",
		"purpose": "signup",
	})
	if otpRec.Code != http.StatusOK {
		t.Fatalf("send-otp failed: %d %s", otpRec.Code, otpRec.Body.String())
	}

	signupRec := doJSON(t, h, http.MethodPost, "/api/v1/auth/signup", "", map[string]string{
		"name":     "Kavitha S",
		"phone":    "9812345678",
		"email":    "kavitha@gmail.com",
		"password": "Password@123",
		"city":     "Coimbatore",
		"otp":      mailMock.code,
	})
	if signupRec.Code != http.StatusCreated {
		t.Fatalf("signup failed: %d %s", signupRec.Code, signupRec.Body.String())
	}
	var signupResp struct {
		Token string      `json:"token"`
		User  models.User `json:"user"`
	}
	_ = json.Unmarshal(signupRec.Body.Bytes(), &signupResp)
	if signupResp.User.Role != models.RoleUser {
		t.Fatalf("expected role user, got %s", signupResp.User.Role)
	}

	orderRec := doJSON(t, h, http.MethodPost, "/api/v1/orders", signupResp.Token, map[string]any{
		"items":       []map[string]any{{"productId": "prod-001", "qty": 2}},
		"paymentMode": "upi",
	})
	if orderRec.Code != http.StatusCreated {
		t.Fatalf("user order failed: %d %s", orderRec.Code, orderRec.Body.String())
	}

	adminForbidden := doJSON(t, h, http.MethodGet, "/api/v1/admin/merchants", signupResp.Token, nil)
	if adminForbidden.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for user hitting admin endpoint, got %d", adminForbidden.Code)
	}
}

func TestAdminProductMonthlyOrdersAndMerchantDebt(t *testing.T) {
	h, mailMock := setupTestServer(t)
	adminToken := loginWithMailOTP(t, h, mailMock, "9999999999")

	prodRec := doJSON(t, h, http.MethodPost, "/api/v1/admin/products", adminToken, map[string]any{
		"nameEn":        "Organic Jaggery Powder",
		"category":      "Salt & Spices",
		"packUnit":      "2kg Pack",
		"mrp":           300,
		"discountType":  "percent",
		"discountValue": 20,
		"labelText":     "Festival Special",
		"labelColor":    "emerald",
		"imageUrl":      "https://example.com/jaggery.jpg",
		"stockQty":      50,
		"featured":      true,
	})
	if prodRec.Code != http.StatusCreated {
		t.Fatalf("admin create product failed: %d %s", prodRec.Code, prodRec.Body.String())
	}
	var prodResp struct {
		Product models.Product `json:"product"`
	}
	_ = json.Unmarshal(prodRec.Body.Bytes(), &prodResp)
	if prodResp.Product.SellingPrice != 240 || prodResp.Product.DiscountPercent != 20 {
		t.Fatalf("unexpected discount calculation: price=%v pct=%v", prodResp.Product.SellingPrice, prodResp.Product.DiscountPercent)
	}

	thisMonth := time.Now().UTC().Format("2006-01")
	ordersRec := doJSON(t, h, http.MethodGet, "/api/v1/admin/orders?month="+thisMonth+"&buyerType=merchant", adminToken, nil)
	if ordersRec.Code != http.StatusOK {
		t.Fatalf("admin monthly orders failed: %d", ordersRec.Code)
	}
	var ordersResp struct {
		Items []models.Order `json:"items"`
	}
	_ = json.Unmarshal(ordersRec.Body.Bytes(), &ordersResp)
	if len(ordersResp.Items) == 0 {
		t.Fatalf("expected merchant orders for %s", thisMonth)
	}
	for _, o := range ordersResp.Items {
		if o.BuyerType != models.AccountTypeMerchant {
			t.Fatalf("expected merchant buyerType, got %s", o.BuyerType)
		}
	}

	merchRec := doJSON(t, h, http.MethodPost, "/api/v1/admin/merchants", adminToken, map[string]any{
		"businessName": "Annamalai Traders",
		"ownerName":    "Annamalai",
		"phone":        "9876509988",
		"city":         "Salem",
		"creditLimit":  100000,
		"openingDebt":  12500,
		"notes":        "Opening credit balance",
	})
	if merchRec.Code != http.StatusCreated {
		t.Fatalf("create merchant failed: %d %s", merchRec.Code, merchRec.Body.String())
	}
	var merchResp struct {
		Merchant models.Merchant `json:"merchant"`
	}
	_ = json.Unmarshal(merchRec.Body.Bytes(), &merchResp)
	if merchResp.Merchant.OutstandingDebt != 12500 {
		t.Fatalf("expected opening debt 12500, got %v", merchResp.Merchant.OutstandingDebt)
	}

	payRec := doJSON(t, h, http.MethodPost, "/api/v1/admin/merchants/"+merchResp.Merchant.ID+"/ledger", adminToken, map[string]any{
		"type":   "payment",
		"amount": 2500,
		"note":   "UPI payment",
	})
	if payRec.Code != http.StatusCreated {
		t.Fatalf("record payment failed: %d %s", payRec.Code, payRec.Body.String())
	}
	var payResp struct {
		Merchant models.Merchant `json:"merchant"`
	}
	_ = json.Unmarshal(payRec.Body.Bytes(), &payResp)
	if payResp.Merchant.OutstandingDebt != 10000 {
		t.Fatalf("expected debt 10000 after 2500 payment, got %v", payResp.Merchant.OutstandingDebt)
	}
}

func TestSecurityValidationAndInventoryBypassPrevention(t *testing.T) {
	// 1. Production config must reject weak/missing JWT secret and wildcard CORS.
	badProd := config.Config{Env: "production", JWTSecret: "short", CORSOrigin: "https://shop.example.com", StoreType: "memory"}
	if err := badProd.ValidateForServer(); err == nil {
		t.Fatalf("expected production config with short JWT_SECRET to fail validation")
	}
	wildcardProd := config.Config{
		Env:        "production",
		JWTSecret:  "0123456789abcdef0123456789abcdef",
		CORSOrigin: "*",
		StoreType:  "memory",
	}
	if err := wildcardProd.ValidateForServer(); err == nil {
		t.Fatalf("expected production config with wildcard CORS to fail validation")
	}

	// 1b. Production config must also require explicit CORS_ORIGIN.
	noCORSProd := config.Config{
		Env:       "production",
		JWTSecret: "0123456789abcdef0123456789abcdef",
		StoreType: "memory",
	}
	if err := noCORSProd.ValidateForServer(); err == nil {
		t.Fatalf("expected production config without CORS_ORIGIN to fail validation")
	}

	// 2. RedactURI masks credentials.
	redacted := config.RedactURI("postgresql://adminuser:supersecret@ep-demo.example.com/neondb?sslmode=require")
	if bytes.Contains([]byte(redacted), []byte("supersecret")) {
		t.Fatalf("RedactURI leaked password: %s", redacted)
	}

	// 3. Duplicate productId in same order must not bypass stock limit or drive negative stock.
	h, mailMock := setupTestServer(t)
	otpRec := doJSON(t, h, http.MethodPost, "/api/v1/auth/send-otp", "", map[string]string{
		"phone":   "9811112222",
		"email":   "buyer9811@gmail.com",
		"purpose": "signup",
	})
	if otpRec.Code != http.StatusOK {
		t.Fatalf("send-otp failed: %d %s", otpRec.Code, otpRec.Body.String())
	}
	signupRec := doJSON(t, h, http.MethodPost, "/api/v1/auth/signup", "", map[string]string{
		"name":     "Buyer",
		"phone":    "9811112222",
		"email":    "buyer9811@gmail.com",
		"password": "Password@123",
		"otp":      mailMock.code,
	})
	var signupResp struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(signupRec.Body.Bytes(), &signupResp)

	// prod-001 has StockQty=50. Requesting 30 + 30 = 60 in one order must fail and keep stock intact.
	dupRec := doJSON(t, h, http.MethodPost, "/api/v1/orders", signupResp.Token, map[string]any{
		"items": []map[string]any{
			{"productId": "prod-001", "qty": 30},
			{"productId": "prod-001", "qty": 30},
		},
		"paymentMode": "upi",
	})
	if dupRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for duplicate productId exceeding stock, got %d: %s", dupRec.Code, dupRec.Body.String())
	}

	// Verify stock is still 50 by placing a valid order of 50.
	validRec := doJSON(t, h, http.MethodPost, "/api/v1/orders", signupResp.Token, map[string]any{
		"items":       []map[string]any{{"productId": "prod-001", "qty": 50}},
		"paymentMode": "upi",
	})
	if validRec.Code != http.StatusCreated {
		t.Fatalf("expected stock=50 to still be available after failed order, got %d: %s", validRec.Code, validRec.Body.String())
	}

	// 4. Reject unsafe imageUrl schemes (XSS vector).
	adminToken := loginWithMailOTP(t, h, mailMock, "9999999999")
	badProdRec := doJSON(t, h, http.MethodPost, "/api/v1/admin/products", adminToken, map[string]any{
		"nameEn": "XSS Test", "category": "Salt & Spices", "packUnit": "1kg",
		"mrp": 100, "imageUrl": "javascript:alert(1)", "stockQty": 10,
	})
	if badProdRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for javascript: imageUrl, got %d", badProdRec.Code)
	}
}

type noopMailer struct {
	sentTo     string
	code       string
	orderCount int
}

func (m *noopMailer) SendOTP(toEmail, code, _ string) error {
	m.sentTo = toEmail
	m.code = code
	return nil
}

func (m *noopMailer) SendAdminOrderAlert(_ string, _ models.Order) error {
	m.orderCount++
	return nil
}

func TestProductionOTPAndCORSBehavior(t *testing.T) {
	cfg := config.Config{
		Env:        "production",
		JWTSecret:  "0123456789abcdef0123456789abcdef",
		CORSOrigin: "https://shop.kswholesale.in,https://app.example.com",
		StoreType:  "memory",
	}
	if err := cfg.ValidateForServer(); err != nil {
		t.Fatalf("valid production config failed: %v", err)
	}
	repos, err := factory.NewRepositoryFactory(cfg).Create()
	if err != nil {
		t.Fatalf("create repos: %v", err)
	}
	_, _ = repos.Users.Create(models.User{
		ID: "usr-admin-prod", Name: "Admin", Phone: "9999999999", Email: "admin@kswholesale.in", Role: models.RoleAdmin, AccountType: models.AccountTypeUser, Language: "en",
	})
	mailMock := &noopMailer{}
	h := router.NewWithMailer(cfg, repos, mailMock)

	// In production, send-otp must NOT expose devOtp.
	otpRec := doJSON(t, h, http.MethodPost, "/api/v1/auth/send-otp", "", map[string]string{"phone": "9999999999"})
	if otpRec.Code != http.StatusOK {
		t.Fatalf("send-otp failed: %d", otpRec.Code)
	}
	if bytes.Contains(otpRec.Body.Bytes(), []byte("devOtp")) {
		t.Fatalf("production send-otp leaked devOtp: %s", otpRec.Body.String())
	}
	if mailMock.sentTo != "admin@kswholesale.in" || len(mailMock.code) != 6 {
		t.Fatalf("expected OTP emailed to admin@kswholesale.in, got %+v", mailMock)
	}

	// In production, hardcoded dev OTP 999999 must NOT authenticate.
	loginRec := doJSON(t, h, http.MethodPost, "/api/v1/auth/login", "", map[string]string{
		"phone": "9999999999",
		"otp":   "999999",
	})
	if loginRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for hardcoded dev OTP in production, got %d", loginRec.Code)
	}

	// CORS must NOT reflect untrusted origin.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	req.Header.Set("Origin", "https://evil.example.com")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if acao := rec.Header().Get("Access-Control-Allow-Origin"); acao != "" {
		t.Fatalf("expected empty Access-Control-Allow-Origin for untrusted origin, got %q", acao)
	}

	// CORS allows configured origins with Vary: Origin.
	for _, allowed := range []string{"https://shop.kswholesale.in", "https://app.example.com"} {
		req2 := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
		req2.Header.Set("Origin", allowed)
		rec2 := httptest.NewRecorder()
		h.ServeHTTP(rec2, req2)
		if acao := rec2.Header().Get("Access-Control-Allow-Origin"); acao != allowed {
			t.Fatalf("expected allowlisted origin %q, got %q", allowed, acao)
		}
	}
}

func TestMerchantPersonaAndScopedSpecialOffers(t *testing.T) {
	h, mailMock := setupTestServer(t)
	adminToken := loginWithMailOTP(t, h, mailMock, "9999999999")

	// 1. Admin creates two merchants; login user accounts are auto-provisioned.
	m1Rec := doJSON(t, h, http.MethodPost, "/api/v1/admin/merchants", adminToken, map[string]any{
		"businessName": "Kaveri Mart", "ownerName": "Kaveri", "phone": "9876502233", "email": "kaveri@example.com",
		"city": "Madurai", "creditLimit": 10000, "openingDebt": 2000,
	})
	if m1Rec.Code != http.StatusCreated {
		t.Fatalf("create merchant 1 failed: %d %s", m1Rec.Code, m1Rec.Body.String())
	}
	var m1Resp struct {
		Merchant models.Merchant `json:"merchant"`
	}
	_ = json.Unmarshal(m1Rec.Body.Bytes(), &m1Resp)

	m2Rec := doJSON(t, h, http.MethodPost, "/api/v1/admin/merchants", adminToken, map[string]any{
		"businessName": "Chola Stores", "ownerName": "Chola", "phone": "9876504455", "email": "chola@example.com",
		"city": "Trichy", "creditLimit": 10000, "openingDebt": 0,
	})
	if m2Rec.Code != http.StatusCreated {
		t.Fatalf("create merchant 2 failed: %d %s", m2Rec.Code, m2Rec.Body.String())
	}

	// 2. Admin creates a global_merchant offer (20% off MRP 1450 => 1160) and a specific_merchant fixed price (1050) for M1.
	gmRec := doJSON(t, h, http.MethodPost, "/api/v1/admin/offers", adminToken, map[string]any{
		"productId": "prod-001", "scope": "global_merchant", "pricingMode": "percent",
		"value": 20, "labelText": "Merchant 20% OFF", "labelColor": "navy",
	})
	if gmRec.Code != http.StatusCreated {
		t.Fatalf("create global_merchant offer failed: %d %s", gmRec.Code, gmRec.Body.String())
	}

	smRec := doJSON(t, h, http.MethodPost, "/api/v1/admin/offers", adminToken, map[string]any{
		"productId": "prod-001", "scope": "specific_merchant", "targetId": m1Resp.Merchant.ID,
		"pricingMode": "fixed_price", "value": 1050, "labelText": "VIP Mart Rate", "labelColor": "emerald",
	})
	if smRec.Code != http.StatusCreated {
		t.Fatalf("create specific_merchant offer failed: %d %s", smRec.Code, smRec.Body.String())
	}

	// 3. Guest still sees standard global_user price (1305 = 10% off 1450).
	guestProd := doJSON(t, h, http.MethodGet, "/api/v1/products/prod-001", "", nil)
	var guestResp struct {
		Product models.Product `json:"product"`
	}
	_ = json.Unmarshal(guestProd.Body.Bytes(), &guestResp)
	if guestResp.Product.SellingPrice != 1305 || guestResp.Product.IsSpecialOffer {
		t.Fatalf("expected guest price 1305 without special offer, got %v (special=%v)", guestResp.Product.SellingPrice, guestResp.Product.IsSpecialOffer)
	}

	// 4. Merchant 1 logs in via OTP and sees specific_merchant rate (1050) + Cache-Control private.
	m1Token := loginWithMailOTP(t, h, mailMock, "9876502233")

	m1Prod := doJSON(t, h, http.MethodGet, "/api/v1/products/prod-001", m1Token, nil)
	if cc := m1Prod.Header().Get("Cache-Control"); cc != "private, no-store" {
		t.Fatalf("expected Cache-Control private, no-store for personalized catalog, got %q", cc)
	}
	var m1ProdResp struct {
		Product models.Product `json:"product"`
	}
	_ = json.Unmarshal(m1Prod.Body.Bytes(), &m1ProdResp)
	if m1ProdResp.Product.SellingPrice != 1050 || m1ProdResp.Product.AppliedOfferScope != models.OfferScopeSpecificMerchant {
		t.Fatalf("expected M1 price 1050 (specific_merchant), got %v (%s)", m1ProdResp.Product.SellingPrice, m1ProdResp.Product.AppliedOfferScope)
	}

	// 5. Merchant 2 logs in via OTP and sees global_merchant rate (1160).
	m2Token := loginWithMailOTP(t, h, mailMock, "9876504455")

	m2Prod := doJSON(t, h, http.MethodGet, "/api/v1/products/prod-001", m2Token, nil)
	var m2ProdResp struct {
		Product models.Product `json:"product"`
	}
	_ = json.Unmarshal(m2Prod.Body.Bytes(), &m2ProdResp)
	if m2ProdResp.Product.SellingPrice != 1160 || m2ProdResp.Product.AppliedOfferScope != models.OfferScopeGlobalMerchant {
		t.Fatalf("expected M2 price 1160 (global_merchant), got %v (%s)", m2ProdResp.Product.SellingPrice, m2ProdResp.Product.AppliedOfferScope)
	}

	// 6. Standard user cannot use debt paymentMode or access /merchant/profile.
	userToken := loginWithMailOTP(t, h, mailMock, "9876543210")
	profForbid := doJSON(t, h, http.MethodGet, "/api/v1/merchant/profile", userToken, nil)
	if profForbid.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for user hitting /merchant/profile, got %d", profForbid.Code)
	}
	debtForbid := doJSON(t, h, http.MethodPost, "/api/v1/orders", userToken, map[string]any{
		"items":       []map[string]any{{"productId": "prod-001", "qty": 1}},
		"paymentMode": "debt",
	})
	if debtForbid.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for user placing debt order, got %d", debtForbid.Code)
	}

	// 7. Merchant 1 places a debt order of qty 2 at authoritative rate 1050 => 2100 (new debt = 2000 + 2100 = 4100 <= 10000).
	ordRec := doJSON(t, h, http.MethodPost, "/api/v1/orders", m1Token, map[string]any{
		"items":       []map[string]any{{"productId": "prod-001", "qty": 2}},
		"paymentMode": "debt",
	})
	if ordRec.Code != http.StatusCreated {
		t.Fatalf("merchant debt order failed: %d %s", ordRec.Code, ordRec.Body.String())
	}
	var ordResp struct {
		Order models.Order `json:"order"`
	}
	_ = json.Unmarshal(ordRec.Body.Bytes(), &ordResp)
	if ordResp.Order.Total != 2100 || ordResp.Order.BuyerType != models.AccountTypeMerchant {
		t.Fatalf("expected merchant order total 2100, got %v (buyerType=%s)", ordResp.Order.Total, ordResp.Order.BuyerType)
	}

	// Verify /merchant/profile reflects updated debt 4100.
	profRec := doJSON(t, h, http.MethodGet, "/api/v1/merchant/profile", m1Token, nil)
	if profRec.Code != http.StatusOK {
		t.Fatalf("merchant profile failed: %d %s", profRec.Code, profRec.Body.String())
	}
	var profResp struct {
		Merchant models.MerchantSummary `json:"merchant"`
	}
	_ = json.Unmarshal(profRec.Body.Bytes(), &profResp)
	if profResp.Merchant.OutstandingDebt != 4100 {
		t.Fatalf("expected updated debt 4100, got %v", profResp.Merchant.OutstandingDebt)
	}
}

func TestMultiAddressLifecycle(t *testing.T) {
	h, mailMock := setupTestServer(t)

	otpRec := doJSON(t, h, http.MethodPost, "/api/v1/auth/send-otp", "", map[string]string{
		"phone":   "9822223333",
		"email":   "karthik@gmail.com",
		"purpose": "signup",
	})
	if otpRec.Code != http.StatusOK {
		t.Fatalf("send-otp failed: %d %s", otpRec.Code, otpRec.Body.String())
	}

	signupRec := doJSON(t, h, http.MethodPost, "/api/v1/auth/signup", "", map[string]string{
		"name":     "Karthik Raja",
		"phone":    "9822223333",
		"email":    "karthik@gmail.com",
		"password": "Password@123",
		"address":  "12 Gandhi Road",
		"city":     "Madurai",
		"state":    "Tamil Nadu",
		"country":  "India",
		"pincode":  "625001",
		"otp":      mailMock.code,
	})
	if signupRec.Code != http.StatusCreated {
		t.Fatalf("signup failed: %d %s", signupRec.Code, signupRec.Body.String())
	}
	var authResp struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(signupRec.Body.Bytes(), &authResp)
	token := authResp.Token

	// 1. Signup auto-creates Primary default address.
	listRec := doJSON(t, h, http.MethodGet, "/api/v1/addresses", token, nil)
	if listRec.Code != http.StatusOK {
		t.Fatalf("list addresses failed: %d %s", listRec.Code, listRec.Body.String())
	}
	var listResp struct {
		Items []models.UserAddress `json:"items"`
	}
	_ = json.Unmarshal(listRec.Body.Bytes(), &listResp)
	if len(listResp.Items) != 1 || !listResp.Items[0].IsDefault || listResp.Items[0].City != "Madurai" {
		t.Fatalf("expected 1 default Madurai address after signup, got %+v", listResp.Items)
	}
	firstID := listResp.Items[0].ID

	// 2. Create second address ("Warehouse").
	createRec := doJSON(t, h, http.MethodPost, "/api/v1/addresses", token, map[string]any{
		"label":       "Warehouse",
		"addressLine": "Plot 7 Kappalur Yard",
		"city":        "Tirumangalam",
		"state":       "Tamil Nadu",
		"country":     "India",
		"pincode":     "625706",
	})
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create address failed: %d %s", createRec.Code, createRec.Body.String())
	}
	var createResp struct {
		Address models.UserAddress `json:"address"`
	}
	_ = json.Unmarshal(createRec.Body.Bytes(), &createResp)
	secondID := createResp.Address.ID
	if createResp.Address.IsDefault {
		t.Fatalf("expected second address not to auto-override default")
	}

	// 3. Set second address as default and verify /auth/me reflects it.
	defRec := doJSON(t, h, http.MethodPatch, "/api/v1/addresses/"+secondID+"/default", token, nil)
	if defRec.Code != http.StatusOK {
		t.Fatalf("set default failed: %d %s", defRec.Code, defRec.Body.String())
	}
	meRec := doJSON(t, h, http.MethodGet, "/api/v1/auth/me", token, nil)
	var meResp struct {
		User models.User `json:"user"`
	}
	_ = json.Unmarshal(meRec.Body.Bytes(), &meResp)
	if meResp.User.City != "Tirumangalam" || meResp.User.Pincode != "625706" {
		t.Fatalf("expected /auth/me synced to Tirumangalam, got %+v", meResp.User)
	}

	// 4. Place order using selected addressId.
	ordRec := doJSON(t, h, http.MethodPost, "/api/v1/orders", token, map[string]any{
		"items":       []map[string]any{{"productId": "prod-001", "qty": 1}},
		"paymentMode": "cod",
		"addressId":   firstID,
	})
	if ordRec.Code != http.StatusCreated {
		t.Fatalf("place order with addressId failed: %d %s", ordRec.Code, ordRec.Body.String())
	}
	var ordResp struct {
		Order models.Order `json:"order"`
	}
	_ = json.Unmarshal(ordRec.Body.Bytes(), &ordResp)
	if ordResp.Order.DeliveryAddress.AddressLine != "12 Gandhi Road" || ordResp.Order.DeliveryAddress.City != "Madurai" {
		t.Fatalf("expected order delivery address from firstID, got %+v", ordResp.Order.DeliveryAddress)
	}

	// 5. Delete current default (secondID) and confirm firstID is promoted back to default.
	delRec := doJSON(t, h, http.MethodDelete, "/api/v1/addresses/"+secondID, token, nil)
	if delRec.Code != http.StatusOK {
		t.Fatalf("delete address failed: %d %s", delRec.Code, delRec.Body.String())
	}
	afterList := doJSON(t, h, http.MethodGet, "/api/v1/addresses", token, nil)
	var afterResp struct {
		Items []models.UserAddress `json:"items"`
	}
	_ = json.Unmarshal(afterList.Body.Bytes(), &afterResp)
	if len(afterResp.Items) != 1 || afterResp.Items[0].ID != firstID || !afterResp.Items[0].IsDefault {
		t.Fatalf("expected firstID promoted back to default, got %+v", afterResp.Items)
	}
}

func TestGmailOTPAndPasswordAuthFlow(t *testing.T) {
	h, mailMock := setupTestServer(t)

	// 1. Signup OTP sent to explicit Gmail address (OTP is never echoed in HTTP JSON).
	otpRec := doJSON(t, h, http.MethodPost, "/api/v1/auth/send-otp", "", map[string]string{
		"phone":   "9855556666",
		"email":   "sundar.ks@gmail.com",
		"purpose": "signup",
	})
	if otpRec.Code != http.StatusOK {
		t.Fatalf("signup send-otp failed: %d %s", otpRec.Code, otpRec.Body.String())
	}
	if bytes.Contains(otpRec.Body.Bytes(), []byte("devOtp")) {
		t.Fatalf("send-otp must never expose devOtp: %s", otpRec.Body.String())
	}
	var otpResp struct {
		MaskedEmail string `json:"maskedEmail"`
		Delivery    string `json:"delivery"`
	}
	_ = json.Unmarshal(otpRec.Body.Bytes(), &otpResp)
	if otpResp.Delivery != "email" || otpResp.MaskedEmail != "su***@gmail.com" {
		t.Fatalf("expected masked email delivery response, got %+v", otpResp)
	}

	// 2. Complete signup with password.
	signupRec := doJSON(t, h, http.MethodPost, "/api/v1/auth/signup", "", map[string]string{
		"name":     "Sundar M",
		"phone":    "9855556666",
		"email":    "sundar.ks@gmail.com",
		"password": "StrongPass@99",
		"city":     "Madurai",
		"pincode":  "625001",
		"otp":      mailMock.code,
	})
	if signupRec.Code != http.StatusCreated {
		t.Fatalf("signup failed: %d %s", signupRec.Code, signupRec.Body.String())
	}
	var signupResp struct {
		User  models.User `json:"user"`
		Token string      `json:"token"`
	}
	_ = json.Unmarshal(signupRec.Body.Bytes(), &signupResp)
	if !signupResp.User.EmailVerified || !signupResp.User.HasPassword {
		t.Fatalf("expected emailVerified and hasPassword true, got %+v", signupResp.User)
	}

	// 3. Password login works by phone or Gmail, rejects wrong password.
	badLogin := doJSON(t, h, http.MethodPost, "/api/v1/auth/login-password", "", map[string]string{
		"identifier": "sundar.ks@gmail.com",
		"password":   "WrongPass1",
	})
	if badLogin.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong password, got %d", badLogin.Code)
	}

	goodPhoneLogin := doJSON(t, h, http.MethodPost, "/api/v1/auth/login-password", "", map[string]string{
		"identifier": "9855556666",
		"password":   "StrongPass@99",
	})
	if goodPhoneLogin.Code != http.StatusOK {
		t.Fatalf("expected 200 for phone+password login, got %d %s", goodPhoneLogin.Code, goodPhoneLogin.Body.String())
	}

	// 4. Login OTP uses ONLY phone number and derives registered Gmail from DB.
	loginOTPSend := doJSON(t, h, http.MethodPost, "/api/v1/auth/send-otp", "", map[string]string{
		"phone":   "9855556666",
		"purpose": "login",
	})
	if loginOTPSend.Code != http.StatusOK {
		t.Fatalf("login send-otp failed: %d %s", loginOTPSend.Code, loginOTPSend.Body.String())
	}
	var loginOTPResp struct {
		MaskedEmail string `json:"maskedEmail"`
	}
	_ = json.Unmarshal(loginOTPSend.Body.Bytes(), &loginOTPResp)
	if loginOTPResp.MaskedEmail != "su***@gmail.com" {
		t.Fatalf("expected derived maskedEmail su***@gmail.com, got %q", loginOTPResp.MaskedEmail)
	}
	otpLogin := doJSON(t, h, http.MethodPost, "/api/v1/auth/login", "", map[string]string{
		"phone": "9855556666",
		"otp":   mailMock.code,
	})
	if otpLogin.Code != http.StatusOK {
		t.Fatalf("otp login failed: %d %s", otpLogin.Code, otpLogin.Body.String())
	}

	// 5. Forgot password flow derives Gmail from phone, resets password, and authenticates new password.
	resetSend := doJSON(t, h, http.MethodPost, "/api/v1/auth/send-otp", "", map[string]string{
		"phone":   "9855556666",
		"purpose": "reset",
	})
	if resetSend.Code != http.StatusOK {
		t.Fatalf("reset send-otp failed: %d %s", resetSend.Code, resetSend.Body.String())
	}
	resetRec := doJSON(t, h, http.MethodPost, "/api/v1/auth/reset-password", "", map[string]string{
		"phone":       "9855556666",
		"otp":         mailMock.code,
		"newPassword": "ResetPass@2026",
	})
	if resetRec.Code != http.StatusOK {
		t.Fatalf("reset password failed: %d %s", resetRec.Code, resetRec.Body.String())
	}
	loginNewPw := doJSON(t, h, http.MethodPost, "/api/v1/auth/login-password", "", map[string]string{
		"identifier": "sundar.ks@gmail.com",
		"password":   "ResetPass@2026",
	})
	if loginNewPw.Code != http.StatusOK {
		t.Fatalf("login with reset password failed: %d %s", loginNewPw.Code, loginNewPw.Body.String())
	}
	var pwResp struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(loginNewPw.Body.Bytes(), &pwResp)

	// 6. Authenticated password change.
	chgRec := doJSON(t, h, http.MethodPatch, "/api/v1/auth/password", pwResp.Token, map[string]string{
		"currentPassword": "ResetPass@2026",
		"newPassword":     "FinalPass@2026",
	})
	if chgRec.Code != http.StatusOK {
		t.Fatalf("change password failed: %d %s", chgRec.Code, chgRec.Body.String())
	}
}

func TestBoundedMailerTimeoutAndRateLimiting(t *testing.T) {
	// 1. Simulate a slow/unresponsive Resend HTTPS API endpoint and ensure bounded timeout maps to 504.
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer slowSrv.Close()

	slowMailer := mailer.NewResendMailerWithOptions(
		"re_test_key", "Jivena <onboarding@resend.dev>", "production",
		slowSrv.URL, 80*time.Millisecond,
	)

	cfg := config.Config{
		Env:        "production",
		JWTSecret:  "0123456789abcdef0123456789abcdef",
		CORSOrigin: "https://app.example.com",
		StoreType:  "memory",
	}
	repos, err := factory.NewRepositoryFactory(cfg).Create()
	if err != nil {
		t.Fatalf("create repos: %v", err)
	}
	_, _ = repos.Users.Create(models.User{
		ID: "usr-timeout", Name: "Timeout User", Phone: "9833334444", Email: "to@example.com",
		EmailVerified: true, Role: models.RoleUser, AccountType: models.AccountTypeUser,
	})
	h := router.NewWithMailer(cfg, repos, slowMailer)

	start := time.Now()
	rec := doJSON(t, h, http.MethodPost, "/api/v1/auth/send-otp", "", map[string]string{
		"phone":   "9833334444",
		"purpose": "login",
	})
	elapsed := time.Since(start)
	if rec.Code != http.StatusGatewayTimeout {
		t.Fatalf("expected 504 on timed-out Resend API, got %d: %s", rec.Code, rec.Body.String())
	}
	if elapsed > time.Second {
		t.Fatalf("expected bounded mailer timeout (<1s), took %s", elapsed)
	}

	// 2. Verify global + OTP rate limiting sets standard headers and returns 429 with Retry-After.
	h2, _ := setupTestServer(t)
	first := doJSON(t, h2, http.MethodGet, "/api/v1/products", "", nil)
	if first.Header().Get("X-RateLimit-Limit") == "" || first.Header().Get("X-RateLimit-Remaining") == "" {
		t.Fatalf("expected X-RateLimit-Limit and X-RateLimit-Remaining headers on API response")
	}

	var got429 bool
	var retryAfter string
	for i := 0; i < 8; i++ {
		r := doJSON(t, h2, http.MethodPost, "/api/v1/auth/send-otp", "", map[string]string{
			"phone":   "9876543210",
			"purpose": "login",
		})
		if r.Code == http.StatusTooManyRequests {
			got429 = true
			retryAfter = r.Header().Get("Retry-After")
			break
		}
	}
	if !got429 || retryAfter == "" {
		t.Fatalf("expected 429 Too Many Requests with Retry-After after repeated OTP requests (got429=%v retryAfter=%q)", got429, retryAfter)
	}
}
