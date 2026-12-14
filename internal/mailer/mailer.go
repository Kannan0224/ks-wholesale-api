package mailer

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log"
	"math"
	"net/http"
	"net/mail"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/resend/resend-go/v4"
	"ks-wholesale-api/internal/models"
)

const (
	defaultResendTimeout = 10 * time.Second
	defaultResendEmail   = "onboarding@resend.dev"
	defaultResendFrom    = "Jivena <" + defaultResendEmail + ">"
)

// Sender sends transactional verification and order notification emails.
type Sender interface {
	SendOTP(toEmail, code, purpose string) error
	SendAdminOrderAlert(toEmail string, order models.Order) error
}

// ResendMailer delivers OTP and order notification emails using the official Resend Go SDK.
type ResendMailer struct {
	client  *resend.Client
	from    string
	env     string
	timeout time.Duration
}

// NewResendMailer creates a Resend-backed mailer configured from RESEND_API_KEY and EMAIL_FROM.
func NewResendMailer(apiKey, from, env string) *ResendMailer {
	return NewResendMailerWithOptions(apiKey, from, env, "", defaultResendTimeout)
}

// NewResendMailerWithOptions creates a ResendMailer with a custom timeout and optional BaseURL override.
func NewResendMailerWithOptions(apiKey, from, env, baseURL string, timeout time.Duration) *ResendMailer {
	cleanKey := strings.TrimSpace(apiKey)
	cleanFrom := normalizeFromAddress(from)
	cleanEnv := strings.ToLower(strings.TrimSpace(env))
	if timeout <= 0 {
		timeout = defaultResendTimeout
	}

	var client *resend.Client
	if cleanKey != "" {
		client = resend.NewCustomClient(&http.Client{Timeout: timeout}, cleanKey)
		if strings.TrimSpace(baseURL) != "" {
			if parsed, err := url.Parse(strings.TrimSpace(baseURL)); err == nil {
				client.BaseURL = parsed
			}
		}
		if hasUnsupportedPublicDomain(cleanFrom) {
			log.Printf("[mailer] WARNING: EMAIL_FROM %q uses a public webmail domain that Resend rejects; use a verified domain sender", cleanFrom)
		}
		log.Printf("[mailer] initialized Resend SDK mailer (from=%q)", cleanFrom)
	} else {
		log.Printf("[mailer] RESEND_API_KEY not set; running in %s log-only mode", cleanEnv)
	}

	return &ResendMailer{
		client:  client,
		from:    cleanFrom,
		env:     cleanEnv,
		timeout: timeout,
	}
}

func (m *ResendMailer) SendOTP(toEmail, code, purpose string) error {
	cleanEmail := strings.TrimSpace(toEmail)
	if cleanEmail == "" || strings.ContainsAny(cleanEmail, "\r\n") {
		return errors.New("invalid recipient email")
	}

	if m.client == nil {
		if m.env == "production" {
			return errors.New("RESEND_API_KEY must be configured to send OTP emails in production")
		}
		log.Printf("[RESEND DEV OTP:%s] %s -> %s", purpose, cleanEmail, code)
		return nil
	}

	subject, actionText := buildOTPMessage(purpose)
	textBody := fmt.Sprintf(
		"Hello,\n\nYour 6-digit Jivena verification code to %s is:\n\n    %s\n\nThis code expires in 10 minutes. If you did not request this, you can safely ignore this email.\n\n- Jivena Team\n",
		actionText, code,
	)
	htmlBody := fmt.Sprintf(
		`<div style="font-family:Lato,Arial,sans-serif;max-width:480px;margin:0 auto;padding:24px;border:1px solid #e2e8f0;border-radius:12px;background:#ffffff;color:#0f172a;">
  <p style="margin:0 0 12px;font-size:15px;">Hello,</p>
  <p style="margin:0 0 16px;font-size:15px;color:#334155;">Use this 6-digit verification code to %s:</p>
  <div style="margin:0 0 18px;padding:14px 18px;border-radius:10px;background:#f4f8ff;border:1px solid #c5dafc;text-align:center;font-size:28px;font-weight:800;letter-spacing:6px;color:#1a6df4;">%s</div>
  <p style="margin:0;font-size:13px;color:#64748b;">This code expires in 10 minutes. If you did not request this, please ignore this email.</p>
</div>`,
		html.EscapeString(actionText), html.EscapeString(code),
	)

	tagPurpose := strings.ToLower(strings.TrimSpace(purpose))
	if tagPurpose == "" {
		tagPurpose = "auth"
	}

	ctx, cancel := context.WithTimeout(context.Background(), m.timeout)
	defer cancel()

	_, err := m.client.Emails.SendWithContext(ctx, &resend.SendEmailRequest{
		From:    m.from,
		To:      []string{cleanEmail},
		Subject: subject,
		Text:    textBody,
		Html:    htmlBody,
		Tags: []resend.Tag{
			{Name: "category", Value: "otp"},
			{Name: "purpose", Value: tagPurpose},
		},
	})
	return err
}

