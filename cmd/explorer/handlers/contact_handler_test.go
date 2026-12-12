package handlers

import (
	"bufio"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The contact form used to post through smtp.gmail.com to a hard-coded
// personal address, and put SMTP_USER into the From: header. That breaks on
// SES, where SMTP_USER is an IAM credential such as AKIAIOSFODNN7EXAMPLE and
// the sender must be an identity SES has verified.

func TestContactMailConfigDefaultsToSES(t *testing.T) {
	t.Setenv("SMTP_HOST", "")
	t.Setenv("SMTP_PORT", "")
	t.Setenv("CONTACT_TO", "")
	t.Setenv("CONTACT_FROM", "")

	cfg := contactMailConfig()

	if strings.Contains(cfg.Host, "gmail") {
		t.Fatalf("default host still points at Gmail: %q", cfg.Host)
	}
	// Pinned to the region SES actually runs in for this domain: its MX points
	// at inbound-smtp.us-east-1.amazonaws.com. SES SMTP credentials are
	// region-scoped, so a default pointing anywhere else fails to authenticate.
	if cfg.Host != "email-smtp.us-east-1.amazonaws.com" {
		t.Fatalf("default host = %q, want the us-east-1 SES endpoint", cfg.Host)
	}
	if cfg.Addr() != cfg.Host+":587" {
		t.Fatalf("Addr() = %q, want host:587", cfg.Addr())
	}
	if cfg.To != "support@qwid.org" {
		t.Fatalf("default recipient = %q, want support@qwid.org", cfg.To)
	}
	if cfg.From != "support@qwid.org" {
		t.Fatalf("default sender = %q, want support@qwid.org", cfg.From)
	}
}

func TestContactMailConfigHonoursEnvironment(t *testing.T) {
	t.Setenv("SMTP_HOST", "email-smtp.eu-west-1.amazonaws.com")
	t.Setenv("SMTP_PORT", "2587")
	t.Setenv("CONTACT_TO", "hello@example.org")
	t.Setenv("CONTACT_FROM", "noreply@example.org")

	cfg := contactMailConfig()

	if cfg.Addr() != "email-smtp.eu-west-1.amazonaws.com:2587" {
		t.Fatalf("Addr() = %q", cfg.Addr())
	}
	if cfg.To != "hello@example.org" || cfg.From != "noreply@example.org" {
		t.Fatalf("addresses not taken from environment: to=%q from=%q", cfg.To, cfg.From)
	}
}

// SES rejects a message whose From: is not a verified identity. The visitor's
// own address must therefore travel in Reply-To, never in From.
func TestBuildContactMessageSendsFromVerifiedIdentity(t *testing.T) {
	cfg := mailConfig{
		Host: "email-smtp.eu-central-1.amazonaws.com",
		Port: "587",
		To:   "support@qwid.org",
		From: "support@qwid.org",
	}

	msg := string(buildContactMessage(cfg, "Ada Lovelace", "ada@example.com",
		"Question", "Does the delay rule survive a restart?"))

	header, body, found := strings.Cut(msg, "\r\n\r\n")
	if !found {
		t.Fatal("message has no header/body separator")
	}

	if !strings.Contains(header, "From: support@qwid.org\r\n") {
		t.Errorf("From: is not the verified identity\n%s", header)
	}
	if strings.Contains(header, "From: ada@example.com") {
		t.Errorf("visitor address used as From:, SES would reject this\n%s", header)
	}
	if !strings.Contains(header, "Reply-To: ada@example.com\r\n") {
		t.Errorf("visitor address missing from Reply-To:\n%s", header)
	}
	if !strings.Contains(header, "To: support@qwid.org\r\n") {
		t.Errorf("wrong recipient\n%s", header)
	}
	if strings.Contains(msg, "wonabru@gmail.com") {
		t.Error("message still routed to the hard-coded personal address")
	}
	if !strings.Contains(header, "Subject: [QWID Contact] Question\r\n") {
		t.Errorf("subject not prefixed\n%s", header)
	}
	// The sender's name and address belong in the body so the reader can see
	// who wrote in even if Reply-To is stripped somewhere along the way.
	if !strings.Contains(body, "Ada Lovelace") || !strings.Contains(body, "ada@example.com") {
		t.Errorf("body does not identify the sender\n%s", body)
	}
	if !strings.Contains(body, "Does the delay rule survive a restart?") {
		t.Errorf("body does not carry the message\n%s", body)
	}
}

func TestBuildContactMessageWithoutSubject(t *testing.T) {
	cfg := mailConfig{To: "support@qwid.org", From: "support@qwid.org"}

	msg := string(buildContactMessage(cfg, "Ada", "ada@example.com", "", "hi"))

	if !strings.Contains(msg, "Subject: [QWID Contact] New message\r\n") {
		t.Errorf("empty subject not replaced with a default\n%s", msg)
	}
}

func listenLocal(t *testing.T) net.Listener {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l
}

func localMailConfig(l net.Listener) mailConfig {
	host, port, _ := net.SplitHostPort(l.Addr().String())
	return mailConfig{Host: host, Port: port, To: "support@qwid.org", From: "support@qwid.org"}
}

// W3: a server that accepts and then says nothing used to hold the request
// forever. The send now gives up at its deadline.
func TestSendMailGivesUpOnSilentServer(t *testing.T) {
	l := listenLocal(t)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			defer c.Close() // hold the connection open, never greet
		}
	}()
	start := time.Now()
	err := sendMailWithTimeout(localMailConfig(l), nil, []byte("x"), 200*time.Millisecond)
	if err == nil {
		t.Fatal("a silent server was reported as a successful send")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("send took %v, the deadline was 200ms", d)
	}
}

