package mailer

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ks-wholesale-api/internal/models"
)

func TestNormalizeFromAddress(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "empty defaults", raw: "", want: defaultResendFrom},
		{name: "double quoted whole string", raw: `"Jivena <onboarding@resend.dev>"`, want: "Jivena <onboarding@resend.dev>"},
		{name: "single quoted whole string", raw: `'Jivena <noreply@jivena.shop>'`, want: "Jivena <noreply@jivena.shop>"},
		{name: "plain email", raw: "support@jivena.shop", want: "support@jivena.shop"},
		{name: "quoted display name", raw: `"Jivena" <noreply@jivena.shop>`, want: "Jivena <noreply@jivena.shop>"},
		{name: "display name alone pairs with resend sender", raw: "Jivena", want: "Jivena <onboarding@resend.dev>"},
		{name: "malformed falls back", raw: "<invalid>", want: defaultResendFrom},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := normalizeFromAddress(tc.raw); got != tc.want {
				t.Fatalf("normalizeFromAddress(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestIsRetryableError(t *testing.T) {
	if IsRetryableError(errors.New("Invalid `from` field")) {
		t.Fatalf("expected validation error not to retry")
	}
	if IsRetryableError(errors.New("The gmail.com domain is not verified")) {
		t.Fatalf("expected unverified domain error not to retry")
	}
	if !IsRetryableError(context.DeadlineExceeded) {
		t.Fatalf("expected timeout error to retry")
	}
}

func TestResendMailerSendsCleanPayloadAndIdempotencyKey(t *testing.T) {
	var receivedFrom, receivedSubject, receivedIdemKey string
	var receivedTags []struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedIdemKey = r.Header.Get("Idempotency-Key")
		var body struct {
			From    string `json:"from"`
			Subject string `json:"subject"`
			Tags    []struct {
				Name  string `json:"name"`
				Value string `json:"value"`
			} `json:"tags"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		receivedFrom = body.From
		receivedSubject = body.Subject
		receivedTags = body.Tags
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"email_123"}`))
	}))
	defer srv.Close()

	m := NewResendMailerWithOptions("re_test_key", `"Jivena <noreply@jivena.shop>"`, "production", srv.URL, 2*time.Second)
	order := models.Order{
		OrderNo:   "JV-20261214-0108",
		BuyerName: "Arjun",
		Total:     2840,
		CreatedAt: time.Now().UTC(),
	}
	if err := m.SendAdminOrderAlert("admin@jivena.shop", order); err != nil {
		t.Fatalf("SendAdminOrderAlert failed: %v", err)
	}
	if receivedFrom != "Jivena <noreply@jivena.shop>" {
		t.Fatalf("expected clean From field sent to Resend, got %q", receivedFrom)
	}
	if !strings.Contains(receivedSubject, "#JV-20261214-0108") {
		t.Fatalf("unexpected order alert subject: %q", receivedSubject)
	}
	if receivedIdemKey != "admin-order-JV-20261214-0108" {
		t.Fatalf("expected Idempotency-Key header, got %q", receivedIdemKey)
	}
	if len(receivedTags) < 2 || receivedTags[0].Value != "order_alert" {
		t.Fatalf("expected order_alert Resend tag, got %+v", receivedTags)
	}
}

func TestBuildAdminOrderEmailOptionAAndBurstQueue(t *testing.T) {
	order := models.Order{
		OrderNo:       "JV-20261214-0108",
		BuyerName:     "Arjun <Store>",
		BuyerPhone:    "9876543210",
		BuyerType:     models.AccountTypeUser,
		PaymentMode:   "cod",
		DispatchSlot:  "Morning (6 AM - 12 PM)",
		Total:         2840,
		DiscountTotal: 380,
		ItemCount:     2,
		CreatedAt:     time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC),
		DeliveryAddress: models.DeliveryAddress{
			AddressLine: "42 West Masi Street",
			City:        "Madurai",
			Pincode:     "625001",
		},
		Items: []models.OrderItem{
			{NameEn: "Idukki Green Cardamom", PackUnit: "250g Pack", Qty: 2, UnitPrice: 600, LineTotal: 1200},
		},
	}

	subject, textBody, htmlBody := BuildAdminOrderEmailOptionA(order)
	if !strings.Contains(subject, "#JV-20261214-0108") || !strings.Contains(subject, "₹2840") {
		t.Fatalf("unexpected order alert subject: %q", subject)
	}
	if !strings.Contains(textBody, "Idukki Green Cardamom") || !strings.Contains(htmlBody, "NEW ORDER PLACED") {
		t.Fatalf("expected Option A bodies to render order details")
	}
	if strings.Contains(htmlBody, "Arjun <Store>") {
		t.Fatalf("expected buyer name HTML-escaped in template")
	}

	// Verify burst of 40 concurrent order alerts drains asynchronously without dropping or blocking.
	mock := &burstCountingSender{}
	notifier := NewOrderNotifierWithOptions(mock, "admin@example.com", 64, 4, 0)
	start := time.Now()
	for i := 0; i < 40; i++ {
		notifier.NotifyOrderPlaced(order)
	}
	enqueueElapsed := time.Since(start)
	if enqueueElapsed > 50*time.Millisecond {
		t.Fatalf("expected non-blocking enqueue for 40 orders, took %s", enqueueElapsed)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	notifier.Close(ctx)

	if got := mock.count.Load(); got != 40 {
		t.Fatalf("expected 40 async admin order emails delivered, got %d", got)
	}
}

type burstCountingSender struct {
	count atomic.Int32
}

func (b *burstCountingSender) SendOTP(_, _, _ string) error { return nil }
func (b *burstCountingSender) SendAdminOrderAlert(_ string, _ models.Order) error {
	b.count.Add(1)
	return nil
}
