package settings

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/flexibuckets/flexibuckets/server/internal/audit"
	"github.com/flexibuckets/flexibuckets/server/internal/auth"
	"github.com/flexibuckets/flexibuckets/server/internal/buckets"
	"github.com/flexibuckets/flexibuckets/server/internal/httpx"
	"github.com/flexibuckets/flexibuckets/server/internal/site"
)

// DomainOptions configures the domain setting.
type DomainOptions struct {
	Site *site.Site
	// TraefikDir, when set, is the bundled Traefik's file-provider folder:
	// saving a domain writes its route there. Empty behind Coolify, Dokploy
	// or a proxy you run yourself; the domain then only sets the links.
	TraefikDir     string
	TraefikService string // e.g. http://app:3000
	ServerIP       string // what DNS should point at, if known
	Resolver       *net.Resolver
	Client         *http.Client // for the reachability check
	// SyncCORS adds origins to every bucket's CORS rule, keeping the
	// origins each already allows. Called when the domain changes.
	SyncCORS func(ctx context.Context, origins []string, reason string) ([]buckets.CORSSync, error)
}

// traefikFile is the file v1 wrote too, so an upgrade replaces its route.
const traefikFile = "config.yml"
const traefikHeader = "# Written by FlexiBuckets when the domain is set in Settings. Edits here are overwritten."

var label = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// ParseDomain accepts "files.example.com", "nas.lan:8080", an IPv4
// address, or a pasted URL ("https://files.example.com/"), whose scheme
// then decides https.
func ParseDomain(in string, https bool) (host string, secure bool, err error) {
	in = strings.ToLower(strings.TrimSpace(in))
	secure = https
	if strings.Contains(in, "://") {
		u, perr := url.Parse(in)
		if perr != nil || (u.Scheme != "http" && u.Scheme != "https") || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.User != nil {
			return "", false, errors.New("Enter a domain such as files.example.com")
		}
		secure, in = u.Scheme == "https", u.Host
	}
	h, port := in, ""
	if i := strings.LastIndex(in, ":"); i >= 0 {
		h, port = in[:i], in[i+1:]
		if n, perr := strconv.Atoi(port); perr != nil || n < 1 || n > 65535 {
			return "", false, errors.New("The port must be a number from 1 to 65535")
		}
	}
	h = strings.TrimSuffix(h, ".")
	if ip := net.ParseIP(h); ip != nil {
		if ip.To4() == nil {
			return "", false, errors.New("Use a host name or an IPv4 address")
		}
	} else {
		labels := strings.Split(h, ".")
		if h == "" || len(h) > 253 {
			return "", false, errors.New("Enter a domain such as files.example.com")
		}
		for _, l := range labels {
			if !label.MatchString(l) {
				return "", false, fmt.Errorf("%q is not a valid domain", h)
			}
		}
	}
	if port != "" {
		h += ":" + port
	}
	return h, secure, nil
}

func domainURL(host string, https bool) string {
	if host == "" {
		return ""
	}
	if https {
		return "https://" + host
	}
	return "http://" + host
}

// LoadDomain reads the saved domain. v1 wrote it to the row 'current';
// v2 writes 'default' and prefers it.
func (h *Handler) LoadDomain(ctx context.Context) (string, bool, error) {
	var d string
	var https bool
	err := h.pool.QueryRow(ctx, `SELECT "domain", "domainHttps" FROM "settings"
		WHERE "domain" IS NOT NULL AND "domain" <> '' ORDER BY ("id" = 'default') DESC, "updatedAt" DESC LIMIT 1`).Scan(&d, &https)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", true, nil
		}
		return "", true, err
	}
	// A v1 value that no longer parses is ignored rather than served.
	host, secure, perr := ParseDomain(d, https)
	if perr != nil {
		h.o.Logger.Warn("ignoring the saved domain", "domain", d, "err", perr)
		return "", true, nil
	}
	return host, secure, nil
}