// The bounded sender still speaks SMTP: a minimal server receives the message.
func TestSendMailDeliversToWorkingServer(t *testing.T) {
	l := listenLocal(t)
	got := make(chan string, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		r := bufio.NewReader(c)
		fmt.Fprint(c, "220 test ESMTP\r\n")
		var data strings.Builder
		inData := false
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			if inData {
				if line == ".\r\n" {
					inData = false
					fmt.Fprint(c, "250 queued\r\n")
					continue
				}
				data.WriteString(line)
				continue
			}
			switch cmd := strings.ToUpper(strings.TrimSpace(line)); {
			case strings.HasPrefix(cmd, "EHLO"):
				fmt.Fprint(c, "250-test\r\n250 8BITMIME\r\n")
			case cmd == "DATA":
				inData = true
				fmt.Fprint(c, "354 go\r\n")
			case cmd == "QUIT":
				fmt.Fprint(c, "221 bye\r\n")
				got <- data.String()
				return
			default:
				fmt.Fprint(c, "250 ok\r\n")
			}
		}
	}()
	if err := sendMailWithTimeout(localMailConfig(l), nil, []byte("Subject: hi\r\n\r\nhello"), 2*time.Second); err != nil {
		t.Fatalf("send to a working server failed: %v", err)
	}
	if body := <-got; !strings.Contains(body, "hello") {
		t.Fatalf("server received %q", body)
	}
}

// Only a few sends run at once; the next request is refused at once instead
// of queueing another goroutine and socket behind a slow SMTP server.
func TestContactRefusedWhileAllSendSlotsAreBusy(t *testing.T) {
	t.Setenv("SMTP_USER", "user")
	t.Setenv("SMTP_PASS", "pass")
	t.Setenv("SMTP_HOST", "127.0.0.1")
	t.Setenv("SMTP_PORT", "1") // never reached
	for i := 0; i < cap(contactSendSlots); i++ {
		contactSendSlots <- struct{}{}
	}
	t.Cleanup(func() {
		for len(contactSendSlots) > 0 {
			<-contactSendSlots
		}
	})
	body := `{"name":"A","email":"a@b.c","message":"hi"}`
	rec := httptest.NewRecorder()
	SendContact(rec, httptest.NewRequest(http.MethodPost, "/api/contact", strings.NewReader(body)))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503 while every send slot is busy", rec.Code)
	}
}

// WH-H9: the body cap is exact. A body of exactly maxContactBody bytes is
// decoded (and then refused only because no SMTP is configured); one byte
// more is refused as an invalid body before anything is read from it. The
// padding is leading JSON whitespace, so only the size tells the two apart.
func TestContactBodyCapIsExact(t *testing.T) {
	t.Setenv("SMTP_USER", "")
	t.Setenv("SMTP_PASS", "")
	form := `{"name":"A","email":"a@b.c","message":"hi"}`
	for _, c := range []struct {
		size int
		want int
	}{{maxContactBody, http.StatusServiceUnavailable}, {maxContactBody + 1, http.StatusBadRequest}} {
		body := strings.Repeat(" ", c.size-len(form)) + form
		rec := httptest.NewRecorder()
		SendContact(rec, httptest.NewRequest(http.MethodPost, "/api/contact", strings.NewReader(body)))
		if rec.Code != c.want {
			t.Fatalf("a %d-byte body: status %d %s, want %d", c.size, rec.Code, rec.Body, c.want)
		}
	}
}
