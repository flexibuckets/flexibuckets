package email

import (
	"errors"
	"log/slog"
	"net/http"
	"net/mail"
	"strings"

	"github.com/flexibuckets/flexibuckets/server/internal/audit"
	"github.com/flexibuckets/flexibuckets/server/internal/auth"
	"github.com/flexibuckets/flexibuckets/server/internal/httpx"
)

// Handler serves the admin's email settings. v1 returned the SMTP password
// and Resend key to the browser; v2 only says whether one is saved.
type Handler struct {
	svc        *Service
	audit      audit.Logger
	log        *slog.Logger
	trustProxy bool
}

type HTTPOptions struct {
	Audit      audit.Logger
	Logger     *slog.Logger
	TrustProxy bool
}

func NewHandler(svc *Service, o HTTPOptions) *Handler {
	if o.Audit == nil {
		o.Audit = audit.Nop{}
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	return &Handler{svc: svc, audit: o.Audit, log: o.Logger, trustProxy: o.TrustProxy}
}

// Routes needs an admin with a session.
func (h *Handler) Routes(mux *http.ServeMux, requireAdmin func(http.Handler) http.Handler) {
	r := func(pattern string, f http.HandlerFunc) { mux.Handle(pattern, requireAdmin(f)) }
	r("GET /api/v2/settings/email", h.get)
	r("PUT /api/v2/settings/email", h.put)
	r("DELETE /api/v2/settings/email", h.off)
	r("POST /api/v2/settings/email/test", h.test)
}

type smtpView struct {
	Host        string `json:"host"`
	Port        int    `json:"port"`
	User        string `json:"user"`
	Secure      bool   `json:"secure"`
	PasswordSet bool   `json:"passwordSet"`
}

type view struct {
	Configured bool      `json:"configured"`
	Provider   *string   `json:"provider"`
	From       string    `json:"from"`
	SMTP       *smtpView `json:"smtp"`
	Resend     *struct {
		APIKeySet bool `json:"apiKeySet"`
	} `json:"resend"`
}

func toView(c Config) view {
	v := view{Configured: c.ready(), From: c.From}
	if c.Provider != "" {
		p := c.Provider
		v.Provider = &p
	}
	switch c.Provider {
	case "SMTP":
		v.SMTP = &smtpView{Host: c.SMTP.Host, Port: c.SMTP.Port, User: c.SMTP.User, Secure: c.SMTP.Secure, PasswordSet: c.SMTP.Password != ""}
	case "RESEND":
		v.Resend = &struct {
			APIKeySet bool `json:"apiKeySet"`
		}{c.Resend.APIKey != ""}
	}
	return v
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	c, err := h.svc.Load(r.Context())
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"email": toView(c)})
}

type input struct {
	Provider string `json:"provider"`
	From     string `json:"from"`
	SMTP     *struct {
		Host     string  `json:"host"`
		Port     int     `json:"port"`
		User     string  `json:"user"`
		Password *string `json:"password"` // absent: keep the saved one
		Secure   bool    `json:"secure"`
	} `json:"smtp"`
	Resend *struct {
		APIKey *string `json:"apiKey"` // absent: keep the saved one
	} `json:"resend"`
}

type badInput string

func (e badInput) Error() string { return string(e) }

