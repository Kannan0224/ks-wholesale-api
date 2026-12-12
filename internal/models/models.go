package models

import (
	"math"
	"time"
)

type UserRole string

const (
	RoleUser  UserRole = "user"
	RoleAdmin UserRole = "admin"
)

type AccountType string

const (
	AccountTypeUser     AccountType = "user"
	AccountTypeMerchant AccountType = "merchant"
)

type Category struct {
	ID        string `json:"id" bson:"id"`
	Slug      string `json:"slug" bson:"slug"`
	Label     string `json:"label" bson:"label"`
	Icon      string `json:"icon,omitempty" bson:"icon,omitempty"`
	SortOrder int    `json:"sortOrder" bson:"sortOrder"`
}

type User struct {
	ID             string      `json:"id" bson:"id"`
	Name           string      `json:"name" bson:"name"`
	Phone          string      `json:"phone" bson:"phone"`
	Email          string      `json:"email,omitempty" bson:"email,omitempty"`
	Role           UserRole    `json:"role" bson:"role"`
	AccountType    AccountType `json:"accountType" bson:"accountType"`
	MerchantID     string      `json:"merchantId,omitempty" bson:"merchantId,omitempty"`
	Address        string      `json:"address,omitempty" bson:"address,omitempty"`
	City           string      `json:"city,omitempty" bson:"city,omitempty"`
	State          string      `json:"state,omitempty" bson:"state,omitempty"`
	Country        string      `json:"country,omitempty" bson:"country,omitempty"`
	Pincode        string      `json:"pincode,omitempty" bson:"pincode,omitempty"`
	Language       string      `json:"language" bson:"language"`
	WhatsappAlerts bool        `json:"whatsappAlerts" bson:"whatsappAlerts"`
	CreatedAt      time.Time   `json:"createdAt" bson:"createdAt"`
}

type MerchantSummary struct {
	ID              string         `json:"id"`
	BusinessName    string         `json:"businessName"`
	OwnerName       string         `json:"ownerName"`
	CreditLimit     float64        `json:"creditLimit"`
	OutstandingDebt float64        `json:"outstandingDebt"`
	AvailableCredit float64        `json:"availableCredit"`
	Status          MerchantStatus `json:"status"`
}

type OfferScope string

const (
	OfferScopeGlobalUser       OfferScope = "global_user"
	OfferScopeGlobalMerchant   OfferScope = "global_merchant"
	OfferScopeSpecificMerchant OfferScope = "specific_merchant"
	OfferScopeSpecificUser     OfferScope = "specific_user"
)

type OfferPricingMode string

const (
	OfferModeFixedPrice OfferPricingMode = "fixed_price"
	OfferModePercent    OfferPricingMode = "percent"
	OfferModeFlat       OfferPricingMode = "flat"
)

type SpecialOffer struct {
	ID          string           `json:"id" bson:"id"`
	ProductID   string           `json:"productId" bson:"productId"`
	ProductName string           `json:"productName,omitempty" bson:"productName,omitempty"`
	Scope       OfferScope       `json:"scope" bson:"scope"`
	TargetID    string           `json:"targetId,omitempty" bson:"targetId,omitempty"`
	TargetLabel string           `json:"targetLabel,omitempty" bson:"targetLabel,omitempty"`
	PricingMode OfferPricingMode `json:"pricingMode" bson:"pricingMode"`
	Value       float64          `json:"value" bson:"value"`
	MinQty      int              `json:"minQty" bson:"minQty"`
	LabelText   string           `json:"labelText,omitempty" bson:"labelText,omitempty"`
	LabelColor  LabelColor       `json:"labelColor,omitempty" bson:"labelColor,omitempty"`
	Active      bool             `json:"active" bson:"active"`
	StartsAt    *time.Time       `json:"startsAt,omitempty" bson:"startsAt,omitempty"`
	EndsAt      *time.Time       `json:"endsAt,omitempty" bson:"endsAt,omitempty"`
	CreatedBy   string           `json:"createdBy,omitempty" bson:"createdBy,omitempty"`
	CreatedAt   time.Time        `json:"createdAt" bson:"createdAt"`
	UpdatedAt   time.Time        `json:"updatedAt" bson:"updatedAt"`
}

type DiscountType string

