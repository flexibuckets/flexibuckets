package email

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/flexibuckets/flexibuckets/server/internal/crypto"
	"github.com/flexibuckets/flexibuckets/server/internal/db"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

// fakeSMTP is a minimal SMTP server: EHLO with AUTH PLAIN, MAIL, RCPT,
// DATA. It records the envelope, the AUTH line and the message.
type fakeSMTP struct {
	ln                     net.Listener
	auth, from, rcpt, data string
	done                   chan struct{}
}

func newFakeSMTP(t *testing.T, offerAuth bool) *fakeSMTP {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeSMTP{ln: ln, done: make(chan struct{})}
	t.Cleanup(func() { ln.Close() })
	go func() {
		defer close(f.done)
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		r := bufio.NewReader(c)
		say := func(s string) { io.WriteString(c, s+"\r\n") }
		say("220 fake ESMTP")
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			cmd := strings.ToUpper(strings.SplitN(line, " ", 2)[0])
			switch cmd {
			case "EHLO", "HELO":
				if offerAuth {
					say("250-fake")
					say("250 AUTH PLAIN")
				} else {
					say("250 fake")
				}
			case "AUTH":
				f.auth = line
				say("235 ok")
			case "MAIL":
				f.from = line
				say("250 ok")
			case "RCPT":
				f.rcpt = line
				say("250 ok")
			case "DATA":
				say("354 go")
				var b strings.Builder
				for {
					l, err := r.ReadString('\n')
					if err != nil || l == ".\r\n" {
						break
					}
					b.WriteString(l)
				}
				f.data = b.String()
				say("250 queued")
			case "QUIT":
				say("221 bye")
				return
			default:
				say("250 ok")
			}
		}
	}()
	return f
}

func (f *fakeSMTP) port() int { return f.ln.Addr().(*net.TCPAddr).Port }

func TestSMTPSend(t *testing.T) {
	f := newFakeSMTP(t, true)
	s := NewService(nil, Options{Logger: quiet, Timeout: 5 * time.Second})
	c := Config{Provider: "SMTP", From: "FlexiBuckets <noreply@example.com>",
		SMTP: SMTPConfig{Host: "127.0.0.1", Port: f.port(), User: "mailer", Password: "s3cret"}}
	m := PasswordReset("ann@example.com", "Ann", "https://files.test/reset-password#token=abc", time.Hour)
	m.Subject = "Résumé\r\nBcc: evil@example.com" // non-ASCII, and a header injection attempt
	if err := s.SendWith(context.Background(), c, m); err != nil {
		t.Fatal(err)
	}
	<-f.done
	plain, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(f.auth, "AUTH PLAIN "))
	if string(plain) != "\x00mailer\x00s3cret" || f.from != "MAIL FROM:<noreply@example.com>" || f.rcpt != "RCPT TO:<ann@example.com>" {
		t.Fatalf("auth %q from %q rcpt %q", plain, f.from, f.rcpt)
	}
	msg, err := mail.ReadMessage(strings.NewReader(f.data))
	if err != nil {
		t.Fatal(err)
	}
	if msg.Header.Get("Bcc") != "" {
		t.Fatal("header injected")
	}
	subj, _ := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	if subj != "Résumé  Bcc: evil@example.com" {
		t.Fatalf("subject = %q", subj)
	}
	_, params, _ := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	mr := multipart.NewReader(msg.Body, params["boundary"])
	var types []string
	for {
		p, err := mr.NextPart()
		if err != nil {
			break
		}
		b, _ := io.ReadAll(p) // the reader undoes quoted-printable
		types = append(types, p.Header.Get("Content-Type"))
		if !strings.Contains(string(b), "https://files.test/reset-password#token=abc") {
			t.Fatalf("%s part lacks the link: %s", p.Header.Get("Content-Type"), b)
		}
	}
	if len(types) != 2 {
		t.Fatalf("parts = %v", types)
	}
}

