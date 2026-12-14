package mailer

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/resend/resend-go/v4"
)

const defaultResendTimeout = 10 * time.Second

// Sender sends transactional verification emails.
type Sender interface {
	SendOTP(toEmail, code, purpose string) error
}

// ResendMailer delivers OTP emails using the official Resend Go SDK (with non-production console fallback).
type ResendMailer struct {
	client  *resend.Client
	apiKey  string
	from    string
	env     string
	timeout time.Duration
}

// NewResendMailer creates a Resend-backed OTP mailer using RESEND_API_KEY and optional sender address.
func NewResendMailer(apiKey, from, env string) *ResendMailer {
	return NewResendMailerWithOptions(apiKey, from, env, "", defaultResendTimeout)
}

// NewResendMailerWithOptions creates a ResendMailer with custom timeout and optional BaseURL override (for testing).
func NewResendMailerWithOptions(apiKey, from, env, baseURL string, timeout time.Duration) *ResendMailer {
	cleanKey := strings.TrimSpace(apiKey)
	cleanFrom := strings.TrimSpace(from)
	if cleanFrom == "" {
		cleanFrom = "KS Store <onboarding@resend.dev>"
	}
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
		log.Printf("[mailer] initialized Resend SDK mailer (from=%q)", cleanFrom)
	} else {
		log.Printf("[mailer] RESEND_API_KEY not set; running in %s log-only mode", cleanEnv)
	}

	return &ResendMailer{
		client:  client,
		apiKey:  cleanKey,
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
		"Hello,\n\nYour 6-digit KS Store verification code to %s is:\n\n    %s\n\nThis code expires in 10 minutes. If you did not request this, you can safely ignore this email.\n\n- KS Store Team\n",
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

	ctx, cancel := context.WithTimeout(context.Background(), m.timeout)
	defer cancel()

	_, err := m.client.Emails.SendWithContext(ctx, &resend.SendEmailRequest{
		From:    m.from,
		To:      []string{cleanEmail},
		Subject: subject,
		Text:    textBody,
		Html:    htmlBody,
	})
	return err
}

func buildOTPMessage(purpose string) (subject, actionText string) {
	subject = "KS Store Verification Code"
	actionText = "verify your account"
	switch purpose {
	case "signup":
		subject = "KS Store — Verify Your Gmail Address"
		actionText = "complete your account registration"
	case "reset":
		subject = "KS Store — Password Reset Code"
		actionText = "reset your KS Store password"
	case "login":
		subject = "KS Store — Sign-In Verification Code"
		actionText = "sign in to your KS Store account"
	}
	return subject, actionText
}
