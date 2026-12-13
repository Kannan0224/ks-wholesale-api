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
	ID        string `json:"id"`
	Slug      string `json:"slug"`
	Label     string `json:"label"`
	Icon      string `json:"icon,omitempty"`
	SortOrder int    `json:"sortOrder"`
}

type User struct {
	ID             string      `json:"id"`
	Name           string      `json:"name"`
	Phone          string      `json:"phone"`
	Email          string      `json:"email,omitempty"`
	EmailVerified  bool        `json:"emailVerified"`
	HasPassword    bool        `json:"hasPassword"`
	PasswordHash   string      `json:"-"`
	Role           UserRole    `json:"role"`
	AccountType    AccountType `json:"accountType"`
	MerchantID     string      `json:"merchantId,omitempty"`
	Address        string      `json:"address,omitempty"`
	City           string      `json:"city,omitempty"`
	State          string      `json:"state,omitempty"`
	Country        string      `json:"country,omitempty"`
	Pincode        string      `json:"pincode,omitempty"`
	Language       string      `json:"language"`
	WhatsappAlerts bool        `json:"whatsappAlerts"`
	CreatedAt      time.Time   `json:"createdAt"`
}

type UserAddress struct {
	ID            string    `json:"id"`
	UserID        string    `json:"userId"`
	Label         string    `json:"label"`
	RecipientName string    `json:"recipientName"`
	Phone         string    `json:"phone"`
	AddressLine   string    `json:"addressLine"`
	City          string    `json:"city"`
	State         string    `json:"state,omitempty"`
	Country       string    `json:"country,omitempty"`
	Pincode       string    `json:"pincode"`
	IsDefault     bool      `json:"isDefault"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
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
	ID          string           `json:"id"`
	ProductID   string           `json:"productId"`
	ProductName string           `json:"productName,omitempty"`
	Scope       OfferScope       `json:"scope"`
	TargetID    string           `json:"targetId,omitempty"`
	TargetLabel string           `json:"targetLabel,omitempty"`
	PricingMode OfferPricingMode `json:"pricingMode"`
	Value       float64          `json:"value"`
	MinQty      int              `json:"minQty"`
	LabelText   string           `json:"labelText,omitempty"`
	LabelColor  LabelColor       `json:"labelColor,omitempty"`
	Active      bool             `json:"active"`
	StartsAt    *time.Time       `json:"startsAt,omitempty"`
	EndsAt      *time.Time       `json:"endsAt,omitempty"`
	CreatedBy   string           `json:"createdBy,omitempty"`
	CreatedAt   time.Time        `json:"createdAt"`
	UpdatedAt   time.Time        `json:"updatedAt"`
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
	ID                string       `json:"id"`
	SKU               string       `json:"sku"`
	NameEn            string       `json:"nameEn"`
	NameTa            string       `json:"nameTa,omitempty"`
	Brand             string       `json:"brand"`
	Category          string       `json:"category"`
	CategoryID        string       `json:"categoryId"`
	PackUnit          string       `json:"packUnit"`
	UnitSize          string       `json:"unitSize,omitempty"`
	MRP               float64      `json:"mrp"`
	SellingPrice      float64      `json:"sellingPrice"`
	WholesaleRate     float64      `json:"wholesaleRate"`
	DiscountType      DiscountType `json:"discountType"`
	DiscountValue     float64      `json:"discountValue"`
	DiscountPercent   int          `json:"discountPercent"`
	LabelText         string       `json:"labelText,omitempty"`
	LabelColor        LabelColor   `json:"labelColor,omitempty"`
	ImageURL          string       `json:"imageUrl"`
	StockQty          int          `json:"stockQty"`
	InStock           bool         `json:"inStock"`
	Featured          bool         `json:"featured"`
	Description       string       `json:"description,omitempty"`
	GSTSlab           int          `json:"gstSlab"`
	HSN               string       `json:"hsn,omitempty"`
	BaseSellingPrice  float64      `json:"baseSellingPrice,omitempty"`
	AppliedOfferScope OfferScope   `json:"appliedOfferScope,omitempty"`
	IsSpecialOffer    bool         `json:"isSpecialOffer,omitempty"`
	CreatedAt         time.Time    `json:"createdAt"`
	UpdatedAt         time.Time    `json:"updatedAt"`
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
	ProductID string  `json:"productId"`
	SKU       string  `json:"sku"`
	NameEn    string  `json:"nameEn"`
	ImageURL  string  `json:"imageUrl"`
	PackUnit  string  `json:"packUnit"`
	Qty       int     `json:"qty"`
	MRP       float64 `json:"mrp"`
	UnitPrice float64 `json:"unitPrice"`
	LineTotal float64 `json:"lineTotal"`
}

type DeliveryAddress struct {
	RecipientName string `json:"recipientName"`
	Phone         string `json:"phone"`
	AddressLine   string `json:"addressLine"`
	City          string `json:"city"`
	Pincode       string `json:"pincode"`
}

type Order struct {
	ID              string          `json:"id"`
	OrderNo         string          `json:"orderNo"`
	UserID          string          `json:"userId,omitempty"`
	MerchantID      string          `json:"merchantId,omitempty"`
	BuyerName       string          `json:"buyerName"`
	BuyerPhone      string          `json:"buyerPhone"`
	BuyerType       AccountType     `json:"buyerType"`
	Items           []OrderItem     `json:"items"`
	ItemCount       int             `json:"itemCount"`
	Subtotal        float64         `json:"subtotal"`
	DiscountTotal   float64         `json:"discountTotal"`
	Total           float64         `json:"total"`
	PaymentMode     string          `json:"paymentMode"`
	Status          OrderStatus     `json:"status"`
	DeliveryAddress DeliveryAddress `json:"deliveryAddress"`
	DispatchSlot    string          `json:"dispatchSlot"`
	MonthKey        string          `json:"monthKey"`
	CreatedAt       time.Time       `json:"createdAt"`
	UpdatedAt       time.Time       `json:"updatedAt"`
}

type MerchantStatus string

const (
	MerchantActive    MerchantStatus = "active"
	MerchantSuspended MerchantStatus = "suspended"
)

type Merchant struct {
	ID              string         `json:"id"`
	BusinessName    string         `json:"businessName"`
	OwnerName       string         `json:"ownerName"`
	Phone           string         `json:"phone"`
	City            string         `json:"city"`
	CreditLimit     float64        `json:"creditLimit"`
	OutstandingDebt float64        `json:"outstandingDebt"`
	Status          MerchantStatus `json:"status"`
	Notes           string         `json:"notes,omitempty"`
	CreatedAt       time.Time      `json:"createdAt"`
	UpdatedAt       time.Time      `json:"updatedAt"`
}

type LedgerEntryType string

const (
	LedgerOpening LedgerEntryType = "opening"
	LedgerDebt    LedgerEntryType = "debt"
	LedgerPayment LedgerEntryType = "payment"
)

type MerchantLedgerEntry struct {
	ID           string          `json:"id"`
	MerchantID   string          `json:"merchantId"`
	Type         LedgerEntryType `json:"type"`
	Amount       float64         `json:"amount"`
	BalanceAfter float64         `json:"balanceAfter"`
	Note         string          `json:"note"`
	CreatedBy    string          `json:"createdBy"`
	CreatedAt    time.Time       `json:"createdAt"`
}