// InitDomain applies the saved domain at startup and, with the bundled
// Traefik, rewrites its route (an upgrade from v1 points it at v2).
func (h *Handler) InitDomain(ctx context.Context) error {
	host, https, err := h.LoadDomain(ctx)
	if err != nil {
		return err
	}
	h.o.Domain.Site.Set(domainURL(host, https))
	if host != "" && h.o.Domain.TraefikDir != "" {
		if err := h.writeTraefik(host, https); err != nil {
			h.o.Logger.Warn("could not write the Traefik route", "err", err)
		}
	}
	// Buckets that missed the last domain change (offline, or the server
	// stopped mid-way, or an upgrade) catch up in the background.
	if h.o.Domain.SyncCORS != nil && h.o.Domain.Site.URL() != "" {
		var synced string
		_ = h.pool.QueryRow(ctx, `SELECT COALESCE((SELECT "corsSyncedUrl" FROM "settings" WHERE "id" = 'default'), '')`).Scan(&synced)
		if synced != h.o.Domain.Site.URL() {
			go h.syncCORS(context.WithoutCancel(ctx), "server started")
		}
	}
	return nil
}

// CORSSyncState is the last automatic CORS update.
type CORSSyncState struct {
	URL     string             `json:"url"`
	Origins []string           `json:"origins"`
	At      time.Time          `json:"at"`
	Reason  string             `json:"reason"`
	Applied int                `json:"applied"`
	Failed  int                `json:"failed"`
	Skipped int                `json:"skipped"` // providers without a CORS API
	Buckets []buckets.CORSSync `json:"buckets"`
	Error   string             `json:"error,omitempty"`
}

// syncCORS lets every bucket accept uploads from the current URL (and
// PUBLIC_URL), keeping the origins it already allows so pages on the old
// domain keep working. One run at a time.
func (h *Handler) syncCORS(ctx context.Context, reason string) *CORSSyncState {
	if h.o.Domain.SyncCORS == nil {
		return nil
	}
	h.corsMu.Lock()
	defer h.corsMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	st := &CORSSyncState{URL: h.o.Domain.Site.URL(), Origins: h.o.Domain.Site.Origins(), At: time.Now().UTC(), Reason: reason, Buckets: []buckets.CORSSync{}}
	if len(st.Origins) == 0 {
		return nil
	}
	res, err := h.o.Domain.SyncCORS(ctx, st.Origins, reason)
	if err != nil {
		st.Error = err.Error()
	}
	if res != nil {
		st.Buckets = res
	}
	for _, b := range st.Buckets {
		switch {
		case b.Applied:
			st.Applied++
		case b.Skipped:
			st.Skipped++
		default:
			st.Failed++
		}
	}
	if st.Failed > 0 || st.Error != "" {
		h.o.Logger.Warn("some buckets did not get the new CORS origin; they are retried at the next start", "failed", st.Failed, "err", st.Error)
	}
	synced := ""
	if st.Failed == 0 && st.Error == "" {
		synced = st.URL
	}
	b, _ := json.Marshal(st)
	if _, err := h.pool.Exec(context.WithoutCancel(ctx), `INSERT INTO "settings" ("id", "corsSync", "corsSyncedUrl", "updatedAt")
		VALUES ('default', $1::jsonb, NULLIF($2, ''), (now() AT TIME ZONE 'UTC'))
		ON CONFLICT ("id") DO UPDATE SET "corsSync" = EXCLUDED."corsSync",
			"corsSyncedUrl" = COALESCE(EXCLUDED."corsSyncedUrl", "settings"."corsSyncedUrl")`, string(b), synced); err != nil {
		h.o.Logger.Error("saving the CORS sync result", "err", err)
	}
	return st
}

func (h *Handler) lastCORSSync(ctx context.Context) *CORSSyncState {
	var raw []byte
	if err := h.pool.QueryRow(ctx, `SELECT "corsSync" FROM "settings" WHERE "id" = 'default'`).Scan(&raw); err != nil || len(raw) == 0 {
		return nil
	}
	var st CORSSyncState
	if json.Unmarshal(raw, &st) != nil {
		return nil
	}
	return &st
}