// merge validates in against the saved setup, keeping saved secrets that
// in leaves out.
func merge(saved Config, in input) (Config, error) {
	c := Config{Provider: strings.ToUpper(strings.TrimSpace(in.Provider)), From: strings.TrimSpace(in.From)}
	if _, err := mail.ParseAddress(c.From); err != nil {
		return Config{}, badInput(`"from" must be an email address, like "FlexiBuckets <noreply@example.com>".`)
	}
	switch c.Provider {
	case "SMTP":
		if in.SMTP == nil || strings.TrimSpace(in.SMTP.Host) == "" {
			return Config{}, badInput("SMTP needs a host.")
		}
		c.SMTP = SMTPConfig{Host: strings.TrimSpace(in.SMTP.Host), Port: in.SMTP.Port, User: strings.TrimSpace(in.SMTP.User), Secure: in.SMTP.Secure}
		if c.SMTP.Port == 0 {
			c.SMTP.Port = 587
		}
		if c.SMTP.Port < 1 || c.SMTP.Port > 65535 {
			return Config{}, badInput("The SMTP port must be 1–65535.")
		}
		switch {
		case in.SMTP.Password != nil:
			c.SMTP.Password = *in.SMTP.Password
		case saved.Provider == "SMTP":
			c.SMTP.Password = saved.SMTP.Password
		}
		if c.SMTP.User != "" && c.SMTP.Password == "" {
			return Config{}, badInput("Give the SMTP password for that user.")
		}
	case "RESEND":
		switch {
		case in.Resend != nil && in.Resend.APIKey != nil:
			c.Resend.APIKey = strings.TrimSpace(*in.Resend.APIKey)
		case saved.Provider == "RESEND":
			c.Resend.APIKey = saved.Resend.APIKey
		}
		if c.Resend.APIKey == "" {
			return Config{}, badInput("Resend needs an API key.")
		}
	default:
		return Config{}, badInput(`provider must be "SMTP" or "RESEND".`)
	}
	return c, nil
}

func (h *Handler) put(w http.ResponseWriter, r *http.Request) {
	var in input
	if !httpx.Decode(w, r, &in, 16<<10) {
		return
	}
	saved, err := h.svc.Load(r.Context())
	if err != nil {
		h.fail(w, err)
		return
	}
	c, err := merge(saved, in)
	if err != nil {
		h.fail(w, err)
		return
	}
	if err := h.svc.Save(r.Context(), c); err != nil {
		h.fail(w, err)
		return
	}
	h.log.Info("email settings saved", "provider", c.Provider)
	h.audit.Log(r.Context(), h.entry(r, map[string]any{"email": c.Provider}))
	httpx.JSON(w, http.StatusOK, map[string]any{"email": toView(c)})
}

func (h *Handler) off(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.Save(r.Context(), Config{}); err != nil {
		h.fail(w, err)
		return
	}
	h.audit.Log(r.Context(), h.entry(r, map[string]any{"email": "off"}))
	w.WriteHeader(http.StatusNoContent)
}

// test sends a test email to "to", or to the admin. It reports the
// provider's error so the admin can fix the settings.
func (h *Handler) test(w http.ResponseWriter, r *http.Request) {
	var in struct {
		To string `json:"to"`
	}
	if r.ContentLength != 0 && !httpx.Decode(w, r, &in, 4<<10) {
		return
	}
	p, _ := auth.FromContext(r.Context())
	to := strings.TrimSpace(in.To)
	if to == "" {
		to = p.User.Email
	}
	if _, err := mail.ParseAddress(to); err != nil {
		httpx.ErrorCode(w, http.StatusBadRequest, "invalid", `"to" must be an email address.`)
		return
	}
	if err := h.svc.Send(r.Context(), Test(to)); err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"sent": true, "to": to})
}

func (h *Handler) entry(r *http.Request, details map[string]any) audit.Entry {
	p, _ := auth.FromContext(r.Context())
	return audit.Entry{UserID: p.User.ID, Action: "SETTINGS_UPDATE", ResourceType: "settings", ResourceID: settingsID,
		ResourceName: "email", Details: details, IP: auth.ClientIP(r, h.trustProxy), UserAgent: r.UserAgent()}
}

func (h *Handler) fail(w http.ResponseWriter, err error) {
	var bad badInput
	var se *SendError
	switch {
	case errors.As(err, &bad):
		httpx.ErrorCode(w, http.StatusBadRequest, "invalid", string(bad))
	case errors.Is(err, ErrNotConfigured):
		httpx.ErrorCode(w, http.StatusConflict, "not_configured", "Email isn't set up yet.")
	case errors.As(err, &se):
		httpx.ErrorCode(w, http.StatusBadGateway, "send_failed", se.Err.Error())
	default:
		h.log.Error("email settings", "err", err)
		httpx.Error(w, http.StatusInternalServerError, "Something went wrong")
	}
}
