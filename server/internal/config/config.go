// Package config reads server settings from the environment. Names match v1
// where v1 had them (DATABASE_URL, ENCRYPTION_KEY, DEPLOYMENT_MODE).
package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type CookieSecure int

const (
	CookieSecureAuto CookieSecure = iota // Secure when the request came over HTTPS
	CookieSecureAlways
	CookieSecureNever
)

type Config struct {
	ListenAddr     string
	DatabaseURL    string
	EncryptionKey  string
	DeploymentMode string // "local" or "server"
	// PublicURL is the external origin, e.g. https://files.example.com. When
	// set, it is also accepted as a request Origin for CSRF checks.
	PublicURL string
	// TrustProxy makes the server read the client IP from X-Forwarded-For.
	// Only turn on behind a reverse proxy that sets it (Traefik in server mode).
	TrustProxy   bool
	CookieSecure CookieSecure
	SessionTTL   time.Duration
	// MaxBucketsPerUser caps how many buckets one user can connect (v1: 20).
	MaxBucketsPerUser int
	// TrashRetention is how long deleted items stay in the trash before
	// their objects are deleted. 0 turns the trash off: deletes are final.
	TrashRetention time.Duration
	// WebhookAllowPrivate lets webhooks reach loopback and private network
	// addresses (a LAN n8n or Home Assistant). Off by default, so a user
	// can't use webhooks to probe the server's network. Link-local and
	// cloud metadata addresses stay blocked either way.
	WebhookAllowPrivate bool
	// TraefikDynamicDir is the bundled Traefik's file-provider folder (v1's
	// TRAEFIK_DYNAMIC_DIR). When set in server mode, setting a domain in the
	// app writes the route there; Traefik picks it up and gets a
	// certificate. Leave it empty behind Coolify, Dokploy or your own proxy.
	TraefikDynamicDir string
	// TraefikServiceURL is where Traefik reaches this server.
	TraefikServiceURL string
	// ServerIP is the public address DNS should point at (v1's SERVER_IP);
	// the domain check compares against it when set.
	ServerIP string
	// UpdateCheck lets admins check GitHub for a newer release.
	UpdateCheck bool
	// UpdaterDir is the folder shared with the updater container (the only
	// one with the Docker socket). When set, admins can upgrade from the app
	// and turn on automatic upgrades. Empty behind Coolify, Dokploy or a
	// setup without the updater.
	UpdaterDir string
}

func Load() (Config, error) {
	c := Config{
		ListenAddr:     env("LISTEN_ADDR", ":"+env("PORT", "3000")),
		DatabaseURL:    os.Getenv("DATABASE_URL"),
		EncryptionKey:  os.Getenv("ENCRYPTION_KEY"),
		DeploymentMode: env("DEPLOYMENT_MODE", "server"),
		PublicURL:      strings.TrimRight(os.Getenv("PUBLIC_URL"), "/"),
		SessionTTL:     30 * 24 * time.Hour,
	}
	var errs []error
	if c.DatabaseURL == "" {
		errs = append(errs, errors.New("DATABASE_URL is required"))
	}
	if c.EncryptionKey == "" {
		errs = append(errs, errors.New("ENCRYPTION_KEY is required (the same value v1 used, or existing S3 keys cannot be decrypted)"))
	}
	switch c.DeploymentMode {
	case "local", "server":
	default:
		errs = append(errs, fmt.Errorf("DEPLOYMENT_MODE must be local or server, got %q", c.DeploymentMode))
	}
	c.TrustProxy = parseBool(env("TRUST_PROXY", boolDefault(c.DeploymentMode == "server")))
	switch strings.ToLower(env("COOKIE_SECURE", "auto")) {
	case "auto":
		c.CookieSecure = CookieSecureAuto
	case "true", "1", "yes":
		c.CookieSecure = CookieSecureAlways
	case "false", "0", "no":
		c.CookieSecure = CookieSecureNever
	default:
		errs = append(errs, errors.New("COOKIE_SECURE must be auto, true or false"))
	}
	if v := os.Getenv("SESSION_TTL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < time.Minute {
			errs = append(errs, fmt.Errorf("SESSION_TTL must be a Go duration of at least 1m, got %q", v))
		} else {
			c.SessionTTL = d
		}
	}
	c.MaxBucketsPerUser = 20
	if v := os.Getenv("MAX_BUCKETS_PER_USER"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			errs = append(errs, fmt.Errorf("MAX_BUCKETS_PER_USER must be a positive number, got %q", v))
		} else {
			c.MaxBucketsPerUser = n
		}
	}
	c.TrashRetention = 30 * 24 * time.Hour
	if v := os.Getenv("TRASH_RETENTION"); v != "" {
		d, err := parseDays(v)
		if err != nil || (d != 0 && d < time.Hour) {
			errs = append(errs, fmt.Errorf("TRASH_RETENTION must be a number of days (30d), a Go duration of at least 1h, or 0 to turn the trash off, got %q", v))
		} else {
			c.TrashRetention = d
		}
	}
	c.WebhookAllowPrivate = parseBool(env("WEBHOOK_ALLOW_PRIVATE", "false"))
	c.TraefikDynamicDir = os.Getenv("TRAEFIK_DYNAMIC_DIR")
	port := "3000"
	if i := strings.LastIndex(c.ListenAddr, ":"); i >= 0 && i < len(c.ListenAddr)-1 {
		port = c.ListenAddr[i+1:]
	}
	c.TraefikServiceURL = env("TRAEFIK_SERVICE_URL", "http://app:"+port)
	c.ServerIP = os.Getenv("SERVER_IP")
	c.UpdateCheck = parseBool(env("UPDATE_CHECK", "true"))
	c.UpdaterDir = os.Getenv("UPDATER_DIR")
	return c, errors.Join(errs...)
}

// parseDays reads "30d", "0" or a Go duration such as "36h".
func parseDays(v string) (time.Duration, error) {
	if v == "0" || strings.EqualFold(v, "off") {
		return 0, nil
	}
	if n, ok := strings.CutSuffix(v, "d"); ok {
		d, err := strconv.Atoi(n)
		if err != nil || d < 0 {
			return 0, fmt.Errorf("bad days %q", v)
		}
		return time.Duration(d) * 24 * time.Hour, nil
	}
	return time.ParseDuration(v)
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func parseBool(s string) bool {
	switch strings.ToLower(s) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func boolDefault(b bool) string {
	if b {
		return "true"
	}
	return "false"
}
