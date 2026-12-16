package auth

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/flexibuckets/flexibuckets/server/internal/httpx"
)

const CookieName = "fb_session"

// Method says how a request was authenticated.
type Method string

const (
	MethodSession Method = "session"
	MethodAPIKey  Method = "api_key"
)

type Principal struct {
	User   User
	Method Method
	Key    APIKey // set when Method is MethodAPIKey
}

type ctxKey struct{}

// FromContext returns the authenticated principal, if any.
func FromContext(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(ctxKey{}).(Principal)
	return p, ok
}

type HTTPOptions struct {
	// SecureCookie: nil means decide per request (HTTPS or X-Forwarded-Proto).
	SecureCookie *bool
	TrustProxy   bool
	// PublicURL, if set, is accepted as a request Origin in addition to Host.
	PublicURL string
	// PublicURLs, if set, replaces PublicURL with the origins the server
	// currently answers on (it changes when an admin sets a domain).
	PublicURLs func() []string
	SessionTTL time.Duration
	Logger     *slog.Logger
}

type Handler struct {
	svc  *Service
	opts HTTPOptions
	log  *slog.Logger
}

func NewHandler(svc *Service, o HTTPOptions) *Handler {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.SessionTTL == 0 {
		o.SessionTTL = svc.ttl
	}
	return &Handler{svc: svc, opts: o, log: o.Logger}
}

// Routes registers the /api/v2/auth endpoints.
func (h *Handler) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v2/auth/setup", h.setup)
	mux.HandleFunc("POST /api/v2/auth/register", h.register)
	mux.HandleFunc("POST /api/v2/auth/login", h.login)
	mux.HandleFunc("POST /api/v2/auth/logout", h.logout)
	mux.Handle("GET /api/v2/auth/me", h.RequireUser(http.HandlerFunc(h.me)))
	mux.Handle("PATCH /api/v2/auth/me", h.RequireSession(http.HandlerFunc(h.updateMe)))
	mux.HandleFunc("POST /api/v2/auth/password/forgot", h.forgotPassword)
	mux.HandleFunc("POST /api/v2/auth/password/reset", h.resetPassword)
	mux.Handle("PUT /api/v2/auth/password", h.RequireSession(http.HandlerFunc(h.changePassword)))
}

func (h *Handler) setup(w http.ResponseWriter, r *http.Request) {
	needs, allowed, err := h.svc.SetupState(r.Context())
	if err != nil {
		h.serverError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]bool{"needsSetup": needs, "signupsAllowed": allowed,
		"passwordReset": h.svc.ResetAvailable(r.Context())})
}

func (h *Handler) updateMe(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name *string `json:"name"`
	}
	if !httpx.Decode(w, r, &in, 4<<10) {
		return
	}
	p, _ := FromContext(r.Context())
	if in.Name == nil {
		httpx.JSON(w, http.StatusOK, map[string]any{"user": p.User})
		return
	}
	u, err := h.svc.UpdateProfile(r.Context(), p.User.ID, *in.Name, h.meta(r))
	var ve *ValidationError
	switch {
	case errors.As(err, &ve):
		httpx.Error(w, http.StatusBadRequest, ve.Msg)
	case err != nil:
		h.serverError(w, err)
	default:
		httpx.JSON(w, http.StatusOK, map[string]any{"user": u})
	}
}

func (h *Handler) forgotPassword(w http.ResponseWriter, r *http.Request) {
	if !h.originAllowed(r, false) {
		httpx.Error(w, http.StatusForbidden, "Cross-site request refused")
		return
	}
	var in struct {
		Email string `json:"email"`
	}
	if !httpx.Decode(w, r, &in, 4<<10) {
		return
	}
	err := h.svc.ForgotPassword(r.Context(), in.Email, h.meta(r))
	var ve *ValidationError
	switch {
	case errors.As(err, &ve):
		httpx.Error(w, http.StatusBadRequest, ve.Msg)
	case errors.Is(err, ErrRateLimited):
		w.Header().Set("Retry-After", "900")
		httpx.Error(w, http.StatusTooManyRequests, "Too many requests. Try again later.")
	case err != nil:
		h.serverError(w, err)
	default:
		httpx.JSON(w, http.StatusAccepted, map[string]string{
			"message": "If that address has an account, a reset link is on its way."})
	}
}

