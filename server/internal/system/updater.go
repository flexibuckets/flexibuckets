package system

// One-click and automatic upgrades through the updater container.
//
// The app never gets the Docker socket. It talks to the updater (see
// scripts/updater/updater.sh) through a folder they share: the app writes a
// version number to "request", the updater writes its progress to
// "status.json". The updater checks the version itself and only moves to a
// newer published image, so a hole in the app can at worst start an upgrade.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/flexibuckets/flexibuckets/server/internal/audit"
	"github.com/flexibuckets/flexibuckets/server/internal/auth"
	"github.com/flexibuckets/flexibuckets/server/internal/httpx"
)

// heartbeatMax is how old the updater's heartbeat may be before the app says
// the updater isn't running. It writes one every few seconds.
const heartbeatMax = 45 * time.Second

// UpdaterStatus is what the updater last wrote, plus whether it is running.
type UpdaterStatus struct {
	// Installed: the app was started with UPDATER_DIR.
	Installed bool `json:"installed"`
	// Running: the updater's heartbeat is recent, so a request will be seen.
	Running bool `json:"running"`
	// State is idle, pulling, backing-up, restarting, done or failed.
	State       string `json:"state"`
	Version     string `json:"version,omitempty"`
	FromVersion string `json:"fromVersion,omitempty"`
	Message     string `json:"message,omitempty"`
	Backup      string `json:"backup,omitempty"`
	ChangedAt   string `json:"changedAt,omitempty"`
	// Requested: a request is waiting for the updater to pick it up.
	Requested string `json:"requested,omitempty"`
}

// Busy reports whether an upgrade is under way.
func (s UpdaterStatus) Busy() bool {
	switch s.State {
	case "pulling", "backing-up", "restarting":
		return true
	}
	return s.Requested != ""
}

// AutoUpgrade is the admin's choice to install new stable releases unattended.
type AutoUpgrade struct {
	Enabled bool `json:"enabled"`
	Hour    int  `json:"hour"` // UTC, 0-23
}

func (h *Handler) updaterRoutes(mux *http.ServeMux, requireAdmin func(http.Handler) http.Handler) {
	mux.Handle("GET /api/v2/admin/updates/status", requireAdmin(http.HandlerFunc(h.updaterStatusHTTP)))
	mux.Handle("POST /api/v2/admin/updates/apply", requireAdmin(http.HandlerFunc(h.apply)))
	mux.Handle("GET /api/v2/admin/updates/auto", requireAdmin(http.HandlerFunc(h.getAuto)))
	mux.Handle("PUT /api/v2/admin/updates/auto", requireAdmin(http.HandlerFunc(h.putAuto)))
}

// Status reads the updater's status file.
func (h *Handler) Status() UpdaterStatus {
	s := UpdaterStatus{Installed: h.o.UpdaterDir != "", State: "idle"}
	if !s.Installed {
		return s
	}
	if b, err := os.ReadFile(filepath.Join(h.o.UpdaterDir, "request")); err == nil {
		s.Requested = string(trimVersion(b))
	}
	b, err := os.ReadFile(filepath.Join(h.o.UpdaterDir, "status.json"))
	if err != nil {
		return s
	}
	var f struct {
		UpdaterStatus
		Heartbeat string `json:"heartbeat"`
	}
	if json.Unmarshal(b, &f) != nil {
		return s
	}
	f.UpdaterStatus.Installed, f.UpdaterStatus.Requested = true, s.Requested
	if f.State == "" {
		f.State = "idle"
	}
	if t, err := time.Parse(time.RFC3339, f.Heartbeat); err == nil && h.o.Now().Sub(t) < heartbeatMax {
		f.Running = true
	}
	return f.UpdaterStatus
}

func trimVersion(b []byte) []byte {
	if len(b) > 64 {
		b = b[:64]
	}
	for len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r' || b[len(b)-1] == ' ') {
		b = b[:len(b)-1]
	}
	return b
}

var (
	errNoUpdater   = errors.New("no updater")
	errUpdaterDown = errors.New("updater not running")
	errBusy        = errors.New("upgrade in progress")
	errNotLatest   = errors.New("not the latest release")
)

// request asks the updater to move to version, which must be the latest
// release and newer than this one.
func (h *Handler) request(ctx context.Context, version string) error {
	if h.o.UpdaterDir == "" {
		return errNoUpdater
	}
	st := h.Status()
	if !st.Running {
		return errUpdaterDown
	}
	if st.Busy() {
		return errBusy
	}
	rel, err := h.latest(ctx, false)
	if err != nil {
		return err
	}
	if !rel.UpdateAvailable || rel.LatestVersion != version {
		return errNotLatest
	}
	tmp := filepath.Join(h.o.UpdaterDir, ".request.tmp")
	if err := os.WriteFile(tmp, []byte(version+"\n"), 0o640); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(h.o.UpdaterDir, "request"))
}

func (h *Handler) updaterStatusHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusOK, map[string]any{"updater": h.Status(), "currentVersion": h.o.Version})
}