func (h *Handler) writeTraefik(host string, https bool) error {
	name := host
	if i := strings.LastIndex(name, ":"); i >= 0 {
		name = name[:i] // Traefik matches the host without the port
	}
	q := func(s string) string { b, _ := json.Marshal(s); return string(b) } // JSON strings are valid YAML
	var b strings.Builder
	b.WriteString(traefikHeader + "\nhttp:\n  middlewares:\n    flexibuckets-headers:\n      headers:\n        frameDeny: true\n        contentTypeNosniff: true\n")
	if https {
		b.WriteString("        stsSeconds: 31536000\n        stsIncludeSubdomains: true\n")
	}
	b.WriteString("  routers:\n    app:\n      rule: " + q("Host(`"+name+"`)") + "\n      service: app\n      middlewares: [flexibuckets-headers]\n")
	if https {
		b.WriteString("      entryPoints: [websecure]\n      tls:\n        certResolver: letsencrypt\n")
	} else {
		b.WriteString("      entryPoints: [web]\n")
	}
	b.WriteString("  services:\n    app:\n      loadBalancer:\n        passHostHeader: true\n        servers:\n          - url: " + q(h.o.Domain.TraefikService) + "\n")
	dir := h.o.Domain.TraefikDir
	tmp, err := os.CreateTemp(dir, ".flexibuckets-*.yml.tmp")
	if err != nil {
		return err
	}
	if _, err := tmp.WriteString(b.String()); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	// Traefik watches the folder, so the new route applies without a restart.
	if err := os.Rename(tmp.Name(), filepath.Join(dir, traefikFile)); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

// removeTraefik deletes the route if this server wrote it.
func (h *Handler) removeTraefik() error {
	p := filepath.Join(h.o.Domain.TraefikDir, traefikFile)
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !strings.HasPrefix(string(b), traefikHeader) {
		return nil // someone else's file
	}
	return os.Remove(p)
}

type domainView struct {
	Domain       string `json:"domain"`
	HTTPS        bool   `json:"https"`
	URL          string `json:"url"`          // from the domain; "" when none is set
	EffectiveURL string `json:"effectiveUrl"` // what links use now
	EnvURL       string `json:"envUrl"`       // PUBLIC_URL
	// ManagedProxy is true when this server writes the bundled Traefik's
	// route; otherwise your proxy (Coolify, Dokploy, Caddy...) routes it.
	ManagedProxy bool `json:"managedProxy"`
	// ServerIP is SERVER_IP, the server's public IPv4 address when known.
	// The app offers free domains built from it (3-81-68-127.sslip.io).
	ServerIP string       `json:"serverIp,omitempty"`
	Proxy    *proxyResult `json:"proxy,omitempty"`
	// CORS is the last update of the buckets' CORS rules.
	CORS *CORSSyncState `json:"cors,omitempty"`
}

type proxyResult struct {
	Written bool   `json:"written"`
	Error   string `json:"error,omitempty"`
}

func (h *Handler) domainView(host string, https bool) domainView {
	return domainView{Domain: host, HTTPS: https, URL: domainURL(host, https), EffectiveURL: h.o.Domain.Site.URL(),
		EnvURL: h.o.Domain.Site.EnvURL(), ManagedProxy: h.o.Domain.TraefikDir != "", ServerIP: h.o.Domain.ServerIP}
}

func (h *Handler) getDomain(w http.ResponseWriter, r *http.Request) {
	host, https, err := h.LoadDomain(r.Context())
	if err != nil {
		h.fail(w, err)
		return
	}
	v := h.domainView(host, https)
	v.CORS = h.lastCORSSync(r.Context())
	httpx.JSON(w, http.StatusOK, map[string]any{"domain": v})
}

// resyncCORS runs the bucket CORS update again (after fixing a bucket
// that failed).
func (h *Handler) resyncCORS(w http.ResponseWriter, r *http.Request) {
	st := h.syncCORS(r.Context(), "run by an admin")
	if st == nil {
		httpx.Error(w, http.StatusConflict, "There is no public URL to allow yet: set a domain or PUBLIC_URL")
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"cors": st})
}