func TestSMTPUserWithoutAuth(t *testing.T) {
	// A user is set but the server offers no AUTH (wrong port, or a relay):
	// say so instead of sending unauthenticated.
	f := newFakeSMTP(t, false)
	s := NewService(nil, Options{Logger: quiet, Timeout: 5 * time.Second})
	c := Config{Provider: "SMTP", From: "noreply@example.com",
		SMTP: SMTPConfig{Host: "127.0.0.1", Port: f.port(), User: "mailer", Password: "s3cret"}}
	err := s.SendWith(context.Background(), c, Test("ann@example.com"))
	if err == nil || !strings.Contains(err.Error(), "doesn't offer AUTH") {
		t.Fatalf("err = %v", err)
	}
	if f.from != "" {
		t.Fatal("sent anyway")
	}
}

func TestResendSend(t *testing.T) {
	var got map[string]any
	var authz string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authz = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&got)
		if got["from"] == "blocked@example.com" {
			w.WriteHeader(403)
			io.WriteString(w, `{"message":"domain not verified"}`)
			return
		}
		io.WriteString(w, `{"id":"1"}`)
	}))
	defer srv.Close()
	s := NewService(nil, Options{Logger: quiet, ResendURL: srv.URL})
	c := Config{Provider: "RESEND", From: "noreply@example.com", Resend: ResendConfig{APIKey: "re_123"}}
	if err := s.SendWith(context.Background(), c, Test("ann@example.com")); err != nil {
		t.Fatal(err)
	}
	if authz != "Bearer re_123" || got["to"].([]any)[0] != "ann@example.com" || got["subject"] != "FlexiBuckets test email" {
		t.Fatalf("sent %v with %q", got, authz)
	}
	c.From = "blocked@example.com"
	if err := s.SendWith(context.Background(), c, Test("ann@example.com")); err == nil || !strings.Contains(err.Error(), "domain not verified") {
		t.Fatalf("err = %v", err)
	}
	if err := s.SendWith(context.Background(), Config{}, Test("ann@example.com")); err != ErrNotConfigured {
		t.Fatalf("off = %v", err)
	}
}

func TestSettingsV1RowAndRoundTrip(t *testing.T) {
	url := os.Getenv("FB_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("FB_TEST_DATABASE_URL not set; skipping Postgres test")
	}
	ctx := context.Background()
	pool, err := db.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, pool, quiet); err != nil {
		t.Fatal(err)
	}
	cipher, _ := crypto.NewCipher(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	s := NewService(pool, Options{Cipher: cipher, Logger: quiet})
	if s.Configured(ctx) {
		t.Fatal("configured with no row")
	}
	// v1's row: port as a string, secure as a string, password encrypted.
	enc, _ := cipher.Encrypt("smtp-pass")
	if _, err := pool.Exec(ctx, `INSERT INTO "settings" ("id", "allowSignups", "emailProvider", "emailFrom", "smtpConfig", "updatedAt")
		VALUES ('default', true, 'SMTP', 'noreply@example.com', $1::jsonb, now())`,
		`{"host":"smtp.example.com","port":"465","user":"u","password":"`+enc+`","secure":"true"}`); err != nil {
		t.Fatal(err)
	}
	c, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if c.SMTP != (SMTPConfig{Host: "smtp.example.com", Port: 465, User: "u", Password: "smtp-pass", Secure: true}) || !s.Configured(ctx) {
		t.Fatalf("v1 row = %+v", c)
	}
	// Saving Resend keeps allowSignups, encrypts the key.
	if err := s.Save(ctx, Config{Provider: "RESEND", From: "a@example.com", Resend: ResendConfig{APIKey: "re_key"}}); err != nil {
		t.Fatal(err)
	}
	var raw string
	var signups bool
	_ = pool.QueryRow(ctx, `SELECT "resendConfig"::text, "allowSignups" FROM "settings" WHERE "id" = 'default'`).Scan(&raw, &signups)
	if strings.Contains(raw, "re_key") || !strings.Contains(raw, "enc:") || !signups {
		t.Fatalf("stored %s, signups %v", raw, signups)
	}
	if c, _ := s.Load(ctx); c.Resend.APIKey != "re_key" || c.Provider != "RESEND" || c.SMTP.Host != "" {
		t.Fatalf("loaded = %+v", c)
	}
	if err := s.Save(ctx, Config{}); err != nil || s.Configured(ctx) {
		t.Fatalf("off: %v", err)
	}
}
