// Package system serves health checks and the update check.
//
// v1's /api/health was public and listed memory, disk and Docker container
// stats; v2's public health says only whether the server and database are
// up, and the details are for admins. v1's in-app "update now" mounted the
// Docker socket into the app, which is root on the host for anyone who finds
// a hole in the app. v2 keeps the socket in a separate updater container and
// asks it to upgrade through a shared folder (updater.go). Without the
// updater, admins see whether a release is out and how to update.
package system

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/flexibuckets/flexibuckets/server/internal/audit"
	"github.com/flexibuckets/flexibuckets/server/internal/httpx"
)

const releasesURL = "https://api.github.com/repos/flexibuckets/flexibuckets/releases/latest"

type Options struct {
	Version        string
	DeploymentMode string
	// UpdateCheck allows asking GitHub for the latest release.
	UpdateCheck bool
	// UpdaterDir is the folder shared with the updater container; empty
	// when there is none.
	UpdaterDir  string
	Audit       audit.Logger
	TrustProxy  bool
	ReleasesURL string // tests
	Client      *http.Client
	Logger      *slog.Logger
	Now         func() time.Time
}

type Handler struct {
	pool    *pgxpool.Pool
	o       Options
	started time.Time

	mu      sync.Mutex
	cached  *Release
	checked time.Time
}

func NewHandler(pool *pgxpool.Pool, o Options) *Handler {
	if o.ReleasesURL == "" {
		o.ReleasesURL = releasesURL
	}
	if o.Client == nil {
		o.Client = &http.Client{Timeout: 10 * time.Second}
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Audit == nil {
		o.Audit = audit.Nop{}
	}
	return &Handler{pool: pool, o: o, started: o.Now()}
}

func (h *Handler) Routes(mux *http.ServeMux, requireAdmin func(http.Handler) http.Handler) {
	mux.HandleFunc("GET /api/v2/health", h.health)
	mux.HandleFunc("GET /api/health", h.health) // v1 path, for existing monitors
	mux.Handle("GET /api/v2/admin/health", requireAdmin(http.HandlerFunc(h.details)))
	mux.Handle("GET /api/v2/admin/updates", requireAdmin(http.HandlerFunc(h.updates)))
	h.updaterRoutes(mux, requireAdmin)
}

func (h *Handler) ping(ctx context.Context) (time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	start := time.Now()
	err := h.pool.Ping(ctx)
	return time.Since(start), err
}

func (h *Handler) health(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if _, err := h.ping(r.Context()); err != nil {
		h.o.Logger.Warn("health: database unreachable", "err", err)
		httpx.JSON(w, http.StatusServiceUnavailable, map[string]string{"status": "error", "database": "unreachable", "version": h.o.Version})
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]string{"status": "ok", "database": "ok", "version": h.o.Version})
}

func (h *Handler) details(w http.ResponseWriter, r *http.Request) {
	latency, err := h.ping(r.Context())
	db := map[string]any{"status": "ok", "latencyMs": float64(latency.Microseconds()) / 1000}
	if err != nil {
		db = map[string]any{"status": "unreachable", "error": err.Error()}
	} else {
		var version, migration int
		var size int64
		_ = h.pool.QueryRow(r.Context(), `SELECT current_setting('server_version_num')::int, pg_database_size(current_database()),
			COALESCE((SELECT max(version) FROM fb_schema_migrations), 0)`).Scan(&version, &size, &migration)
		db["postgresVersion"] = fmt.Sprintf("%d.%d", version/10000, version%10000)
		db["sizeBytes"] = size
		db["schemaVersion"] = migration
		st := h.pool.Stat()
		db["connections"] = map[string]int32{"total": st.TotalConns(), "idle": st.IdleConns(), "max": st.MaxConns()}
	}
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	httpx.JSON(w, http.StatusOK, map[string]any{"health": map[string]any{
		"status":         map[bool]string{true: "ok", false: "degraded"}[err == nil],
		"version":        h.o.Version,
		"deploymentMode": h.o.DeploymentMode,
		"uptimeSeconds":  int64(h.o.Now().Sub(h.started).Seconds()),
		"database":       db,
		"server": map[string]any{
			"goVersion":  runtime.Version(),
			"os":         runtime.GOOS + "/" + runtime.GOARCH,
			"goroutines": runtime.NumGoroutine(),
			"memory":     map[string]uint64{"heapBytes": m.HeapAlloc, "systemBytes": m.Sys},
		},
	}})
}

// ---- updates ----