func (m *ResendMailer) SendAdminOrderAlert(toEmail string, order models.Order) error {
	recipients := parseRecipientList(toEmail)
	if len(recipients) == 0 {
		return nil
	}

	if m.client == nil {
		if m.env == "production" {
			return errors.New("RESEND_API_KEY must be configured to send order emails in production")
		}
		log.Printf("[RESEND DEV ORDER:%s] admin=%v total=%.2f items=%d", order.OrderNo, recipients, order.Total, order.ItemCount)
		return nil
	}

	subject, textBody, htmlBody := BuildAdminOrderEmailOptionA(order)

	ctx, cancel := context.WithTimeout(context.Background(), m.timeout)
	defer cancel()

	idemKey := strings.TrimSpace(order.OrderNo)
	if idemKey == "" {
		idemKey = strings.TrimSpace(order.ID)
	}
	req := &resend.SendEmailRequest{
		From:    m.from,
		To:      recipients,
		Subject: subject,
		Text:    textBody,
		Html:    htmlBody,
		Tags: []resend.Tag{
			{Name: "category", Value: "order_alert"},
		},
	}
	if idemKey != "" {
		req.Tags = append(req.Tags, resend.Tag{Name: "order_no", Value: idemKey})
		_, err := m.client.Emails.SendWithOptions(ctx, req, &resend.SendEmailOptions{
			IdempotencyKey: "admin-order-" + idemKey,
		})
		return err
	}

	_, err := m.client.Emails.SendWithContext(ctx, req)
	return err
}

// IsRetryableError avoids retrying permanent 4xx Resend config/validation failures while retrying timeouts and 5xx/429s.
func IsRetryableError(err error) bool {
	if err == nil {
		return false
	}
	if os.IsTimeout(err) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	msg := strings.ToLower(err.Error())
	permanentMarkers := []string{
		"invalid",
		"not verified",
		"validation_error",
		"missing",
		"must be configured",
		"unauthorized",
		"forbidden",
	}
	for _, marker := range permanentMarkers {
		if strings.Contains(msg, marker) {
			return false
		}
	}
	return true
}