const (
	DiscountNone    DiscountType = "none"
	DiscountPercent DiscountType = "percent"
	DiscountFlat    DiscountType = "flat"
)

type LabelColor string

const (
	LabelSaffron LabelColor = "saffron"
	LabelEmerald LabelColor = "emerald"
	LabelCrimson LabelColor = "crimson"
	LabelNavy    LabelColor = "navy"
	LabelPurple  LabelColor = "purple"
)

type Product struct {
	ID              string       `json:"id" bson:"id"`
	SKU             string       `json:"sku" bson:"sku"`
	NameEn          string       `json:"nameEn" bson:"nameEn"`
	NameTa          string       `json:"nameTa,omitempty" bson:"nameTa,omitempty"`
	Brand           string       `json:"brand" bson:"brand"`
	Category        string       `json:"category" bson:"category"`
	CategoryID      string       `json:"categoryId" bson:"categoryId"`
	PackUnit        string       `json:"packUnit" bson:"packUnit"`
	UnitSize        string       `json:"unitSize,omitempty" bson:"unitSize,omitempty"`
	MRP             float64      `json:"mrp" bson:"mrp"`
	SellingPrice    float64      `json:"sellingPrice" bson:"sellingPrice"`
	WholesaleRate   float64      `json:"wholesaleRate" bson:"wholesaleRate"`
	DiscountType    DiscountType `json:"discountType" bson:"discountType"`
	DiscountValue   float64      `json:"discountValue" bson:"discountValue"`
	DiscountPercent int          `json:"discountPercent" bson:"discountPercent"`
	LabelText       string       `json:"labelText,omitempty" bson:"labelText,omitempty"`
	LabelColor      LabelColor   `json:"labelColor,omitempty" bson:"labelColor,omitempty"`
	ImageURL        string       `json:"imageUrl" bson:"imageUrl"`
	StockQty        int          `json:"stockQty" bson:"stockQty"`
	InStock         bool         `json:"inStock" bson:"inStock"`
	Featured        bool         `json:"featured" bson:"featured"`
	Description     string       `json:"description,omitempty" bson:"description,omitempty"`
	GSTSlab           int          `json:"gstSlab" bson:"gstSlab"`
	HSN               string       `json:"hsn,omitempty" bson:"hsn,omitempty"`
	BaseSellingPrice  float64      `json:"baseSellingPrice,omitempty" bson:"-"`
	AppliedOfferScope OfferScope   `json:"appliedOfferScope,omitempty" bson:"-"`
	IsSpecialOffer    bool         `json:"isSpecialOffer,omitempty" bson:"-"`
	CreatedAt         time.Time    `json:"createdAt" bson:"createdAt"`
	UpdatedAt         time.Time    `json:"updatedAt" bson:"updatedAt"`
}

// ApplyPricing computes authoritative SellingPrice and DiscountPercent from MRP and discount settings.
func (p *Product) ApplyPricing() {
	if p.MRP < 0 {
		p.MRP = 0
	}
	price := p.MRP
	switch p.DiscountType {
	case DiscountPercent:
		pct := math.Min(math.Max(p.DiscountValue, 0), 95)
		p.DiscountValue = pct
		price = p.MRP * (1 - pct/100)
	case DiscountFlat:
		flat := math.Min(math.Max(p.DiscountValue, 0), p.MRP)
		p.DiscountValue = flat
		price = p.MRP - flat
	default:
		p.DiscountType = DiscountNone
		p.DiscountValue = 0
	}
	p.SellingPrice = math.Round(price*100) / 100
	p.WholesaleRate = p.SellingPrice
	if p.MRP > 0 && p.SellingPrice < p.MRP {
		p.DiscountPercent = int(math.Round(((p.MRP - p.SellingPrice) / p.MRP) * 100))
	} else {
		p.DiscountPercent = 0
	}
	p.InStock = p.StockQty > 0
}

type OrderStatus string

const (
	OrderPlaced     OrderStatus = "placed"
	OrderConfirmed  OrderStatus = "confirmed"
	OrderPacked     OrderStatus = "packed"
	OrderDispatched OrderStatus = "dispatched"
	OrderDelivered  OrderStatus = "delivered"
	OrderCancelled  OrderStatus = "cancelled"
)

