package factory

import (
	"fmt"
	"math"
	"strings"
	"time"

	"ks-wholesale-api/internal/models"
)

// ProductInput holds validated fields to construct or update a Product.
type ProductInput struct {
	NameEn        string
	NameTa        string
	Brand         string
	Category      string
	CategoryID    string
	PackUnit      string
	UnitSize      string
	SKU           string
	MRP           float64
	DiscountType  models.DiscountType
	DiscountValue float64
	LabelText     string
	LabelColor    models.LabelColor
	ImageURL      string
	StockQty      int
	Featured      bool
	Description   string
	GSTSlab       int
	HSN           string
	Variants      []models.ProductVariant
}

// BuildProduct creates a normalized Product with authoritative calculated pricing.
func BuildProduct(in ProductInput) models.Product {
	catID := strings.TrimSpace(in.CategoryID)
	if catID == "" {
		catID = slugifyCategory(in.Category)
	}
	labelColor := in.LabelColor
	if labelColor == "" {
		labelColor = models.LabelSaffron
	}
	discountType := in.DiscountType
	if discountType == "" {
		discountType = models.DiscountNone
	}
	variants := make([]models.ProductVariant, 0, len(in.Variants))
	for _, v := range in.Variants {
		dt := v.DiscountType
		if dt == "" {
			dt = models.DiscountNone
		}
		packUnit := strings.TrimSpace(v.PackUnit)
		unitSize := strings.TrimSpace(v.UnitSize)
		if unitSize == "" {
			unitSize = packUnit
		}
		variants = append(variants, models.ProductVariant{
			ID:            strings.TrimSpace(v.ID),
			PackUnit:      packUnit,
			UnitSize:      unitSize,
			SKU:           strings.TrimSpace(v.SKU),
			MRP:           v.MRP,
			DiscountType:  dt,
			DiscountValue: v.DiscountValue,
			StockQty:      v.StockQty,
			IsDefault:     v.IsDefault,
		})
	}
	p := models.Product{
		SKU:           strings.TrimSpace(in.SKU),
		NameEn:        strings.TrimSpace(in.NameEn),
		NameTa:        strings.TrimSpace(in.NameTa),
		Brand:         strings.TrimSpace(in.Brand),
		Category:      strings.TrimSpace(in.Category),
		CategoryID:    catID,
		PackUnit:      strings.TrimSpace(in.PackUnit),
		UnitSize:      strings.TrimSpace(in.UnitSize),
		MRP:           in.MRP,
		DiscountType:  discountType,
		DiscountValue: in.DiscountValue,
		LabelText:     strings.TrimSpace(in.LabelText),
		LabelColor:    labelColor,
		ImageURL:      strings.TrimSpace(in.ImageURL),
		StockQty:      in.StockQty,
		Featured:      in.Featured,
		Description:   strings.TrimSpace(in.Description),
		GSTSlab:       in.GSTSlab,
		HSN:           strings.TrimSpace(in.HSN),
		Variants:      variants,
	}
	p.ApplyPricing()
	return p
}

type OrderLineInput struct {
	Product   models.Product
	VariantID string
	Qty       int
}

type OrderParams struct {
	UserID          string
	MerchantID      string
	BuyerName       string
	BuyerPhone      string
	BuyerType       models.AccountType
	PaymentMode     string
	DeliveryAddress models.DeliveryAddress
	DispatchSlot    string
	Lines           []OrderLineInput
}

