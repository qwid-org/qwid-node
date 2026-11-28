package handlers

import (
	"crypto/tls"
	"fmt"
	"net"
	"net/smtp"
	"os"
	"strings"
	"time"
)

// Outgoing mail (email verification). Same SES SMTP setup as the explorer's
// contact form: SMTP_USER / SMTP_PASS (SES SMTP credentials), SMTP_HOST,
// SMTP_PORT, and the sender MAIL_FROM (falling back to CONTACT_FROM), which
// must be an identity verified in SES.

const mailSMTPTimeout = 10 * time.Second

// mailSendSlots bounds concurrent SMTP conversations, so an SES outage cannot
// pile up goroutines and sockets.
var mailSendSlots = make(chan struct{}, 4)

// sendMailFunc sends one plain-text message; tests replace it.
var sendMailFunc = sendMailSMTP

func mailEnvOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func sendMailSMTP(to, subject, body string) error {
	user, pass := os.Getenv("SMTP_USER"), os.Getenv("SMTP_PASS")
	if user == "" || pass == "" {
		return fmt.Errorf("mail is not configured (SMTP_USER / SMTP_PASS)")
	}
	if strings.ContainsAny(to+subject, "\r\n") {
		return fmt.Errorf("invalid characters in mail header")
	}
	host := mailEnvOr("SMTP_HOST", "email-smtp.us-east-1.amazonaws.com")
	port := mailEnvOr("SMTP_PORT", "587")
	from := mailEnvOr("MAIL_FROM", mailEnvOr("CONTACT_FROM", "support@qwid.org"))
	msg := []byte("To: " + to + "\r\n" +
		"From: QWID <" + from + ">\r\n" +
		"Subject: " + subject + "\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: text/plain; charset=UTF-8\r\n" +
		"\r\n" + strings.ReplaceAll(body, "\n", "\r\n"))

	select {
	case mailSendSlots <- struct{}{}:
		defer func() { <-mailSendSlots }()
	default:
		return fmt.Errorf("mail is busy")
	}

	deadline := time.Now().Add(mailSMTPTimeout)
	conn, err := net.DialTimeout("tcp", host+":"+port, mailSMTPTimeout)
	if err != nil {
		return err
	}
	if err := conn.SetDeadline(deadline); err != nil {
		conn.Close()
		return err
	}
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		conn.Close()
		return err
	}
	defer c.Close()
	if err := c.Hello("localhost"); err != nil {
		return err
	}
	if ok, _ := c.Extension("STARTTLS"); ok {
		if err := c.StartTLS(&tls.Config{ServerName: host}); err != nil {
			return err
		}
	}
	if ok, _ := c.Extension("AUTH"); !ok {
		return fmt.Errorf("smtp: server does not support AUTH")
	}
	if err := c.Auth(smtp.PlainAuth("", user, pass, host)); err != nil {
		return err
	}
	if err := c.Mail(from); err != nil {
		return err
	}
	if err := c.Rcpt(to); err != nil {
		return err
	}
	wc, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := wc.Write(msg); err != nil {
		return err
	}
	if err := wc.Close(); err != nil {
		return err
	}
	return c.Quit()
}