func (h *Handler) putDomain(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Domain string `json:"domain"`
		HTTPS  *bool  `json:"https"`
	}
	if !httpx.Decode(w, r, &in, 4<<10) {
		return
	}
	https := in.HTTPS == nil || *in.HTTPS
	host, https, err := ParseDomain(in.Domain, https)
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := h.saveDomain(r.Context(), host, https); err != nil {
		h.fail(w, err)
		return
	}
	v := h.domainView(host, https)
	if h.o.Domain.TraefikDir != "" {
		v.Proxy = &proxyResult{Written: true}
		if err := h.writeTraefik(host, https); err != nil {
			h.o.Logger.Warn("could not write the Traefik route", "err", err)
			v.Proxy = &proxyResult{Error: err.Error()}
		}
	}
	h.auditDomain(r, host)
	v.CORS = h.syncCORS(r.Context(), "domain changed")
	httpx.JSON(w, http.StatusOK, map[string]any{"domain": v})
}

func (h *Handler) deleteDomain(w http.ResponseWriter, r *http.Request) {
	if err := h.saveDomain(r.Context(), "", true); err != nil {
		h.fail(w, err)
		return
	}
	v := h.domainView("", true)
	if h.o.Domain.TraefikDir != "" {
		v.Proxy = &proxyResult{Written: true}
		if err := h.removeTraefik(); err != nil {
			v.Proxy = &proxyResult{Error: err.Error()}
		}
	}
	h.auditDomain(r, "")
	v.CORS = h.syncCORS(r.Context(), "domain removed")
	httpx.JSON(w, http.StatusOK, map[string]any{"domain": v})
}

func (h *Handler) saveDomain(ctx context.Context, host string, https bool) error {
	tx, err := h.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `INSERT INTO "settings" ("id", "domain", "domainHttps", "updatedAt")
		VALUES ('default', NULLIF($1, ''), $2, (now() AT TIME ZONE 'UTC'))
		ON CONFLICT ("id") DO UPDATE SET "domain" = EXCLUDED."domain", "domainHttps" = EXCLUDED."domainHttps", "updatedAt" = EXCLUDED."updatedAt"`,
		host, https); err != nil {
		return err
	}
	// v1's row 'current' must not bring an old domain back.
	if _, err := tx.Exec(ctx, `UPDATE "settings" SET "domain" = NULL WHERE "id" <> 'default' AND "domain" IS NOT NULL`); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	h.o.Domain.Site.Set(domainURL(host, https))
	return nil
}

func (h *Handler) auditDomain(r *http.Request, host string) {
	p, _ := auth.FromContext(r.Context())
	h.o.Audit.Log(r.Context(), audit.Entry{UserID: p.User.ID, Action: "SETTINGS_UPDATE", ResourceType: "settings",
		ResourceID: "default", ResourceName: "domain", Details: map[string]any{"domain": host},
		IP: auth.ClientIP(r, h.o.TrustProxy), UserAgent: r.UserAgent()})
}

// ---- checking a domain ----

// probes are one-time tokens: the check asks the domain for
// /api/v2/health/probe/{token}, and only this server knows the token, so a
// 204 proves the domain reaches this server and not some other one.
type probes struct {
	mu sync.Mutex
	m  map[string]time.Time
}

func (p *probes) add() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	t := hex.EncodeToString(b)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.m == nil {
		p.m = map[string]time.Time{}
	}
	now := time.Now()
	for k, exp := range p.m {
		if now.After(exp) {
			delete(p.m, k)
		}
	}
	p.m[t] = now.Add(time.Minute)
	return t
}

func (p *probes) has(t string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	exp, ok := p.m[t]
	return ok && time.Now().Before(exp)
}

func (p *probes) drop(t string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.m, t)
}

