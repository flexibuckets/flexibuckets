// Package email sends mail through the provider an admin set up: SMTP or
// Resend. The settings live in v1's "settings" row ("default"), with the
// SMTP password and Resend API key encrypted the way v1 did, so a v1
// install's email setup carries over.
package email

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/flexibuckets/flexibuckets/server/internal/crypto"
)

// ErrNotConfigured: no provider is set up.
var ErrNotConfigured = errors.New("email: not configured")

// SendError wraps a provider's refusal, for admins to read.
type SendError struct{ Err error }

func (e *SendError) Error() string { return "email: " + e.Err.Error() }
func (e *SendError) Unwrap() error { return e.Err }

type SMTPConfig struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	User     string `json:"user"`
	Password string `json:"password,omitempty"`
	// Secure means TLS from the start (port 465), as in v1 (nodemailer).
	// Otherwise STARTTLS is used whenever the server offers it.
	Secure bool `json:"secure"`
}

type ResendConfig struct {
	APIKey string `json:"apiKey,omitempty"`
}

// Config is the email setup. Provider "" means email is off.
type Config struct {
	Provider string // "SMTP" or "RESEND"
	From     string
	SMTP     SMTPConfig
	Resend   ResendConfig
}

type Message struct {
	To      string
	Subject string
	Text    string
	HTML    string
}

type Options struct {
	Cipher    *crypto.Cipher
	Logger    *slog.Logger
	ResendURL string // tests
	Timeout   time.Duration
}

type Service struct {
	pool   *pgxpool.Pool
	cipher *crypto.Cipher
	log    *slog.Logger
	o      Options
	http   *http.Client
}

func NewService(pool *pgxpool.Pool, o Options) *Service {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.ResendURL == "" {
		o.ResendURL = "https://api.resend.com/emails"
	}
	if o.Timeout == 0 {
		o.Timeout = 30 * time.Second
	}
	return &Service{pool: pool, cipher: o.Cipher, log: o.Logger, o: o, http: &http.Client{Timeout: o.Timeout}}
}

const settingsID = "default"

func (s *Service) open(v string) (string, error) {
	if s.cipher == nil || !strings.HasPrefix(v, crypto.Prefix) {
		return v, nil
	}
	return s.cipher.Decrypt(v)
}

func (s *Service) seal(v string) (string, error) {
	if s.cipher == nil || v == "" {
		return v, nil
	}
	return s.cipher.Encrypt(v)
}

// Load reads the setup, secrets decrypted.
func (s *Service) Load(ctx context.Context) (Config, error) {
	var provider, from *string
	var smtpRaw, resendRaw []byte
	err := s.pool.QueryRow(ctx, `SELECT "emailProvider"::text, "emailFrom", "smtpConfig", "resendConfig" FROM "settings" WHERE "id" = $1`, settingsID).
		Scan(&provider, &from, &smtpRaw, &resendRaw)
	if errors.Is(err, pgx.ErrNoRows) {
		return Config{}, nil
	}
	if err != nil {
		return Config{}, err
	}
	var c Config
	if provider != nil {
		c.Provider = *provider
	}
	if from != nil {
		c.From = *from
	}
	if len(smtpRaw) > 0 && string(smtpRaw) != "null" {
		// v1 stored the port as a number or a string.
		var raw struct {
			Host     string          `json:"host"`
			Port     json.RawMessage `json:"port"`
			User     string          `json:"user"`
			Password string          `json:"password"`
			Secure   any             `json:"secure"`
		}
		if err := json.Unmarshal(smtpRaw, &raw); err != nil {
			return Config{}, fmt.Errorf("email: smtp settings: %w", err)
		}
		c.SMTP = SMTPConfig{Host: raw.Host, User: raw.User}
		c.SMTP.Port, _ = strconv.Atoi(strings.Trim(string(raw.Port), `"`))
		if c.SMTP.Port == 0 {
			c.SMTP.Port = 587
		}
		c.SMTP.Secure = raw.Secure == true || raw.Secure == "true"
		if c.SMTP.Password, err = s.open(raw.Password); err != nil {
			return Config{}, fmt.Errorf("email: smtp password: %w", err)
		}
	}
	if len(resendRaw) > 0 && string(resendRaw) != "null" {
		var raw struct {
			APIKey string `json:"apiKey"`
		}
		if err := json.Unmarshal(resendRaw, &raw); err != nil {
			return Config{}, fmt.Errorf("email: resend settings: %w", err)
		}
		if c.Resend.APIKey, err = s.open(raw.APIKey); err != nil {
			return Config{}, fmt.Errorf("email: resend key: %w", err)
		}
	}
	return c, nil
}