func (h *Handler) apply(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Version string `json:"version"`
	}
	if !httpx.Decode(w, r, &in, 1<<10) {
		return
	}
	err := h.request(r.Context(), in.Version)
	switch {
	case errors.Is(err, errNoUpdater):
		httpx.ErrorCode(w, http.StatusConflict, "updater_missing", "This server has no updater. "+h.howTo())
	case errors.Is(err, errUpdaterDown):
		httpx.ErrorCode(w, http.StatusServiceUnavailable, "updater_down", "The updater container isn't running. Start it with docker compose up -d updater in the install folder.")
	case errors.Is(err, errBusy):
		httpx.ErrorCode(w, http.StatusConflict, "upgrade_in_progress", "An upgrade is already in progress")
	case errors.Is(err, errNotLatest):
		httpx.ErrorCode(w, http.StatusConflict, "not_latest", "Only the latest release, newer than this one, can be installed. Check for updates again.")
	case err != nil:
		h.o.Logger.Error("upgrade request", "err", err)
		httpx.Error(w, http.StatusInternalServerError, "Could not start the upgrade")
	default:
		p, _ := auth.FromContext(r.Context())
		h.o.Audit.Log(r.Context(), audit.Entry{UserID: p.User.ID, Action: "SYSTEM_UPGRADE", ResourceType: "system",
			ResourceID: "updater", ResourceName: in.Version, Details: map[string]any{"from": h.o.Version, "to": in.Version},
			IP: auth.ClientIP(r, h.o.TrustProxy), UserAgent: r.UserAgent()})
		httpx.JSON(w, http.StatusAccepted, map[string]any{"updater": h.Status()})
	}
}

func (h *Handler) loadAuto(ctx context.Context) (AutoUpgrade, error) {
	var a AutoUpgrade
	err := h.pool.QueryRow(ctx, `SELECT COALESCE((SELECT "autoUpgrade" FROM "settings" WHERE "id" = 'default'), false),
		COALESCE((SELECT "autoUpgradeHour" FROM "settings" WHERE "id" = 'default'), 3)`).Scan(&a.Enabled, &a.Hour)
	return a, err
}

func (h *Handler) getAuto(w http.ResponseWriter, r *http.Request) {
	a, err := h.loadAuto(r.Context())
	if err != nil {
		h.o.Logger.Error("auto upgrade", "err", err)
		httpx.Error(w, http.StatusInternalServerError, "Something went wrong")
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"autoUpgrade": a})
}

func (h *Handler) putAuto(w http.ResponseWriter, r *http.Request) {
	var in AutoUpgrade
	if !httpx.Decode(w, r, &in, 1<<10) {
		return
	}
	if in.Hour < 0 || in.Hour > 23 {
		httpx.ErrorCode(w, http.StatusBadRequest, "bad_hour", "The hour must be between 0 and 23 (UTC)")
		return
	}
	if in.Enabled && h.o.UpdaterDir == "" {
		httpx.ErrorCode(w, http.StatusConflict, "updater_missing", "Automatic upgrades need the updater container. "+h.howTo())
		return
	}
	if _, err := h.pool.Exec(r.Context(), `INSERT INTO "settings" ("id", "autoUpgrade", "autoUpgradeHour", "updatedAt")
		VALUES ('default', $1, $2, (now() AT TIME ZONE 'UTC'))
		ON CONFLICT ("id") DO UPDATE SET "autoUpgrade" = EXCLUDED."autoUpgrade", "autoUpgradeHour" = EXCLUDED."autoUpgradeHour",
		"updatedAt" = EXCLUDED."updatedAt"`, in.Enabled, in.Hour); err != nil {
		h.o.Logger.Error("auto upgrade", "err", err)
		httpx.Error(w, http.StatusInternalServerError, "Something went wrong")
		return
	}
	p, _ := auth.FromContext(r.Context())
	h.o.Audit.Log(r.Context(), audit.Entry{UserID: p.User.ID, Action: "SETTINGS_UPDATE", ResourceType: "settings",
		ResourceID: "default", ResourceName: "autoUpgrade", Details: map[string]any{"enabled": in.Enabled, "hourUtc": in.Hour},
		IP: auth.ClientIP(r, h.o.TrustProxy), UserAgent: r.UserAgent()})
	httpx.JSON(w, http.StatusOK, map[string]any{"autoUpgrade": in})
}

// AutoUpgradeLoop installs new stable releases during the admin's chosen
// hour, when automatic upgrades are on. It skips a version whose upgrade
// already failed, so a broken release isn't retried every night.
func (h *Handler) AutoUpgradeLoop(ctx context.Context, every time.Duration) {
	if h.o.UpdaterDir == "" || !h.o.UpdateCheck {
		return
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			h.autoUpgradeOnce(ctx)
		}
	}
}

func (h *Handler) autoUpgradeOnce(ctx context.Context) {
	a, err := h.loadAuto(ctx)
	if err != nil || !a.Enabled || h.o.Now().UTC().Hour() != a.Hour {
		return
	}
	rel, err := h.latest(ctx, false)
	if err != nil || !rel.UpdateAvailable {
		return
	}
	if st := h.Status(); st.State == "failed" && st.Version == rel.LatestVersion {
		return
	}
	switch err := h.request(ctx, rel.LatestVersion); {
	case err == nil:
		// No audit entry: the audit log needs a user.
		h.o.Logger.Info("automatic upgrade requested", "from", h.o.Version, "to", rel.LatestVersion)
	case !errors.Is(err, errBusy):
		h.o.Logger.Warn("automatic upgrade", "err", err)
	}
}