type OrderItem struct {
	ProductID string  `json:"productId" bson:"productId"`
	SKU       string  `json:"sku" bson:"sku"`
	NameEn    string  `json:"nameEn" bson:"nameEn"`
	ImageURL  string  `json:"imageUrl" bson:"imageUrl"`
	PackUnit  string  `json:"packUnit" bson:"packUnit"`
	Qty       int     `json:"qty" bson:"qty"`
	MRP       float64 `json:"mrp" bson:"mrp"`
	UnitPrice float64 `json:"unitPrice" bson:"unitPrice"`
	LineTotal float64 `json:"lineTotal" bson:"lineTotal"`
}

type DeliveryAddress struct {
	RecipientName string `json:"recipientName" bson:"recipientName"`
	Phone         string `json:"phone" bson:"phone"`
	AddressLine   string `json:"addressLine" bson:"addressLine"`
	City          string `json:"city" bson:"city"`
	Pincode       string `json:"pincode" bson:"pincode"`
}

type Order struct {
	ID              string          `json:"id" bson:"id"`
	OrderNo         string          `json:"orderNo" bson:"orderNo"`
	UserID          string          `json:"userId,omitempty" bson:"userId,omitempty"`
	MerchantID      string          `json:"merchantId,omitempty" bson:"merchantId,omitempty"`
	BuyerName       string          `json:"buyerName" bson:"buyerName"`
	BuyerPhone      string          `json:"buyerPhone" bson:"buyerPhone"`
	BuyerType       AccountType     `json:"buyerType" bson:"buyerType"`
	Items           []OrderItem     `json:"items" bson:"items"`
	ItemCount       int             `json:"itemCount" bson:"itemCount"`
	Subtotal        float64         `json:"subtotal" bson:"subtotal"`
	DiscountTotal   float64         `json:"discountTotal" bson:"discountTotal"`
	Total           float64         `json:"total" bson:"total"`
	PaymentMode     string          `json:"paymentMode" bson:"paymentMode"`
	Status          OrderStatus     `json:"status" bson:"status"`
	DeliveryAddress DeliveryAddress `json:"deliveryAddress" bson:"deliveryAddress"`
	DispatchSlot    string          `json:"dispatchSlot" bson:"dispatchSlot"`
	MonthKey        string          `json:"monthKey" bson:"monthKey"`
	CreatedAt       time.Time       `json:"createdAt" bson:"createdAt"`
	UpdatedAt       time.Time       `json:"updatedAt" bson:"updatedAt"`
}

type MerchantStatus string

const (
	MerchantActive    MerchantStatus = "active"
	MerchantSuspended MerchantStatus = "suspended"
)

type Merchant struct {
	ID              string         `json:"id" bson:"id"`
	BusinessName    string         `json:"businessName" bson:"businessName"`
	OwnerName       string         `json:"ownerName" bson:"ownerName"`
	Phone           string         `json:"phone" bson:"phone"`
	City            string         `json:"city" bson:"city"`
	CreditLimit     float64        `json:"creditLimit" bson:"creditLimit"`
	OutstandingDebt float64        `json:"outstandingDebt" bson:"outstandingDebt"`
	Status          MerchantStatus `json:"status" bson:"status"`
	Notes           string         `json:"notes,omitempty" bson:"notes,omitempty"`
	CreatedAt       time.Time      `json:"createdAt" bson:"createdAt"`
	UpdatedAt       time.Time      `json:"updatedAt" bson:"updatedAt"`
}

type LedgerEntryType string

const (
	LedgerOpening LedgerEntryType = "opening"
	LedgerDebt    LedgerEntryType = "debt"
	LedgerPayment LedgerEntryType = "payment"
)

type MerchantLedgerEntry struct {
	ID           string          `json:"id" bson:"id"`
	MerchantID   string          `json:"merchantId" bson:"merchantId"`
	Type         LedgerEntryType `json:"type" bson:"type"`
	Amount       float64         `json:"amount" bson:"amount"`
	BalanceAfter float64         `json:"balanceAfter" bson:"balanceAfter"`
	Note         string          `json:"note" bson:"note"`
	CreatedBy    string          `json:"createdBy" bson:"createdBy"`
	CreatedAt    time.Time       `json:"createdAt" bson:"createdAt"`
}