type Release struct {
	CurrentVersion  string `json:"currentVersion"`
	LatestVersion   string `json:"latestVersion"`
	UpdateAvailable bool   `json:"updateAvailable"`
	ReleaseNotes    string `json:"releaseNotes"`
	PublishedAt     string `json:"publishedAt"`
	URL             string `json:"htmlUrl"`
	CheckedAt       string `json:"checkedAt"`
	HowToUpdate     string `json:"howToUpdate"`
	// Updater says whether this server can upgrade itself.
	Updater UpdaterStatus `json:"updater"`
}

func (h *Handler) howTo() string {
	return "Back up the database and encryption key. Set APP_VERSION to the new version without the leading v in .env or your deployment settings. " +
		"Run docker compose pull app && docker compose up -d app in the install folder, or redeploy on Coolify or Dokploy. Migrations run at startup."
}

func (h *Handler) updates(w http.ResponseWriter, r *http.Request) {
	if !h.o.UpdateCheck {
		httpx.ErrorCode(w, http.StatusConflict, "update_check_off", "Update checks are turned off (UPDATE_CHECK=false)")
		return
	}
	rel, err := h.latest(r.Context(), r.URL.Query().Get("force") == "1" || r.URL.Query().Get("force") == "true")
	if err != nil {
		h.o.Logger.Warn("update check failed", "err", err)
		httpx.ErrorCode(w, http.StatusBadGateway, "update_check_failed", "Could not reach GitHub to check for updates")
		return
	}
	rel.Updater = h.Status()
	httpx.JSON(w, http.StatusOK, map[string]any{"release": rel})
}

// latest asks GitHub at most once an hour, unless forced (and then at most
// once a minute, so a button can't burn GitHub's rate limit).
func (h *Handler) latest(ctx context.Context, force bool) (Release, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	age := h.o.Now().Sub(h.checked)
	if h.cached != nil && (age < time.Hour && !force || age < time.Minute) {
		return *h.cached, nil
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, h.o.ReleasesURL, nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "flexibuckets/"+h.o.Version)
	rel := Release{CurrentVersion: h.o.Version, LatestVersion: h.o.Version, HowToUpdate: h.howTo()}
	resp, err := h.o.Client.Do(req)
	if err != nil {
		return Release{}, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		var gh struct {
			Tag         string `json:"tag_name"`
			Body        string `json:"body"`
			PublishedAt string `json:"published_at"`
			URL         string `json:"html_url"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 1<<20)).Decode(&gh); err != nil {
			return Release{}, err
		}
		rel.LatestVersion = strings.TrimPrefix(gh.Tag, "v")
		rel.ReleaseNotes, rel.PublishedAt, rel.URL = gh.Body, gh.PublishedAt, gh.URL
		rel.UpdateAvailable = Newer(rel.LatestVersion, h.o.Version)
	case http.StatusNotFound: // no releases yet
	default:
		return Release{}, errors.New("GitHub answered " + resp.Status)
	}
	h.checked = h.o.Now()
	rel.CheckedAt = h.checked.UTC().Format(time.RFC3339)
	h.cached = &rel
	return rel, nil
}

// Newer reports whether version a is newer than b (semver: 1.2.10 > 1.2.9,
// and 2.0.0 > 2.0.0-rc.1). Anything that isn't a version is never newer.
func Newer(a, b string) bool {
	pa, oka := parse(a)
	pb, okb := parse(b)
	if !oka || !okb {
		return false
	}
	for i := 0; i < 3; i++ {
		if pa.n[i] != pb.n[i] {
			return pa.n[i] > pb.n[i]
		}
	}
	switch {
	case pa.pre == pb.pre:
		return false
	case pa.pre == "":
		return true // a release beats its pre-releases
	case pb.pre == "":
		return false
	}
	return comparePre(pa.pre, pb.pre) > 0
}

type ver struct {
	n   [3]int
	pre string
}

func parse(v string) (ver, bool) {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	v, _, _ = strings.Cut(v, "+")
	core, pre, _ := strings.Cut(v, "-")
	parts := strings.Split(core, ".")
	if len(parts) == 0 || len(parts) > 3 {
		return ver{}, false
	}
	var out ver
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return ver{}, false
		}
		out.n[i] = n
	}
	out.pre = pre
	return out, true
}

func comparePre(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(as) && i < len(bs); i++ {
		na, ea := strconv.Atoi(as[i])
		nb, eb := strconv.Atoi(bs[i])
		switch {
		case ea == nil && eb == nil:
			if na != nb {
				return na - nb
			}
		case ea == nil:
			return -1 // numbers sort before words
		case eb == nil:
			return 1
		default:
			if c := strings.Compare(as[i], bs[i]); c != 0 {
				return c
			}
		}
	}
	return len(as) - len(bs)
}