func (c Config) ready() bool {
	switch {
	case c.From == "":
		return false
	case c.Provider == "SMTP":
		return c.SMTP.Host != ""
	case c.Provider == "RESEND":
		return c.Resend.APIKey != ""
	}
	return false
}

// Configured reports whether mail can be sent.
func (s *Service) Configured(ctx context.Context) bool {
	c, err := s.Load(ctx)
	if err != nil {
		s.log.Warn("email settings unreadable", "err", err)
		return false
	}
	return c.ready()
}

// Save stores the setup, encrypting secrets. Provider "" turns email off.
func (s *Service) Save(ctx context.Context, c Config) error {
	var provider, from any
	var smtpJSON, resendJSON any
	if c.Provider != "" {
		provider, from = c.Provider, c.From
	}
	switch c.Provider {
	case "SMTP":
		pw, err := s.seal(c.SMTP.Password)
		if err != nil {
			return err
		}
		b, _ := json.Marshal(map[string]any{"host": c.SMTP.Host, "port": c.SMTP.Port, "user": c.SMTP.User, "password": pw, "secure": c.SMTP.Secure})
		smtpJSON = b
	case "RESEND":
		k, err := s.seal(c.Resend.APIKey)
		if err != nil {
			return err
		}
		b, _ := json.Marshal(map[string]any{"apiKey": k, "from": c.From})
		resendJSON = b
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO "settings" ("id", "emailProvider", "emailFrom", "smtpConfig", "resendConfig", "updatedAt")
		VALUES ($1, $2::text::"EmailProvider", $3, $4::jsonb, $5::jsonb, (now() AT TIME ZONE 'UTC'))
		ON CONFLICT ("id") DO UPDATE SET "emailProvider" = EXCLUDED."emailProvider", "emailFrom" = EXCLUDED."emailFrom",
			"smtpConfig" = EXCLUDED."smtpConfig", "resendConfig" = EXCLUDED."resendConfig", "updatedAt" = EXCLUDED."updatedAt"`,
		settingsID, provider, from, smtpJSON, resendJSON)
	return err
}

// Send delivers m with the saved setup.
func (s *Service) Send(ctx context.Context, m Message) error {
	c, err := s.Load(ctx)
	if err != nil {
		return err
	}
	return s.SendWith(ctx, c, m)
}

// SendWith delivers m with c, e.g. to try settings before saving them.
func (s *Service) SendWith(ctx context.Context, c Config, m Message) error {
	if !c.ready() {
		return ErrNotConfigured
	}
	if _, err := mail.ParseAddress(m.To); err != nil {
		return fmt.Errorf("email: bad recipient: %w", err)
	}
	var err error
	switch c.Provider {
	case "SMTP":
		err = s.sendSMTP(ctx, c, m)
	case "RESEND":
		err = s.sendResend(ctx, c, m)
	}
	if err != nil {
		return &SendError{Err: err}
	}
	return nil
}

func oneLine(s string) string { return strings.NewReplacer("\r", " ", "\n", " ").Replace(s) }

// build makes a multipart/alternative message with text and HTML parts.
func build(from, to string, m Message, now time.Time) ([]byte, error) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for _, part := range []struct{ typ, content string }{{"text/plain", m.Text}, {"text/html", m.HTML}} {
		if part.content == "" {
			continue
		}
		w, err := mw.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {part.typ + "; charset=utf-8"},
			"Content-Transfer-Encoding": {"quoted-printable"},
		})
		if err != nil {
			return nil, err
		}
		qp := quotedprintable.NewWriter(w)
		if _, err := io.WriteString(qp, part.content); err != nil {
			return nil, err
		}
		qp.Close()
	}
	mw.Close()

	domain := "flexibuckets.local"
	if a, err := mail.ParseAddress(from); err == nil {
		if _, d, ok := strings.Cut(a.Address, "@"); ok {
			domain = d
		}
	}
	id := make([]byte, 12)
	_, _ = rand.Read(id)
	var msg bytes.Buffer
	for _, h := range [][2]string{
		{"From", oneLine(from)},
		{"To", oneLine(to)},
		{"Subject", mime.QEncoding.Encode("utf-8", oneLine(m.Subject))},
		{"Date", now.Format(time.RFC1123Z)},
		{"Message-ID", "<" + hex.EncodeToString(id) + "@" + domain + ">"},
		{"MIME-Version", "1.0"},
		{"Content-Type", "multipart/alternative; boundary=" + mw.Boundary()},
	} {
		msg.WriteString(h[0] + ": " + h[1] + "\r\n")
	}
	msg.WriteString("\r\n")
	msg.Write(body.Bytes())
	return msg.Bytes(), nil
}

func (s *Service) sendSMTP(ctx context.Context, c Config, m Message) error {
	fromAddr, err := mail.ParseAddress(c.From)
	if err != nil {
		return fmt.Errorf("the From address %q isn't valid", c.From)
	}
	toAddr, _ := mail.ParseAddress(m.To)
	msg, err := build(c.From, m.To, m, time.Now())
	if err != nil {
		return err
	}
	addr := net.JoinHostPort(c.SMTP.Host, strconv.Itoa(c.SMTP.Port))
	tlsConf := &tls.Config{ServerName: c.SMTP.Host, MinVersion: tls.VersionTLS12}
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	var conn net.Conn
	if c.SMTP.Secure {
		conn, err = tls.DialWithDialer(dialer, "tcp", addr, tlsConf)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return err
	}
	deadline := time.Now().Add(s.o.Timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)
	cl, err := smtp.NewClient(conn, c.SMTP.Host)
	if err != nil {
		conn.Close()
		return err
	}
	defer cl.Close()
	if !c.SMTP.Secure {
		if ok, _ := cl.Extension("STARTTLS"); ok {
			if err := cl.StartTLS(tlsConf); err != nil {
				return err
			}
		}
	}
	if c.SMTP.User != "" {
		if ok, _ := cl.Extension("AUTH"); !ok {
			return errors.New("the server doesn't offer AUTH; leave the user empty or check the port")
		}
		// PlainAuth refuses to send the password without TLS, except to
		// localhost.
		if err := cl.Auth(smtp.PlainAuth("", c.SMTP.User, c.SMTP.Password, c.SMTP.Host)); err != nil {
			return err
		}
	}
	if err := cl.Mail(fromAddr.Address); err != nil {
		return err
	}
	if err := cl.Rcpt(toAddr.Address); err != nil {
		return err
	}
	w, err := cl.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return cl.Quit()
}

func (s *Service) sendResend(ctx context.Context, c Config, m Message) error {
	body, _ := json.Marshal(map[string]any{"from": c.From, "to": []string{m.To}, "subject": m.Subject, "html": m.HTML, "text": m.Text})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.o.ResendURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Resend.APIKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 == 2 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return nil
	}
	var e struct {
		Message string `json:"message"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&e)
	if e.Message == "" {
		e.Message = resp.Status
	}
	return fmt.Errorf("Resend refused it: %s", e.Message)
}