// BuildAdminOrderEmailOptionA renders Option A ("Clean Receipt Card") HTML and plain-text order alert bodies.
func BuildAdminOrderEmailOptionA(order models.Order) (subject, textBody, htmlBody string) {
	paymentLabel := formatPaymentMode(order.PaymentMode)
	buyerTypeLabel := "Customer"
	if order.BuyerType == models.AccountTypeMerchant {
		buyerTypeLabel = "Merchant"
	}

	createdDisplay := order.CreatedAt.In(time.FixedZone("IST", 5*3600+30*60)).Format("02 Jan 2006, 03:04 PM")
	totalStr := formatINR(order.Total)
	savingsStr := formatINR(order.DiscountTotal)

	subject = fmt.Sprintf("Jivena — New Order #%s (%s)", order.OrderNo, totalStr)

	var textLines strings.Builder
	fmt.Fprintf(&textLines, "New Order Placed: #%s (%s IST)\n", order.OrderNo, createdDisplay)
	fmt.Fprintf(&textLines, "Total: %s | Payment: %s | Slot: %s\n", totalStr, paymentLabel, order.DispatchSlot)
	fmt.Fprintf(&textLines, "Buyer: %s (+91 %s) [%s]\n", order.BuyerName, order.BuyerPhone, buyerTypeLabel)
	fmt.Fprintf(&textLines, "Delivery: %s, %s - %s\n\nItems:\n",
		order.DeliveryAddress.AddressLine, order.DeliveryAddress.City, order.DeliveryAddress.Pincode)
	for _, item := range order.Items {
		fmt.Fprintf(&textLines, "- %d x %s (%s) = %s\n",
			item.Qty, item.NameEn, item.PackUnit, formatINR(item.LineTotal))
	}
	if order.DiscountTotal > 0 {
		fmt.Fprintf(&textLines, "\nCustomer Savings: -%s", savingsStr)
	}
	fmt.Fprintf(&textLines, "\nTotal Payable: %s\n", totalStr)

	var itemsHTML strings.Builder
	for i, item := range order.Items {
		borderBottom := "border-bottom:1px solid #f1f5f9;"
		if i == len(order.Items)-1 {
			borderBottom = "border-bottom:1px solid #e2e8f0;"
		}
		fmt.Fprintf(&itemsHTML,
			`<tr style="%s">
            <td style="padding:9px 0;"><strong>%s</strong><br><span style="font-size:11.5px;color:#64748b;">%s &bull; %s/pack</span></td>
            <td align="center" style="padding:9px 6px;font-weight:700;">%d</td>
            <td align="right" style="padding:9px 0;font-weight:800;">%s</td>
          </tr>`,
			borderBottom,
			html.EscapeString(item.NameEn),
			html.EscapeString(item.PackUnit),
			html.EscapeString(formatINR(item.UnitPrice)),
			item.Qty,
			html.EscapeString(formatINR(item.LineTotal)),
		)
	}

	savingsRow := ""
	if order.DiscountTotal > 0 {
		savingsRow = fmt.Sprintf(
			`<tr>
            <td colspan="2" align="right" style="padding:10px 8px 4px;color:#64748b;font-weight:700;">Customer Savings</td>
            <td align="right" style="padding:10px 0 4px;color:#059669;font-weight:800;">-%s</td>
          </tr>`,
			html.EscapeString(savingsStr),
		)
	}

	addressSummary := strings.TrimSpace(order.DeliveryAddress.AddressLine)
	if order.DeliveryAddress.City != "" {
		addressSummary += ", " + strings.TrimSpace(order.DeliveryAddress.City)
	}
	if order.DeliveryAddress.Pincode != "" {
		addressSummary += " - " + strings.TrimSpace(order.DeliveryAddress.Pincode)
	}

	htmlBody = fmt.Sprintf(
		`<div style="margin:0;padding:24px 14px;background:#f1f5f9;font-family:Lato,'Segoe UI',Arial,sans-serif;color:#0f172a;">
  <table role="presentation" width="100%%" cellspacing="0" cellpadding="0" style="max-width:560px;margin:0 auto;background:#ffffff;border:1px solid #dbe5f4;border-radius:16px;overflow:hidden;">
    <tr>
      <td style="padding:20px 24px;border-bottom:1px solid #e2e8f0;">
        <table role="presentation" width="100%%" cellspacing="0" cellpadding="0">
          <tr>
            <td>
              <span style="display:inline-block;width:32px;height:32px;line-height:32px;text-align:center;border-radius:8px;background:#1a6df4;color:#ffffff;font-weight:900;font-size:14px;vertical-align:middle;">J</span>
              <span style="margin-left:8px;font-size:16px;font-weight:900;color:#0f172a;vertical-align:middle;">Jivena Admin</span>
            </td>
            <td align="right">
              <span style="display:inline-block;padding:4px 10px;border-radius:999px;background:#ecfdf5;border:1px solid #a7f3d0;color:#047857;font-size:11.5px;font-weight:800;">NEW ORDER PLACED</span>
            </td>
          </tr>
        </table>
      </td>
    </tr>
    <tr>
      <td style="padding:22px 24px;">
        <p style="margin:0 0 6px;font-size:12.5px;color:#64748b;font-weight:700;">ORDER NOTIFICATION &bull; %s IST</p>
        <h1 style="margin:0 0 16px;font-size:21px;font-weight:900;color:#0f172a;">Order #%s</h1>
        <table role="presentation" width="100%%" cellspacing="0" cellpadding="0" style="background:#f4f8ff;border:1px solid #c5dafc;border-radius:12px;margin-bottom:18px;">
          <tr>
            <td style="padding:14px 16px;">
              <div style="font-size:11px;font-weight:800;color:#64748b;text-transform:uppercase;letter-spacing:0.4px;">Order Total</div>
              <div style="font-size:26px;font-weight:900;color:#1a6df4;margin-top:2px;">%s</div>
            </td>
            <td align="right" style="padding:14px 16px;">
              <div style="font-size:12px;font-weight:700;color:#334155;">Payment: <strong>%s</strong></div>
              <div style="font-size:12px;font-weight:700;color:#334155;margin-top:3px;">Slot: <strong>%s</strong></div>
            </td>
          </tr>
        </table>
        <table role="presentation" width="100%%" cellspacing="0" cellpadding="0" style="margin-bottom:18px;font-size:13px;">
          <tr>
            <td width="50%%" valign="top" style="padding-right:10px;">
              <div style="font-size:11px;font-weight:800;color:#64748b;text-transform:uppercase;margin-bottom:4px;">Buyer</div>
              <div style="font-weight:800;color:#0f172a;">%s</div>
              <div style="color:#475569;">+91 %s &bull; %s</div>
            </td>
            <td width="50%%" valign="top" style="padding-left:10px;">
              <div style="font-size:11px;font-weight:800;color:#64748b;text-transform:uppercase;margin-bottom:4px;">Delivery Address</div>
              <div style="color:#334155;line-height:1.4;">%s</div>
            </td>
          </tr>
        </table>
        <table role="presentation" width="100%%" cellspacing="0" cellpadding="0" style="border-collapse:collapse;font-size:13px;margin-bottom:14px;">
          <tr style="border-bottom:1.5px solid #e2e8f0;color:#64748b;font-size:11px;text-transform:uppercase;">
            <th align="left" style="padding:8px 0;">Item</th>
            <th align="center" style="padding:8px 6px;">Qty</th>
            <th align="right" style="padding:8px 0;">Amount</th>
          </tr>
          %s
          %s
          <tr>
            <td colspan="2" align="right" style="padding:6px 8px 0;font-size:15px;font-weight:900;">Total Payable (%d %s)</td>
            <td align="right" style="padding:6px 0 0;font-size:16px;font-weight:900;color:#1a6df4;">%s</td>
          </tr>
        </table>
      </td>
    </tr>
  </table>
</div>`,
		html.EscapeString(createdDisplay),
		html.EscapeString(order.OrderNo),
		html.EscapeString(totalStr),
		html.EscapeString(paymentLabel),
		html.EscapeString(order.DispatchSlot),
		html.EscapeString(order.BuyerName),
		html.EscapeString(order.BuyerPhone),
		html.EscapeString(buyerTypeLabel),
		html.EscapeString(addressSummary),
		itemsHTML.String(),
		savingsRow,
		len(order.Items),
		pluralize("item", len(order.Items)),
		html.EscapeString(totalStr),
	)

	return subject, textLines.String(), htmlBody
}

