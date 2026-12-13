package postgres

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"ks-wholesale-api/internal/config"
	"ks-wholesale-api/internal/models"
	"ks-wholesale-api/internal/repository"
)

func TestPostgresIntegration(t *testing.T) {
	cfg := config.Load()
	if cfg.Env == "production" {
		t.Skip("skipping live Postgres integration writes in production environment")
	}
	connURL := cfg.DatabaseURL
	if connURL == "" {
		connURL = cfg.DatabaseDirectURL
	}
	if connURL == "" {
		t.Skip("DATABASE_URL not configured; skipping live Postgres test")
	}
	if strings.Contains(connURL, "neon.tech") && os.Getenv("ALLOW_REMOTE_PG_TEST") != "true" {
		t.Skip("skipping live test against remote Neon URL; use local Postgres or ALLOW_REMOTE_PG_TEST=true")
	}

	pool, err := Connect(connURL)
	if err != nil {
		t.Skipf("unable to reach Postgres database (%v); skipping live test", err)
	}
	defer pool.Close()

	cleanup := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = pool.Exec(ctx, `DELETE FROM special_offers WHERE id = 'ofr-pg-test'`)
		_, _ = pool.Exec(ctx, `DELETE FROM orders WHERE id = 'ord-pg-test'`)
		_, _ = pool.Exec(ctx, `DELETE FROM merchant_ledgers WHERE merchant_id = 'merch-pg-test'`)
		_, _ = pool.Exec(ctx, `DELETE FROM merchants WHERE id = 'merch-pg-test'`)
		_, _ = pool.Exec(ctx, `DELETE FROM products WHERE id = 'prod-pg-test'`)
		_, _ = pool.Exec(ctx, `DELETE FROM categories WHERE id = 'cat-pg-test'`)
		_, _ = pool.Exec(ctx, `DELETE FROM otp_codes WHERE phone = '9000011223'`)
	}
	cleanup()
	t.Cleanup(cleanup)

	cats := NewCategoryRepo(pool)
	users := NewUserRepo(pool)
	prods := NewProductRepo(pool)
	orders := NewOrderRepo(pool)
	merchants := NewMerchantRepo(pool)
	offers := NewOfferRepo(pool)

	cat := models.Category{ID: "cat-pg-test", Slug: "pg-test-cat", Label: "PG Test Category", SortOrder: 99}
	if err := cats.Upsert(cat); err != nil {
		t.Fatalf("Upsert category: %v", err)
	}

	prod, err := prods.Create(models.Product{
		ID:            "prod-pg-test",
		SKU:           "KS-PG-TEST-01",
		NameEn:        "PG Integration Rice",
		Brand:         "KS",
		Category:      cat.Label,
		CategoryID:    cat.ID,
		PackUnit:      "10kg Bag",
		MRP:           600,
		DiscountType:  models.DiscountPercent,
		DiscountValue: 10,
		ImageURL:      "https://example.com/test.jpg",
		StockQty:      10,
	})
	if err != nil {
		t.Fatalf("Create product: %v", err)
	}

	reserved, err := prods.ReserveStock(prod.ID, 4)
	if err != nil || reserved.StockQty != 6 {
		t.Fatalf("ReserveStock expected 6 left, got %+v (err=%v)", reserved, err)
	}
	if err := prods.ReleaseStock(prod.ID, 4); err != nil {
		t.Fatalf("ReleaseStock: %v", err)
	}

	merch, err := merchants.CreateWithOpeningDebt(models.Merchant{
		ID:           "merch-pg-test",
		BusinessName: "PG Traders",
		OwnerName:    "Owner",
		Phone:        "9000011223",
		City:         "Madurai",
		CreditLimit:  50000,
		Status:       models.MerchantActive,
	}, 1000, "Initial PG opening", "usr-admin-01")
	if err != nil && err != repository.ErrAlreadyExists {
		t.Fatalf("CreateWithOpeningDebt: %v", err)
	}
	if err == repository.ErrAlreadyExists {
		merch, _ = merchants.FindByID("merch-pg-test")
	}

	updatedMerch, entry, err := merchants.RecordLedgerEntry(merch.ID, models.LedgerPayment, 250, "Test PG payment", "usr-admin-01")
	if err != nil {
		t.Fatalf("RecordLedgerEntry: %v", err)
	}
	if entry.Amount != 250 || updatedMerch.OutstandingDebt < 0 {
		t.Fatalf("unexpected ledger entry/merchant state: %+v %+v", entry, updatedMerch)
	}

	if err := users.SaveOTP("9000011223", "123456", time.Now().UTC().Add(5*time.Minute)); err != nil {
		t.Fatalf("SaveOTP: %v", err)
	}
	rec, err := users.ClaimOTPAttempt("9000011223", 5)
	if err != nil || rec.Attempts != 1 {
		t.Fatalf("ClaimOTPAttempt expected attempts=1, got %+v (err=%v)", rec, err)
	}
	_ = users.DeleteOTP("9000011223")

	ord, err := orders.Create(models.Order{
		ID:         "ord-pg-test",
		OrderNo:    "KS-PG-TEST-1",
		MerchantID: merch.ID,
		BuyerName:  merch.BusinessName,
		BuyerPhone: merch.Phone,
		BuyerType:  models.AccountTypeMerchant,
		Items: []models.OrderItem{{
			ProductID: prod.ID,
			SKU:       prod.SKU,
			NameEn:    prod.NameEn,
			PackUnit:  prod.PackUnit,
			Qty:       2,
			MRP:       prod.MRP,
			UnitPrice: prod.SellingPrice,
			LineTotal: prod.SellingPrice * 2,
		}},
		ItemCount:    2,
		Subtotal:     prod.SellingPrice * 2,
		Total:        prod.SellingPrice * 2,
		PaymentMode:  "debt",
		Status:       models.OrderPlaced,
		DispatchSlot: "Morning",
	})
	if err == nil {
		fetched, getErr := orders.FindByID(ord.ID)
		if getErr != nil || len(fetched.Items) != 1 {
			t.Fatalf("FindByID expected 1 item, got %+v (err=%v)", fetched, getErr)
		}
	}

	_, _ = offers.Upsert(models.SpecialOffer{
		ID:          "ofr-pg-test",
		ProductID:   prod.ID,
		ProductName: prod.NameEn,
		Scope:       models.OfferScopeGlobalMerchant,
		PricingMode: models.OfferModePercent,
		Value:       12,
		Active:      true,
	})
}