func (h *Handler) resetPassword(w http.ResponseWriter, r *http.Request) {
	if !h.originAllowed(r, false) {
		httpx.Error(w, http.StatusForbidden, "Cross-site request refused")
		return
	}
	var in struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if !httpx.Decode(w, r, &in, 4<<10) {
		return
	}
	err := h.svc.ResetPassword(r.Context(), in.Token, in.Password, h.meta(r))
	var ve *ValidationError
	switch {
	case errors.As(err, &ve):
		httpx.Error(w, http.StatusBadRequest, ve.Msg)
	case errors.Is(err, ErrBadResetToken):
		httpx.ErrorCode(w, http.StatusBadRequest, "invalid_token", "This reset link is invalid, used or expired. Ask for a new one.")
	case err != nil:
		h.serverError(w, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *Handler) changePassword(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Current string `json:"currentPassword"`
		New     string `json:"newPassword"`
	}
	if !httpx.Decode(w, r, &in, 4<<10) {
		return
	}
	p, _ := FromContext(r.Context())
	token := ""
	if c, err := r.Cookie(CookieName); err == nil {
		token = c.Value
	}
	err := h.svc.ChangePassword(r.Context(), p.User.ID, token, in.Current, in.New, h.meta(r))
	var ve *ValidationError
	switch {
	case errors.As(err, &ve):
		httpx.Error(w, http.StatusBadRequest, ve.Msg)
	case errors.Is(err, ErrRateLimited):
		w.Header().Set("Retry-After", "900")
		httpx.Error(w, http.StatusTooManyRequests, "Too many attempts. Try again later.")
	case err != nil:
		h.serverError(w, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

type credentials struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	Name     string `json:"name"`
}

func (h *Handler) register(w http.ResponseWriter, r *http.Request) {
	if !h.originAllowed(r, false) {
		httpx.Error(w, http.StatusForbidden, "Cross-site request refused")
		return
	}
	var in credentials
	if !httpx.Decode(w, r, &in, 16<<10) {
		return
	}
	meta := h.meta(r)
	u, err := h.svc.Register(r.Context(), in.Email, in.Password, in.Name, meta)
	var ve *ValidationError
	switch {
	case errors.As(err, &ve):
		httpx.Error(w, http.StatusBadRequest, ve.Msg)
		return
	case errors.Is(err, ErrSignupsOff):
		httpx.Error(w, http.StatusForbidden, "Signups are currently disabled")
		return
	case errors.Is(err, ErrEmailTaken):
		httpx.Error(w, http.StatusConflict, "An account with this email already exists")
		return
	case err != nil:
		h.serverError(w, err)
		return
	}
	// Sign the new user in straight away.
	u, token, err := h.svc.Login(r.Context(), u.Email, in.Password, meta)
	if err != nil {
		h.serverError(w, err)
		return
	}
	h.setCookie(w, r, token)
	httpx.JSON(w, http.StatusCreated, map[string]any{"user": u})
}

func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	if !h.originAllowed(r, false) {
		httpx.Error(w, http.StatusForbidden, "Cross-site request refused")
		return
	}
	var in credentials
	if !httpx.Decode(w, r, &in, 16<<10) {
		return
	}
	u, token, err := h.svc.Login(r.Context(), in.Email, in.Password, h.meta(r))
	switch {
	case errors.Is(err, ErrRateLimited):
		w.Header().Set("Retry-After", "900")
		httpx.Error(w, http.StatusTooManyRequests, "Too many sign-in attempts. Try again later.")
		return
	case errors.Is(err, ErrBadLogin):
		httpx.Error(w, http.StatusUnauthorized, "Invalid email or password")
		return
	case err != nil:
		h.serverError(w, err)
		return
	}
	// Drop any session this browser already had.
	if c, err := r.Cookie(CookieName); err == nil {
		_ = h.svc.Logout(r.Context(), c.Value)
	}
	h.setCookie(w, r, token)
	httpx.JSON(w, http.StatusOK, map[string]any{"user": u})
}

func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie(CookieName)
	if err == nil {
		if !h.originAllowed(r, true) {
			httpx.Error(w, http.StatusForbidden, "Cross-site request refused")
			return
		}
		if err := h.svc.Logout(r.Context(), c.Value); err != nil {
			h.serverError(w, err)
			return
		}
	}
	h.clearCookie(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) me(w http.ResponseWriter, r *http.Request) {
	p, _ := FromContext(r.Context())
	httpx.JSON(w, http.StatusOK, map[string]any{"user": p.User, "authMethod": p.Method})
}

// Authenticate attaches the principal for a valid Bearer API key or session
// cookie. Requests with neither pass through unauthenticated. A cookie-
// authenticated unsafe request from another origin is refused (CSRF).
func (h *Handler) Authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		// v1 clients send the key in X-API-Key; v2 also accepts a Bearer token.
		key, hasKey := strings.TrimSpace(r.Header.Get("X-API-Key")), r.Header.Get("X-API-Key") != ""
		if authz := r.Header.Get("Authorization"); authz != "" && !hasKey {
			scheme, k, ok := strings.Cut(authz, " ")
			if !ok || !strings.EqualFold(scheme, "Bearer") {
				httpx.Error(w, http.StatusUnauthorized, "Unsupported Authorization header")
				return
			}
			key, hasKey = strings.TrimSpace(k), true
		}
		if hasKey {
			u, k, err := h.svc.UserForAPIKey(ctx, key)
			if errors.Is(err, ErrNotFound) {
				httpx.Error(w, http.StatusUnauthorized, "Invalid or expired API key")
				return
			} else if err != nil {
				h.serverError(w, err)
				return
			}
			if k.ReadOnly && !isSafeMethod(r.Method) {
				httpx.ErrorCode(w, http.StatusForbidden, "read_only_key", "This API key can only read.")
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, ctxKey{}, Principal{User: u, Method: MethodAPIKey, Key: k})))
			return
		}
		if c, err := r.Cookie(CookieName); err == nil && c.Value != "" {
			u, err := h.svc.UserForSession(ctx, c.Value)
			switch {
			case errors.Is(err, ErrNotFound):
				h.clearCookie(w, r)
			case err != nil:
				h.serverError(w, err)
				return
			default:
				if !h.originAllowed(r, true) {
					httpx.Error(w, http.StatusForbidden, "Cross-site request refused")
					return
				}
				r = r.WithContext(context.WithValue(ctx, ctxKey{}, Principal{User: u, Method: MethodSession}))
			}
		}
		next.ServeHTTP(w, r)
	})
}