func parseRecipientList(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		clean := strings.TrimSpace(part)
		if clean == "" || strings.ContainsAny(clean, "\r\n") || !strings.Contains(clean, "@") {
			continue
		}
		out = append(out, clean)
	}
	return out
}

func formatPaymentMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "cod":
		return "COD"
	case "debt":
		return "Merchant Credit"
	case "upi":
		return "UPI"
	default:
		return strings.ToUpper(strings.TrimSpace(mode))
	}
}

func formatINR(v float64) string {
	rounded := math.Round(v*100) / 100
	if math.Abs(rounded-math.Round(rounded)) < 0.005 {
		return fmt.Sprintf("₹%.0f", rounded)
	}
	return fmt.Sprintf("₹%.2f", rounded)
}

func pluralize(word string, count int) string {
	if count == 1 {
		return word
	}
	return word + "s"
}

func buildOTPMessage(purpose string) (subject, actionText string) {
	subject = "Jivena Verification Code"
	actionText = "verify your account"
	switch purpose {
	case "signup":
		subject = "Jivena — Verify Your Gmail Address"
		actionText = "complete your account registration"
	case "reset":
		subject = "Jivena — Password Reset Code"
		actionText = "reset your Jivena password"
	case "login":
		subject = "Jivena — Sign-In Verification Code"
		actionText = "sign in to your Jivena account"
	}
	return subject, actionText
}

func hasUnsupportedPublicDomain(fromAddr string) bool {
	lower := strings.ToLower(fromAddr)
	for _, dom := range []string{"@gmail.com", "@googlemail.com", "@yahoo.com", "@outlook.com", "@hotmail.com"} {
		if strings.Contains(lower, dom) {
			return true
		}
	}
	return false
}

func normalizeFromAddress(raw string) string {
	s := strings.TrimSpace(raw)
	for len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	if s == "" {
		return defaultResendFrom
	}
	if !strings.Contains(s, "@") && !strings.ContainsAny(s, "<>\r\n") {
		return fmt.Sprintf("%s <%s>", s, defaultResendEmail)
	}
	parsed, err := mail.ParseAddress(s)
	if err != nil || strings.TrimSpace(parsed.Address) == "" || !strings.Contains(parsed.Address, "@") {
		log.Printf("[mailer] invalid EMAIL_FROM %q; falling back to %q", raw, defaultResendFrom)
		return defaultResendFrom
	}
	addr := strings.TrimSpace(parsed.Address)
	name := strings.TrimSpace(parsed.Name)
	if name == "" {
		return addr
	}
	return fmt.Sprintf("%s <%s>", name, addr)
}