func (h *Handler) probe(w http.ResponseWriter, r *http.Request) {
	if !h.probes.has(r.PathValue("token")) {
		http.NotFound(w, r)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type CheckResult struct {
	Domain     string   `json:"domain"`
	URL        string   `json:"url"`
	Addresses  []string `json:"addresses"`
	CNAME      string   `json:"cname,omitempty"`
	DNSError   string   `json:"dnsError,omitempty"`
	ServerIP   string   `json:"serverIp,omitempty"`
	PointsHere *bool    `json:"pointsHere,omitempty"` // only when SERVER_IP is set
	Reachable  bool     `json:"reachable"`            // the domain answered as this server
	ReachError string   `json:"reachError,omitempty"`
	OK         bool     `json:"ok"`
	Message    string   `json:"message"`
}

func (h *Handler) checkDomain(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Domain string `json:"domain"`
		HTTPS  *bool  `json:"https"`
	}
	if !httpx.Decode(w, r, &in, 4<<10) {
		return
	}
	https := in.HTTPS == nil || *in.HTTPS
	if strings.TrimSpace(in.Domain) == "" {
		var err error
		if in.Domain, https, err = h.LoadDomain(r.Context()); err != nil {
			h.fail(w, err)
			return
		}
		if in.Domain == "" {
			httpx.Error(w, http.StatusBadRequest, "Enter a domain to check")
			return
		}
	}
	host, https, err := ParseDomain(in.Domain, https)
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"check": h.check(r.Context(), host, https)})
}

func (h *Handler) check(ctx context.Context, host string, https bool) CheckResult {
	res := CheckResult{Domain: host, URL: domainURL(host, https), Addresses: []string{}, ServerIP: h.o.Domain.ServerIP}
	name := host
	if i := strings.LastIndex(name, ":"); i >= 0 {
		name = name[:i]
	}
	resolver := h.o.Domain.Resolver
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	dctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if ip := net.ParseIP(name); ip != nil {
		res.Addresses = []string{ip.String()}
	} else {
		if cname, err := resolver.LookupCNAME(dctx, name); err == nil && strings.TrimSuffix(cname, ".") != name {
			res.CNAME = strings.TrimSuffix(cname, ".")
		}
		addrs, err := resolver.LookupIPAddr(dctx, name)
		if err != nil {
			res.DNSError = err.Error()
		}
		for _, a := range addrs {
			res.Addresses = append(res.Addresses, a.IP.String())
		}
	}
	if res.ServerIP != "" {
		here := false
		for _, a := range res.Addresses {
			here = here || a == res.ServerIP
		}
		res.PointsHere = &here
	}
	if len(res.Addresses) > 0 {
		token := h.probes.add()
		defer h.probes.drop(token)
		client := h.o.Domain.Client
		if client == nil {
			client = &http.Client{Timeout: 8 * time.Second}
		}
		pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(pctx, http.MethodGet, res.URL+"/api/v2/health/probe/"+token, nil)
		resp, err := client.Do(req)
		switch {
		case err != nil:
			res.ReachError = err.Error()
		case resp.StatusCode == http.StatusNoContent:
			res.Reachable = true
		default:
			res.ReachError = fmt.Sprintf("the domain answered %d: something other than this server is behind it", resp.StatusCode)
		}
		if resp != nil {
			resp.Body.Close()
		}
	}
	res.OK = res.Reachable
	switch {
	case res.Reachable:
		res.Message = "The domain reaches this server."
	case len(res.Addresses) == 0:
		target := "this server's public IP address"
		if res.ServerIP != "" {
			target = res.ServerIP
		}
		res.Message = "No DNS records found. Add an A record for " + name + " pointing to " + target + "."
	case res.PointsHere != nil && !*res.PointsHere:
		res.Message = fmt.Sprintf("DNS points to %s, not to this server (%s). Update the A record.", strings.Join(res.Addresses, ", "), res.ServerIP)
	default:
		res.Message = "DNS resolves, but " + res.URL + " did not reach this server (" + res.ReachError + "). Check the proxy, port forwarding and firewall. " +
			"Some home routers can't reach their own public address from inside; if so, try the address from outside your network."
	}
	return res
}