// RequireUser answers 401 unless Authenticate found a principal.
func (h *Handler) RequireUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := FromContext(r.Context()); !ok {
			httpx.Error(w, http.StatusUnauthorized, "Sign in required")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// RequireSession is RequireUser for signed-in people only: API keys are
// refused, so a leaked key can't mint more keys or change the account.
func (h *Handler) RequireSession(next http.Handler) http.Handler {
	return h.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p, _ := FromContext(r.Context()); p.Method != MethodSession {
			httpx.ErrorCode(w, http.StatusForbidden, "session_required", "Sign in to do this; API keys can't.")
			return
		}
		next.ServeHTTP(w, r)
	}))
}

// RequireAdminSession is RequireAdmin for signed-in admins only, not keys.
func (h *Handler) RequireAdminSession(next http.Handler) http.Handler {
	return h.RequireSession(h.RequireAdmin(next))
}

// RequireAdmin answers 401/403 unless the principal is an instance admin.
func (h *Handler) RequireAdmin(next http.Handler) http.Handler {
	return h.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p, _ := FromContext(r.Context()); !p.User.IsAdmin {
			httpx.Error(w, http.StatusForbidden, "Admin access required")
			return
		}
		next.ServeHTTP(w, r)
	}))
}

func isSafeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

// originAllowed is the CSRF check for cookie-based requests. Safe methods
// always pass. Otherwise Origin (or Referer) must match the request host or
// PublicURL. With strict set, a request with neither header is refused;
// login and register pass it, since with no cookie there is nothing to forge.
func (h *Handler) originAllowed(r *http.Request, strict bool) bool {
	if isSafeMethod(r.Method) {
		return true
	}
	origin := r.Header.Get("Origin")
	if origin == "" || origin == "null" {
		if ref := r.Header.Get("Referer"); ref != "" {
			if u, err := url.Parse(ref); err == nil {
				origin = u.Scheme + "://" + u.Host
			}
		}
	}
	if origin == "" || origin == "null" {
		return !strict
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	origin = strings.TrimRight(origin, "/")
	if h.opts.PublicURLs != nil {
		for _, u := range h.opts.PublicURLs() {
			if strings.EqualFold(origin, u) {
				return true
			}
		}
		return false
	}
	return h.opts.PublicURL != "" && strings.EqualFold(origin, h.opts.PublicURL)
}

func (h *Handler) secure(r *http.Request) bool {
	if h.opts.SecureCookie != nil {
		return *h.opts.SecureCookie
	}
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func (h *Handler) setCookie(w http.ResponseWriter, r *http.Request, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   int(h.opts.SessionTTL / time.Second),
		HttpOnly: true,
		Secure:   h.secure(r),
		SameSite: http.SameSiteLaxMode,
	})
}

func (h *Handler) clearCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name: CookieName, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: h.secure(r), SameSite: http.SameSiteLaxMode,
	})
}

func (h *Handler) meta(r *http.Request) ClientMeta {
	return ClientMeta{IP: ClientIP(r, h.opts.TrustProxy), UserAgent: r.UserAgent()}
}

// ClientIP returns the caller's IP. With trustProxy it uses the last
// X-Forwarded-For hop, which the proxy appended and the client can't forge.
func ClientIP(r *http.Request, trustProxy bool) string {
	if trustProxy {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			if ip := strings.TrimSpace(parts[len(parts)-1]); net.ParseIP(ip) != nil {
				return ip
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (h *Handler) serverError(w http.ResponseWriter, err error) {
	h.log.Error("auth request failed", "err", err)
	httpx.Error(w, http.StatusInternalServerError, "Something went wrong")
}
