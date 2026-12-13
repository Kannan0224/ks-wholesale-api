package main

import (
	"context"
	"flag"
	"log"
	"os"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
	"ks-wholesale-api/internal/config"
	"ks-wholesale-api/internal/factory"
	"ks-wholesale-api/internal/models"
	"ks-wholesale-api/internal/repository/postgres"
)

func main() {
	reset := flag.Bool("reset", false, "truncate existing tables before seeding")
	flag.Parse()

	cfg := config.Load()

	if *reset {
		if cfg.StoreType != "postgres" && cfg.StoreType != "neon" && cfg.StoreType != "" {
			log.Fatalf("-reset is only supported for postgres/neon store (got %q)", cfg.StoreType)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		connURL := cfg.DatabaseDirectURL
		if connURL == "" {
			connURL = cfg.DatabaseURL
		}
		pool, err := postgres.Connect(connURL)
		if err != nil {
			cancel()
			log.Fatalf("postgres connect failed: %v", err)
		}
		_, err = pool.Exec(ctx, `TRUNCATE TABLE merchant_ledgers, order_items, orders, special_offers, products, user_addresses, users, otp_codes, merchants, categories CASCADE`)
		pool.Close()
		cancel()
		if err != nil {
			log.Fatalf("failed to reset postgres tables: %v", err)
		}
		log.Println("Cleared existing Postgres tables cleanly")
	}

	repos, err := factory.NewRepositoryFactory(cfg).Create()
	if err != nil {
		log.Fatalf("failed to create %s repositories: %v", cfg.StoreType, err)
	}
	if repos.Close != nil {
		defer repos.Close()
	}

	now := time.Now().UTC()
	thisMonth := now.Format("2006-01")
	prevMonth := now.AddDate(0, -1, 0).Format("2006-01")

	categories := []models.Category{
		{ID: "cat-rice", Slug: "rice-grains", Label: "Rice & Flours", Icon: "pi-sun", SortOrder: 1},
		{ID: "cat-oil", Slug: "edible-oils", Label: "Edible Oils", Icon: "pi-filter", SortOrder: 2},
		{ID: "cat-dal", Slug: "pulses-dals", Label: "Pulses & Dals", Icon: "pi-box", SortOrder: 3},
		{ID: "cat-spices", Slug: "salt-sugar", Label: "Salt & Spices", Icon: "pi-sparkles", SortOrder: 4},
		{ID: "cat-bev", Slug: "beverages", Label: "FMCG & Beverages", Icon: "pi-gift", SortOrder: 5},
		{ID: "cat-clean", Slug: "household", Label: "Cleaning & Laundry", Icon: "pi-home", SortOrder: 6},
	}
	for _, cat := range categories {
		if err := repos.Categories.Upsert(cat); err != nil {
			log.Fatalf("seed category %s: %v", cat.Slug, err)
		}
	}

	merchants := []struct {
		m    models.Merchant
		debt float64
		note string
	}{
		{
			m: models.Merchant{
				ID: "merch-001", BusinessName: "Sri Murugan Super Market", OwnerName: "Muruganathan K",
				Phone: "9876501122", City: "Madurai", CreditLimit: 150000, Status: models.MerchantActive, Notes: "Weekly wholesale buyer",
			},
			debt: 24500, note: "Opening balance recorded by Admin",
		},
		{
			m: models.Merchant{
				ID: "merch-002", BusinessName: "Meenakshi Provision Stores", OwnerName: "Selvamani R",
				Phone: "9842103344", City: "Trichy", CreditLimit: 100000, Status: models.MerchantActive, Notes: "Prefers morning dispatch",
			},
			debt: 14200, note: "Initial credit invoice balance",
		},
		{
			m: models.Merchant{
				ID: "merch-003", BusinessName: "Kaveri Mini Mart", OwnerName: "Karthikeyan V",
				Phone: "9789005566", City: "Thanjavur", CreditLimit: 75000, Status: models.MerchantActive, Notes: "All dues settled",
			},
			debt: 0, note: "",
		},
	}
	for _, entry := range merchants {
		if _, err := repos.Merchants.FindByID(entry.m.ID); err != nil {
			if _, err := repos.Merchants.CreateWithOpeningDebt(entry.m, entry.debt, entry.note, "usr-admin-01"); err != nil {
				log.Fatalf("seed merchant %s: %v", entry.m.ID, err)
			}
		}
	}

	seedPassword := strings.TrimSpace(os.Getenv("SEED_DEFAULT_PASSWORD"))
	if len(seedPassword) < 8 {
		log.Fatal("SEED_DEFAULT_PASSWORD (min 8 chars) must be set via environment or .env.* before running seed")
	}
	seedPwHash, err := bcrypt.GenerateFromPassword([]byte(seedPassword), bcrypt.DefaultCost)
	if err != nil {
		log.Fatalf("hash seed password: %v", err)
	}
	users := []models.User{
		{
			ID: "usr-user-01", Name: "Arjun Kumar", Phone: "9876543210", Email: "arjun@example.com",
			EmailVerified: true, PasswordHash: string(seedPwHash),
			Role: models.RoleUser, AccountType: models.AccountTypeUser,
			Address: "42 West Masi Street", City: "Madurai", State: "Tamil Nadu", Country: "India", Pincode: "625001",
			Language: "en", WhatsappAlerts: true, CreatedAt: now.AddDate(0, -2, 0),
		},
		{
			ID: "usr-user-02", Name: "Priya Nair", Phone: "9840112233", Email: "priya@example.com",
			EmailVerified: true, PasswordHash: string(seedPwHash),
			Role: models.RoleUser, AccountType: models.AccountTypeUser,
			Address: "18 Anna Nagar East", City: "Chennai", State: "Tamil Nadu", Country: "India", Pincode: "600102",
			Language: "en", WhatsappAlerts: true, CreatedAt: now.AddDate(0, -1, -5),
		},
		{
			ID: "usr-admin-01", Name: "KS Admin", Phone: "9999999999", Email: "admin@kswholesale.in",
			EmailVerified: true, PasswordHash: string(seedPwHash),
			Role: models.RoleAdmin, AccountType: models.AccountTypeUser,
			Address: "14 East Market Yard", City: "Madurai", State: "Tamil Nadu", Country: "India", Pincode: "625001",
			Language: "en", WhatsappAlerts: true, CreatedAt: now.AddDate(0, -6, 0),
		},
		{
			ID: "usr-merch-01", Name: "Muruganathan K", Phone: "9876501122", Email: "murugan@example.com",
			EmailVerified: true, PasswordHash: string(seedPwHash),
			Role: models.RoleUser, AccountType: models.AccountTypeMerchant, MerchantID: "merch-001",
			Address: "104 Bypass Road", City: "Madurai", State: "Tamil Nadu", Country: "India", Pincode: "625016",
			Language: "en", WhatsappAlerts: true, CreatedAt: now.AddDate(0, -3, 0),
		},
	}
	for _, u := range users {
		if _, err := repos.Users.FindByID(u.ID); err != nil {
			if _, err := repos.Users.Create(u); err != nil {
				log.Printf("skip/err user %s: %v", u.Phone, err)
			}
		}
	}

	seedAddresses := []models.UserAddress{
		{
			ID: "addr-user-01-home", UserID: "usr-user-01", Label: "Home", RecipientName: "Arjun Kumar",
			Phone: "9876543210", AddressLine: "42 West Masi Street", City: "Madurai", State: "Tamil Nadu",
			Country: "India", Pincode: "625001", IsDefault: true,
		},
		{
			ID: "addr-user-01-office", UserID: "usr-user-01", Label: "Warehouse", RecipientName: "Arjun Stores Godown",
			Phone: "9876543210", AddressLine: "Plot 9 SIDCO Industrial Estate", City: "Madurai", State: "Tamil Nadu",
			Country: "India", Pincode: "625007", IsDefault: false,
		},
		{
			ID: "addr-user-02-home", UserID: "usr-user-02", Label: "Home", RecipientName: "Priya Nair",
			Phone: "9840112233", AddressLine: "18 Anna Nagar East", City: "Chennai", State: "Tamil Nadu",
			Country: "India", Pincode: "600102", IsDefault: true,
		},
		{
			ID: "addr-merch-01-shop", UserID: "usr-merch-01", Label: "Main Shop", RecipientName: "Sri Murugan Super Market",
			Phone: "9876501122", AddressLine: "104 Bypass Road", City: "Madurai", State: "Tamil Nadu",
			Country: "India", Pincode: "625016", IsDefault: true,
		},
		{
			ID: "addr-merch-01-godown", UserID: "usr-merch-01", Label: "Godown", RecipientName: "Sri Murugan Storage",
			Phone: "9876501122", AddressLine: "Gate 4 Kappalur Market Yard", City: "Madurai", State: "Tamil Nadu",
			Country: "India", Pincode: "625008", IsDefault: false,
		},
	}
	for _, a := range seedAddresses {
		if _, err := repos.Addresses.FindByID(a.ID, a.UserID); err != nil {
			if _, err := repos.Addresses.Create(a); err != nil {
				log.Printf("skip/err address %s: %v", a.ID, err)
			}
		}
	}

	products := []models.Product{
		{
			ID: "prod-001", SKU: "KS-RIC-001", NameEn: "Ponni Boiled Rice", NameTa: "பொன்னி புழுங்கல் அரிசி",
			Brand: "Thanjavur Delta", Category: "Rice & Flours", CategoryID: "rice-grains", PackUnit: "25kg Bag", UnitSize: "25 kg",
			MRP: 1450, DiscountType: models.DiscountPercent, DiscountValue: 10, LabelText: "Best Seller", LabelColor: models.LabelSaffron,
			ImageURL: "https://images.unsplash.com/photo-1586201375761-83865001e31c?w=600&q=80", StockQty: 145, Featured: true,
			Description: "Aged Thanjavur Ponni boiled rice, clean milled and packed fresh for everyday cooking.", GSTSlab: 5, HSN: "1006",
		},
		{
			ID: "prod-002", SKU: "KS-OIL-002", NameEn: "Gold Winner Refined Sunflower Oil", NameTa: "கோல்ட் வின்னர் சன்பிளவர் ஆயில்",
			Brand: "Gold Winner", Category: "Edible Oils", CategoryID: "edible-oils", PackUnit: "15L Tin", UnitSize: "15 Litre",
			MRP: 2400, DiscountType: models.DiscountFlat, DiscountValue: 220, LabelText: "Hot Deal", LabelColor: models.LabelCrimson,
			ImageURL: "https://images.unsplash.com/photo-1474979266404-7eaacbcd87c5?w=600&q=80", StockQty: 80, Featured: true,
			Description: "Light, heart-friendly refined sunflower oil with Vitamin A & D.", GSTSlab: 5, HSN: "1512",
		},
		{
			ID: "prod-003", SKU: "KS-DAL-003", NameEn: "Unpolished Toor Dal", NameTa: "துவரம் பருப்பு",
			Brand: "KS Farm Fresh", Category: "Pulses & Dals", CategoryID: "pulses-dals", PackUnit: "10kg Pack", UnitSize: "10 kg",
			MRP: 1680, DiscountType: models.DiscountPercent, DiscountValue: 12, LabelText: "Fresh Stock", LabelColor: models.LabelEmerald,
			ImageURL: "https://images.unsplash.com/photo-1515543904379-3d757afe72e4?w=600&q=80", StockQty: 120, Featured: true,
			Description: "Farm-sourced unpolished toor dal with rich aroma and quick cooking.", GSTSlab: 0, HSN: "0713",
		},
		{
			ID: "prod-004", SKU: "KS-FLR-004", NameEn: "Aashirvaad Chakki Atta", NameTa: "ஆசீர்வாத் கோதுமை மாவு",
			Brand: "Aashirvaad", Category: "Rice & Flours", CategoryID: "rice-grains", PackUnit: "10kg Pack", UnitSize: "10 kg",
			MRP: 560, DiscountType: models.DiscountFlat, DiscountValue: 65, LabelText: "Value Pack", LabelColor: models.LabelNavy,
			ImageURL: "https://images.unsplash.com/photo-1509440159596-0249088772ff?w=600&q=80", StockQty: 95, Featured: true,
			Description: "100% whole wheat chakki-ground atta for soft rotis.", GSTSlab: 5, HSN: "1101",
		},
		{
			ID: "prod-005", SKU: "KS-SPC-005", NameEn: "Guntur Sannam Red Chilli", NameTa: "குண்டூர் சன்னம் மிளகாய்",
			Brand: "KS Spices", Category: "Salt & Spices", CategoryID: "salt-sugar", PackUnit: "5kg Bag", UnitSize: "5 kg",
			MRP: 1250, DiscountType: models.DiscountPercent, DiscountValue: 8, LabelText: "Chef Choice", LabelColor: models.LabelPurple,
			ImageURL: "https://images.unsplash.com/photo-1596040033229-a9821ebd058d?w=600&q=80", StockQty: 64, Featured: false,
			Description: "Sun-dried stemless Guntur red chillies sorted cleanly for home and catering.", GSTSlab: 5, HSN: "0904",
		},
		{
			ID: "prod-006", SKU: "KS-BEV-006", NameEn: "3 Roses Strong Dust Tea", NameTa: "3 ரோசஸ் டீ தூள்",
			Brand: "Brooke Bond", Category: "FMCG & Beverages", CategoryID: "beverages", PackUnit: "1kg Pack", UnitSize: "1 kg",
			MRP: 620, DiscountType: models.DiscountPercent, DiscountValue: 15, LabelText: "15% OFF", LabelColor: models.LabelSaffron,
			ImageURL: "https://images.unsplash.com/photo-1564890369478-c89ca6d9cde9?w=600&q=80", StockQty: 210, Featured: true,
			Description: "Rich Assam CTC blend for strong colour and fresh taste.", GSTSlab: 5, HSN: "0902",
		},
		{
			ID: "prod-007", SKU: "KS-SPC-007", NameEn: "Erode Turmeric Powder (Haldi)", NameTa: "ஈரோடு மஞ்சள் தூள்",
			Brand: "KS Spices", Category: "Salt & Spices", CategoryID: "salt-sugar", PackUnit: "1kg Pack", UnitSize: "1 kg",
			MRP: 320, DiscountType: models.DiscountPercent, DiscountValue: 15, LabelText: "Fresh Harvest", LabelColor: models.LabelSaffron,
			ImageURL: "https://images.unsplash.com/photo-1615485500704-8e990f9900f7?w=600&q=80", StockQty: 130, Featured: true,
			Description: "High-curcumin Erode turmeric freshly cold-ground for natural aroma and bright colour.", GSTSlab: 5, HSN: "0910",
		},
		{
			ID: "prod-008", SKU: "KS-SPC-008", NameEn: "Malabar Black Pepper Bold", NameTa: "மலபார் கருமிளகு",
			Brand: "KS Spices", Category: "Salt & Spices", CategoryID: "salt-sugar", PackUnit: "500g Pack", UnitSize: "500 g",
			MRP: 480, DiscountType: models.DiscountFlat, DiscountValue: 60, LabelText: "Best Seller", LabelColor: models.LabelEmerald,
			ImageURL: "https://images.unsplash.com/photo-1532336414038-cf19250c5757?w=600&q=80", StockQty: 85, Featured: true,
			Description: "Farm-graded Tellicherry bold black peppercorns with sharp heat and rich oil content.", GSTSlab: 5, HSN: "0904",
		},
		{
			ID: "prod-009", SKU: "KS-SPC-009", NameEn: "Roasted Coriander Powder", NameTa: "வறுத்த மல்லி தூள்",
			Brand: "KS Spices", Category: "Salt & Spices", CategoryID: "salt-sugar", PackUnit: "1kg Pack", UnitSize: "1 kg",
			MRP: 260, DiscountType: models.DiscountPercent, DiscountValue: 10, LabelText: "Daily Staple", LabelColor: models.LabelNavy,
			ImageURL: "https://images.unsplash.com/photo-1509358271058-acd22cc93898?w=600&q=80", StockQty: 110, Featured: false,
			Description: "Aromatic green dhania seeds slow-roasted and stone-ground for South Indian gravies.", GSTSlab: 5, HSN: "0909",
		},
		{
			ID: "prod-010", SKU: "KS-SPC-010", NameEn: "Unjha Whole Cumin Seeds (Jeera)", NameTa: "சீரகம்",
			Brand: "KS Spices", Category: "Salt & Spices", CategoryID: "salt-sugar", PackUnit: "500g Pack", UnitSize: "500 g",
			MRP: 340, DiscountType: models.DiscountPercent, DiscountValue: 12, LabelText: "Chef Choice", LabelColor: models.LabelPurple,
			ImageURL: "https://images.unsplash.com/photo-1509358271058-acd22cc93898?w=600&q=80", StockQty: 75, Featured: false,
			Description: "Machine-cleaned aromatic cumin seeds ideal for daily tempering and spice blends.", GSTSlab: 5, HSN: "0909",
		},
		{
			ID: "prod-011", SKU: "KS-SPC-011", NameEn: "Idukki Green Cardamom (8mm Bold)", NameTa: "பச்சை ஏலக்காய்",
			Brand: "KS Spices", Category: "Salt & Spices", CategoryID: "salt-sugar", PackUnit: "250g Pack", UnitSize: "250 g",
			MRP: 680, DiscountType: models.DiscountFlat, DiscountValue: 80, LabelText: "Hot Deal", LabelColor: models.LabelCrimson,
			ImageURL: "https://images.unsplash.com/photo-1596040033229-a9821ebd058d?w=600&q=80", StockQty: 48, Featured: true,
			Description: "Handpicked 8mm green cardamom pods from Idukki estates for tea, sweets, and biryani.", GSTSlab: 5, HSN: "0908",
		},
	}
	for _, p := range products {
		p.ApplyPricing()
		if _, err := repos.Products.FindByID(p.ID); err != nil {
			if _, err := repos.Products.Create(p); err != nil {
				log.Fatalf("seed product %s: %v", p.ID, err)
			}
		}
	}

	orders := []models.Order{
		{
			ID: "ord-8821", OrderNo: "KS-2026-8821", UserID: "usr-user-01", BuyerName: "Arjun Kumar", BuyerPhone: "9876543210", BuyerType: models.AccountTypeUser,
			Items: []models.OrderItem{{ProductID: "prod-001", SKU: "KS-RIC-001", NameEn: "Ponni Boiled Rice", ImageURL: products[0].ImageURL, PackUnit: "25kg Bag", Qty: 2, MRP: 1450, UnitPrice: 1305, LineTotal: 2610}},
			ItemCount: 2, Subtotal: 2610, DiscountTotal: 290, Total: 2610, PaymentMode: "upi", Status: models.OrderDelivered,
			DeliveryAddress: models.DeliveryAddress{RecipientName: "Arjun Kumar", Phone: "9876543210", AddressLine: "42 West Masi Street", City: "Madurai", Pincode: "625001"},
			DispatchSlot: "Morning Delivery (06:00 AM - 09:00 AM)", MonthKey: thisMonth, CreatedAt: now.AddDate(0, 0, -1),
		},
		{
			ID: "ord-8822", OrderNo: "KS-2026-8822", UserID: "usr-user-02", BuyerName: "Priya Nair", BuyerPhone: "9840112233", BuyerType: models.AccountTypeUser,
			Items: []models.OrderItem{
				{ProductID: "prod-002", SKU: "KS-OIL-002", NameEn: "Gold Winner Refined Sunflower Oil", ImageURL: products[1].ImageURL, PackUnit: "15L Tin", Qty: 1, MRP: 2400, UnitPrice: 2180, LineTotal: 2180},
				{ProductID: "prod-006", SKU: "KS-BEV-006", NameEn: "3 Roses Strong Dust Tea", ImageURL: products[5].ImageURL, PackUnit: "1kg Pack", Qty: 2, MRP: 620, UnitPrice: 527, LineTotal: 1054},
			},
			ItemCount: 3, Subtotal: 3234, DiscountTotal: 406, Total: 3234, PaymentMode: "cod", Status: models.OrderConfirmed,
			DeliveryAddress: models.DeliveryAddress{RecipientName: "Priya Nair", Phone: "9840112233", AddressLine: "18 Anna Nagar East", City: "Chennai", Pincode: "600102"},
			DispatchSlot: "Afternoon Delivery (01:00 PM - 04:00 PM)", MonthKey: thisMonth, CreatedAt: now.AddDate(0, 0, -2),
		},
		{
			ID: "ord-8823", OrderNo: "KS-2026-8823", MerchantID: "merch-001", BuyerName: "Sri Murugan Super Market", BuyerPhone: "9876501122", BuyerType: models.AccountTypeMerchant,
			Items: []models.OrderItem{
				{ProductID: "prod-001", SKU: "KS-RIC-001", NameEn: "Ponni Boiled Rice", ImageURL: products[0].ImageURL, PackUnit: "25kg Bag", Qty: 10, MRP: 1450, UnitPrice: 1305, LineTotal: 13050},
				{ProductID: "prod-003", SKU: "KS-DAL-003", NameEn: "Unpolished Toor Dal", ImageURL: products[2].ImageURL, PackUnit: "10kg Pack", Qty: 5, MRP: 1680, UnitPrice: 1478.4, LineTotal: 7392},
			},
			ItemCount: 15, Subtotal: 20442, DiscountTotal: 2458, Total: 20442, PaymentMode: "debt", Status: models.OrderDispatched,
			DeliveryAddress: models.DeliveryAddress{RecipientName: "Muruganathan K", Phone: "9876501122", AddressLine: "104 Bypass Road", City: "Madurai", Pincode: "625016"},
			DispatchSlot: "Morning Delivery (06:00 AM - 09:00 AM)", MonthKey: thisMonth, CreatedAt: now.AddDate(0, 0, -3),
		},
		{
			ID: "ord-8824", OrderNo: "KS-2026-8824", MerchantID: "merch-002", BuyerName: "Meenakshi Provision Stores", BuyerPhone: "9842103344", BuyerType: models.AccountTypeMerchant,
			Items: []models.OrderItem{{ProductID: "prod-002", SKU: "KS-OIL-002", NameEn: "Gold Winner Refined Sunflower Oil", ImageURL: products[1].ImageURL, PackUnit: "15L Tin", Qty: 6, MRP: 2400, UnitPrice: 2180, LineTotal: 13080}},
			ItemCount: 6, Subtotal: 13080, DiscountTotal: 1320, Total: 13080, PaymentMode: "debt", Status: models.OrderDelivered,
			DeliveryAddress: models.DeliveryAddress{RecipientName: "Selvamani R", Phone: "9842103344", AddressLine: "22 Thillai Nagar", City: "Trichy", Pincode: "620018"},
			DispatchSlot: "Morning Delivery (06:00 AM - 09:00 AM)", MonthKey: prevMonth, CreatedAt: now.AddDate(0, -1, -2),
		},
		{
			ID: "ord-8825", OrderNo: "KS-2026-8825", UserID: "usr-user-01", BuyerName: "Arjun Kumar", BuyerPhone: "9876543210", BuyerType: models.AccountTypeUser,
			Items: []models.OrderItem{{ProductID: "prod-004", SKU: "KS-FLR-004", NameEn: "Aashirvaad Chakki Atta", ImageURL: products[3].ImageURL, PackUnit: "10kg Pack", Qty: 3, MRP: 560, UnitPrice: 495, LineTotal: 1485}},
			ItemCount: 3, Subtotal: 1485, DiscountTotal: 195, Total: 1485, PaymentMode: "upi", Status: models.OrderDelivered,
			DeliveryAddress: models.DeliveryAddress{RecipientName: "Arjun Kumar", Phone: "9876543210", AddressLine: "42 West Masi Street", City: "Madurai", Pincode: "625001"},
			DispatchSlot: "Afternoon Delivery (01:00 PM - 04:00 PM)", MonthKey: prevMonth, CreatedAt: now.AddDate(0, -1, -5),
		},
	}
	for _, ord := range orders {
		if _, err := repos.Orders.FindByID(ord.ID); err != nil {
			if _, err := repos.Orders.Create(ord); err != nil {
				log.Fatalf("seed order %s: %v", ord.ID, err)
			}
		}
	}

	offers := []models.SpecialOffer{
		{
			ProductID: "prod-001", ProductName: "Ponni Boiled Rice", Scope: models.OfferScopeGlobalMerchant,
			TargetLabel: "All Merchants", PricingMode: models.OfferModePercent, Value: 15, MinQty: 1,
			LabelText: "Merchant 15% OFF", LabelColor: models.LabelNavy, Active: true, CreatedBy: "usr-admin-01",
		},
		{
			ProductID: "prod-002", ProductName: "Gold Winner Refined Sunflower Oil", Scope: models.OfferScopeSpecificMerchant,
			TargetID: "merch-001", TargetLabel: "Sri Murugan Super Market (9876501122)", PricingMode: models.OfferModeFixedPrice, Value: 2050, MinQty: 1,
			LabelText: "VIP Merchant Rate", LabelColor: models.LabelEmerald, Active: true, CreatedBy: "usr-admin-01",
		},
	}
	for _, ofr := range offers {
		if _, err := repos.Offers.Upsert(ofr); err != nil {
			log.Fatalf("seed offer %s: %v", ofr.ProductID, err)
		}
	}

	log.Printf("Seeded %s store cleanly (6 categories, %d products, %d users, %d merchants, %d orders, %d offers).",
		cfg.StoreType, len(products), len(users), len(merchants), len(orders), len(offers))
}