// BuildOrder creates a server-priced Order from authoritative product records.
func BuildOrder(params OrderParams) (models.Order, error) {
	if len(params.Lines) == 0 {
		return models.Order{}, fmt.Errorf("order must contain at least one item")
	}

	items := make([]models.OrderItem, 0, len(params.Lines))
	var itemCount int
	var subtotal float64
	var discountTotal float64

	for _, line := range params.Lines {
		if line.Qty <= 0 {
			return models.Order{}, fmt.Errorf("quantity must be greater than zero")
		}

		sku := line.Product.SKU
		packUnit := line.Product.PackUnit
		mrp := line.Product.MRP
		unitPrice := line.Product.SellingPrice
		availStock := line.Product.StockQty
		variantID := strings.TrimSpace(line.VariantID)

		if len(line.Product.Variants) > 0 {
			v, ok := line.Product.FindVariant(variantID)
			if !ok {
				return models.Order{}, fmt.Errorf("selected pack size not found for %s", line.Product.NameEn)
			}
			variantID = v.ID
			sku = v.SKU
			packUnit = v.PackUnit
			mrp = v.MRP
			unitPrice = v.SellingPrice
			availStock = v.StockQty
		}

		if availStock < line.Qty {
			return models.Order{}, fmt.Errorf("insufficient stock for %s", line.Product.NameEn)
		}
		lineTotal := math.Round(unitPrice*float64(line.Qty)*100) / 100
		mrpTotal := math.Round(mrp*float64(line.Qty)*100) / 100

		items = append(items, models.OrderItem{
			ProductID: line.Product.ID,
			VariantID: variantID,
			SKU:       sku,
			NameEn:    line.Product.NameEn,
			ImageURL:  line.Product.ImageURL,
			PackUnit:  packUnit,
			Qty:       line.Qty,
			MRP:       mrp,
			UnitPrice: unitPrice,
			LineTotal: lineTotal,
		})
		itemCount += line.Qty
		subtotal += lineTotal
		if mrpTotal > lineTotal {
			discountTotal += (mrpTotal - lineTotal)
		}
	}

	now := time.Now().UTC()
	return models.Order{
		UserID:          params.UserID,
		MerchantID:      params.MerchantID,
		BuyerName:       strings.TrimSpace(params.BuyerName),
		BuyerPhone:      strings.TrimSpace(params.BuyerPhone),
		BuyerType:       params.BuyerType,
		Items:           items,
		ItemCount:       itemCount,
		Subtotal:        math.Round(subtotal*100) / 100,
		DiscountTotal:   math.Round(discountTotal*100) / 100,
		Total:           math.Round(subtotal*100) / 100,
		PaymentMode:     params.PaymentMode,
		Status:          models.OrderPlaced,
		DeliveryAddress: params.DeliveryAddress,
		DispatchSlot:    params.DispatchSlot,
		MonthKey:        now.Format("2006-01"),
		CreatedAt:       now,
		UpdatedAt:       now,
	}, nil
}

func slugifyCategory(cat string) string {
	s := strings.ToLower(strings.TrimSpace(cat))
	switch {
	case strings.Contains(s, "rice") || strings.Contains(s, "flour"):
		return "rice-grains"
	case strings.Contains(s, "oil"):
		return "edible-oils"
	case strings.Contains(s, "pulse") || strings.Contains(s, "dal"):
		return "pulses-dals"
	case strings.Contains(s, "spice") || strings.Contains(s, "salt"):
		return "salt-sugar"
	case strings.Contains(s, "tea") || strings.Contains(s, "bev") || strings.Contains(s, "fmcg"):
		return "beverages"
	case strings.Contains(s, "clean") || strings.Contains(s, "house"):
		return "household"
	default:
		return strings.ReplaceAll(s, " ", "-")
	}
}

// ViewerContext identifies the caller persona when resolving catalog/checkout pricing.
type ViewerContext struct {
	Authenticated bool
	UserID        string
	AccountType   models.AccountType
	MerchantID    string
}

