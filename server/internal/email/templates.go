package email

import (
	"bytes"
	"context"
	"html/template"
	"strings"
	"time"
)

var layout = template.Must(template.New("mail").Parse(`<!DOCTYPE html>
<html><body style="margin:0;padding:24px;background:#f6f6f4;font-family:-apple-system,Segoe UI,Roboto,sans-serif;color:#1d1d1b">
<div style="max-width:520px;margin:0 auto;background:#fff;border-radius:8px;padding:28px">
<p style="margin:0 0 20px;font-weight:600">FlexiBuckets</p>
{{range .Paras}}<p style="margin:0 0 16px;line-height:1.5">{{.}}</p>{{end}}
{{if .Button}}<p style="margin:24px 0"><a href="{{.Link}}" style="background:#1d1d1b;color:#fff;padding:10px 18px;border-radius:6px;text-decoration:none;display:inline-block">{{.Button}}</a></p>
<p style="margin:0 0 16px;font-size:13px;color:#666;word-break:break-all">Or open this link: {{.Link}}</p>{{end}}
{{range .Notes}}<p style="margin:0 0 8px;font-size:13px;color:#666">{{.}}</p>{{end}}
</div></body></html>`))

type page struct {
	Paras        []string
	Button, Link string
	Notes        []string
}

func render(subject string, p page) Message {
	var html bytes.Buffer
	_ = layout.Execute(&html, p)
	var text strings.Builder
	for _, s := range p.Paras {
		text.WriteString(s + "\n\n")
	}
	if p.Link != "" {
		text.WriteString(p.Button + ": " + p.Link + "\n\n")
	}
	for _, s := range p.Notes {
		text.WriteString(s + "\n")
	}
	return Message{Subject: subject, Text: text.String(), HTML: html.String()}
}

// PasswordReset is the reset email. ttl says how long the link works.
func PasswordReset(to, name, link string, ttl time.Duration) Message {
	hello := "Hi,"
	if name != "" {
		hello = "Hi " + name + ","
	}
	m := render("Reset your FlexiBuckets password", page{
		Paras:  []string{hello, "Someone asked to reset the password for your FlexiBuckets account. If it was you, choose a new password:"},
		Button: "Choose a new password", Link: link,
		Notes: []string{"The link works once, for " + ttl.String() + ". Using it signs you out everywhere.",
			"If you didn't ask for this, ignore this email; your password stays the same."},
	})
	m.To = to
	return m
}

// Test is the email admins send to check their settings.
func Test(to string) Message {
	m := render("FlexiBuckets test email", page{
		Paras: []string{"This is a test email from FlexiBuckets.", "If you can read it, email is set up correctly."},
	})
	m.To = to
	return m
}

// SendPasswordReset makes the service an auth.ResetMailer.
func (s *Service) SendPasswordReset(ctx context.Context, to, name, link string, ttl time.Duration) error {
	return s.Send(ctx, PasswordReset(to, name, link, ttl))
}
