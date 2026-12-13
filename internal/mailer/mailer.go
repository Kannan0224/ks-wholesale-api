package mailer

import (
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"net"
	"net/smtp"
	"strings"
)

// Sender sends transactional verification emails.
type Sender interface {
	SendOTP(toEmail, code, purpose string) error
}

// SMTPMailer delivers OTP codes via Gmail/SMTP (or logs in non-production when SMTP is unconfigured).
type SMTPMailer struct {
	host string
	port string
	user string
	pass string
	from string
	env  string
}

func NewSMTPMailer(host, port, user, pass, from, env string) *SMTPMailer {
	if strings.TrimSpace(host) == "" {
		host = "smtp.gmail.com"
	}
	if strings.TrimSpace(port) == "" {
		port = "587"
	}
	if strings.TrimSpace(from) == "" && strings.TrimSpace(user) != "" {
		from = fmt.Sprintf("KS Store <%s>", strings.TrimSpace(user))
	}
	return &SMTPMailer{
		host: strings.TrimSpace(host),
		port: strings.TrimSpace(port),
		user: strings.TrimSpace(user),
		pass: strings.TrimSpace(pass),
		from: strings.TrimSpace(from),
		env:  strings.ToLower(strings.TrimSpace(env)),
	}
}

func (m *SMTPMailer) SendOTP(toEmail, code, purpose string) error {
	cleanEmail := strings.TrimSpace(toEmail)
	if cleanEmail == "" || strings.ContainsAny(cleanEmail, "\r\n") {
		return errors.New("invalid recipient email")
	}

	if m.user == "" || m.pass == "" {
		if m.env == "production" {
			return errors.New("SMTP_USER and SMTP_PASS must be configured to send OTP emails in production")
		}
		log.Printf("[GMAIL OTP:%s] %s -> %s", purpose, cleanEmail, code)
		return nil
	}

	subject := "KS Store Verification Code"
	actionText := "verify your account"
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

	body := fmt.Sprintf(
		"Hello,\r\n\r\n"+
			"Your 6-digit KS Store verification code to %s is:\r\n\r\n"+
			"    %s\r\n\r\n"+
			"This code expires in 10 minutes. If you did not request this, you can safely ignore this email.\r\n\r\n"+
			"- KS Store Team\r\n",
		actionText, code,
	)

	fromHeader := m.from
	if fromHeader == "" {
		fromHeader = m.user
	}
	fromAddr := m.user

	msg := strings.Join([]string{
		"From: " + fromHeader,
		"To: " + cleanEmail,
		"Subject: " + subject,
		"MIME-Version: 1.0",
		"Content-Type: text/plain; charset=\"UTF-8\"",
		"",
		body,
	}, "\r\n")

	addr := net.JoinHostPort(m.host, m.port)
	auth := smtp.PlainAuth("", m.user, m.pass, m.host)

	if m.port == "465" {
		conn, err := tls.Dial("tcp", addr, &tls.Config{ServerName: m.host, MinVersion: tls.VersionTLS12})
		if err != nil {
			return err
		}
		defer conn.Close()
		client, err := smtp.NewClient(conn, m.host)
		if err != nil {
			return err
		}
		defer client.Quit()
		if err := client.Auth(auth); err != nil {
			return err
		}
		if err := client.Mail(fromAddr); err != nil {
			return err
		}
		if err := client.Rcpt(cleanEmail); err != nil {
			return err
		}
		w, err := client.Data()
		if err != nil {
			return err
		}
		if _, err := w.Write([]byte(msg)); err != nil {
			return err
		}
		return w.Close()
	}

	return smtp.SendMail(addr, auth, fromAddr, []string{cleanEmail}, []byte(msg))
}