// ResolveProductForViewer applies the highest-precedence active special offer for the caller.
// Precedence: specific_merchant > specific_user > global_merchant > global_user > base Product price.
func ResolveProductForViewer(product models.Product, viewer ViewerContext, offers []models.SpecialOffer) models.Product {
	product.ApplyPricing()
	basePrice := product.SellingPrice
	product.BaseSellingPrice = basePrice

	now := time.Now().UTC()
	var (
		specMerch *models.SpecialOffer
		specUser  *models.SpecialOffer
		globMerch *models.SpecialOffer
		globUser  *models.SpecialOffer
	)

	for i := range offers {
		o := offers[i]
		if o.ProductID != product.ID || !isOfferActiveAt(o, now) {
			continue
		}
		switch o.Scope {
		case models.OfferScopeSpecificMerchant:
			if viewer.Authenticated && viewer.AccountType == models.AccountTypeMerchant &&
				viewer.MerchantID != "" && o.TargetID == viewer.MerchantID && specMerch == nil {
				specMerch = &o
			}
		case models.OfferScopeSpecificUser:
			if viewer.Authenticated && viewer.UserID != "" && o.TargetID == viewer.UserID && specUser == nil {
				specUser = &o
			}
		case models.OfferScopeGlobalMerchant:
			if viewer.Authenticated && viewer.AccountType == models.AccountTypeMerchant && globMerch == nil {
				globMerch = &o
			}
		case models.OfferScopeGlobalUser:
			if globUser == nil {
				globUser = &o
			}
		}
	}

	var chosen *models.SpecialOffer
	switch {
	case specMerch != nil:
		chosen = specMerch
	case specUser != nil:
		chosen = specUser
	case globMerch != nil:
		chosen = globMerch
	case globUser != nil:
		chosen = globUser
	}

	if chosen == nil {
		return product
	}

	effective := ComputeOfferPrice(product.MRP, chosen.PricingMode, chosen.Value)
	product.SellingPrice = effective
	product.WholesaleRate = effective
	if product.MRP > 0 && effective < product.MRP {
		product.DiscountPercent = int(math.Round(((product.MRP - effective) / product.MRP) * 100))
	} else {
		product.DiscountPercent = 0
	}
	if len(product.Variants) > 0 {
		resolvedVars := make([]models.ProductVariant, len(product.Variants))
		for i, v := range product.Variants {
			v.BaseSellingPrice = v.SellingPrice
			if chosen.PricingMode != models.OfferModeFixedPrice || v.IsDefault || len(product.Variants) == 1 {
				v.SellingPrice = ComputeOfferPrice(v.MRP, chosen.PricingMode, chosen.Value)
				v.WholesaleRate = v.SellingPrice
				if v.MRP > 0 && v.SellingPrice < v.MRP {
					v.DiscountPercent = int(math.Round(((v.MRP - v.SellingPrice) / v.MRP) * 100))
				} else {
					v.DiscountPercent = 0
				}
			}
			resolvedVars[i] = v
		}
		product.Variants = resolvedVars
	}
	product.AppliedOfferScope = chosen.Scope
	product.IsSpecialOffer = true
	if strings.TrimSpace(chosen.LabelText) != "" {
		product.LabelText = strings.TrimSpace(chosen.LabelText)
	}
	if chosen.LabelColor != "" {
		product.LabelColor = chosen.LabelColor
	}
	return product
}

// ComputeOfferPrice calculates the authoritative unit price from MRP and offer pricing mode.
func ComputeOfferPrice(mrp float64, mode models.OfferPricingMode, value float64) float64 {
	if mrp < 0 {
		mrp = 0
	}
	var price float64
	switch mode {
	case models.OfferModeFixedPrice:
		price = math.Min(math.Max(value, 0), mrp)
	case models.OfferModePercent:
		pct := math.Min(math.Max(value, 0), 95)
		price = mrp * (1 - pct/100)
	case models.OfferModeFlat:
		flat := math.Min(math.Max(value, 0), mrp)
		price = mrp - flat
	default:
		price = mrp
	}
	return math.Round(price*100) / 100
}

func isOfferActiveAt(o models.SpecialOffer, now time.Time) bool {
	if !o.Active {
		return false
	}
	if o.StartsAt != nil && now.Before(*o.StartsAt) {
		return false
	}
	if o.EndsAt != nil && now.After(*o.EndsAt) {
		return false
	}
	return true
}
