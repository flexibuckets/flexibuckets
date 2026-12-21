// Command flexibuckets is the v2 FlexiBuckets server: API, share pages and the
// embedded web UI in one binary. Work in progress; see docs/v2-plan.md.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/flexibuckets/flexibuckets/server/internal/apikeys"
	"github.com/flexibuckets/flexibuckets/server/internal/audit"
	"github.com/flexibuckets/flexibuckets/server/internal/auth"
	"github.com/flexibuckets/flexibuckets/server/internal/backup"
	"github.com/flexibuckets/flexibuckets/server/internal/buckets"
	"github.com/flexibuckets/flexibuckets/server/internal/config"
	"github.com/flexibuckets/flexibuckets/server/internal/crypto"
	"github.com/flexibuckets/flexibuckets/server/internal/db"
	"github.com/flexibuckets/flexibuckets/server/internal/devices"
	"github.com/flexibuckets/flexibuckets/server/internal/email"
	"github.com/flexibuckets/flexibuckets/server/internal/files"
	"github.com/flexibuckets/flexibuckets/server/internal/server"
	"github.com/flexibuckets/flexibuckets/server/internal/settings"
	"github.com/flexibuckets/flexibuckets/server/internal/site"
	"github.com/flexibuckets/flexibuckets/server/internal/stats"
	"github.com/flexibuckets/flexibuckets/server/internal/system"
	"github.com/flexibuckets/flexibuckets/server/internal/teams"
	"github.com/flexibuckets/flexibuckets/server/internal/webhooks"
	"github.com/flexibuckets/flexibuckets/server/web"
)

var version = "2.0.0-dev"

func main() {
	if len(os.Args) > 1 && os.Args[1] == "version" {
		fmt.Println(version)
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		port := os.Getenv("PORT")
		if port == "" {
			port = "3000"
		}
		client := &http.Client{Timeout: 4 * time.Second}
		res, err := client.Get("http://127.0.0.1:" + port + "/api/v2/health")
		if err != nil {
			os.Exit(1)
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			os.Exit(1)
		}
		return
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if len(os.Args) > 1 && os.Args[1] == "reset-password" {
		if len(os.Args) != 3 {
			fmt.Fprintln(os.Stderr, "usage: flexibuckets reset-password <email>")
			os.Exit(2)
		}
		if err := resetPassword(log, os.Args[2]); err != nil {
			log.Error("reset-password", "err", err)
			os.Exit(1)
		}
		return
	}
	if err := run(log); err != nil {
		log.Error("fatal", "err", err)
		os.Exit(1)
	}
}

// resetPassword gives an account a new random password and prints it: the
// way back in when email isn't set up (docker exec ... flexibuckets
// reset-password you@example.com).
func resetPassword(log *slog.Logger, email string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx := context.Background()
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := db.Migrate(ctx, pool, log); err != nil {
		return err
	}
	pw, err := auth.NewService(auth.NewPGStore(pool), auth.Options{Logger: log}).AdminResetPassword(ctx, email)
	if errors.Is(err, auth.ErrNotFound) {
		return fmt.Errorf("no account with the email %q", email)
	}
	if err != nil {
		return err
	}
	fmt.Printf("New password for %s: %s\nIt is signed out everywhere. Sign in and change the password.\n", email, pw)
	return nil
}

func run(log *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	// Fail fast on a bad key rather than on the first bucket request.
	cipher, err := crypto.NewCipher(cfg.EncryptionKey)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := db.Migrate(ctx, pool, log); err != nil {
		return err
	}

	// The public URL is PUBLIC_URL until an admin sets a domain in the app.
	pub := site.New(cfg.PublicURL)
	mailSvc := email.NewService(pool, email.Options{Cipher: cipher, Logger: log})
	authSvc := auth.NewService(auth.NewPGStore(pool), auth.Options{SessionTTL: cfg.SessionTTL, Logger: log,
		Mailer: mailSvc, PublicURLFn: pub.URL})
	go authSvc.CleanupLoop(ctx, 10*time.Minute)

	var secure *bool
	switch cfg.CookieSecure {
	case config.CookieSecureAlways:
		t := true
		secure = &t
	case config.CookieSecureNever:
		f := false
		secure = &f
	}
	authHTTP := auth.NewHandler(authSvc, auth.HTTPOptions{
		SecureCookie: secure,
		TrustProxy:   cfg.TrustProxy,
		PublicURLs:   pub.Origins,
		SessionTTL:   cfg.SessionTTL,
		Logger:       log,
	})

	baseAudit := audit.NewPG(pool, log)
	hookSvc := webhooks.NewService(pool, webhooks.Options{Cipher: cipher, Audit: baseAudit, Logger: log, AllowPrivate: cfg.WebhookAllowPrivate})
	if err := hookSvc.SealLegacySecrets(ctx); err != nil {
		return fmt.Errorf("encrypting webhook secrets: %w", err)
	}
	// Every audited action can trigger webhooks.
	auditLog := webhooks.Tap(baseAudit, hookSvc)
	go hookSvc.Run(ctx)
	bucketSvc := buckets.NewService(buckets.NewPGStore(pool), cipher, buckets.Options{
		Audit:             auditLog,
		Logger:            log,
		MaxBucketsPerUser: cfg.MaxBucketsPerUser,
		CORSOrigins:       pub.Origins,
	})
	bucketHTTP := buckets.NewHandler(bucketSvc, buckets.HTTPOptions{Logger: log, TrustProxy: cfg.TrustProxy, PublicURLFn: pub.URL})

	fileSvc := files.NewService(files.NewPGStore(pool), bucketSvc, files.Options{Audit: auditLog, Logger: log, PublicURLFn: pub.URL, TrashRetention: trashRetention(cfg.TrashRetention)})
	go fileSvc.SweepLoop(ctx, 15*time.Minute)
	fileHTTP := files.NewHandler(fileSvc, files.HTTPOptions{Logger: log, TrustProxy: cfg.TrustProxy})
	teamHTTP := teams.NewHandler(teams.NewService(pool, teams.Options{Audit: auditLog, Logger: log}),
		teams.HTTPOptions{Logger: log, TrustProxy: cfg.TrustProxy})
	keyHTTP := apikeys.NewHandler(apikeys.NewService(pool, apikeys.Options{Audit: auditLog, Logger: log}),
		apikeys.HTTPOptions{Logger: log, TrustProxy: cfg.TrustProxy})

	settingsHTTP := settings.NewHandler(pool, settings.Options{
		Server: settings.Server{Version: version, PublicURL: cfg.PublicURL, DeploymentMode: cfg.DeploymentMode,
			TrashRetentionHours: int(cfg.TrashRetention / time.Hour), MaxBucketsPerUser: cfg.MaxBucketsPerUser,
			WebhookAllowPrivate: cfg.WebhookAllowPrivate},
		EmailConfigured: mailSvc.Configured, Audit: baseAudit, Logger: log, TrustProxy: cfg.TrustProxy,
		Domain: settings.DomainOptions{Site: pub, TraefikDir: traefikDir(cfg), TraefikService: cfg.TraefikServiceURL, ServerIP: cfg.ServerIP,
			SyncCORS: bucketSvc.SyncCORS},
	})
	if err := settingsHTTP.InitDomain(ctx); err != nil {
		return fmt.Errorf("loading the domain setting: %w", err)
	}
	backupHTTP := backup.NewHandler(backup.NewService(pool, backup.Options{Cipher: cipher, Version: version, Audit: baseAudit,
		Logger: log, TrustProxy: cfg.TrustProxy, OnImport: func(ctx context.Context) {
			if err := settingsHTTP.InitDomain(ctx); err != nil {
				log.Warn("reloading the domain after import", "err", err)
			}
		}}))

	systemHTTP := system.NewHandler(pool, system.Options{Version: version, DeploymentMode: cfg.DeploymentMode,
		UpdateCheck: cfg.UpdateCheck, UpdaterDir: cfg.UpdaterDir, Audit: baseAudit, TrustProxy: cfg.TrustProxy, Logger: log})
	go systemHTTP.AutoUpgradeLoop(ctx, 10*time.Minute)

	srv := &http.Server{
		Addr: cfg.ListenAddr,
		Handler: server.New(server.Deps{Auth: authHTTP, Buckets: bucketHTTP, Files: fileHTTP, Teams: teamHTTP, APIKeys: keyHTTP,
			Webhooks: webhooks.NewHandler(hookSvc, webhooks.HTTPOptions{Logger: log, TrustProxy: cfg.TrustProxy}),
			Email:    email.NewHandler(mailSvc, email.HTTPOptions{Audit: baseAudit, Logger: log, TrustProxy: cfg.TrustProxy}),
			Settings: settingsHTTP,
			Backup:   backupHTTP,
			Devices:  devices.NewHandler(pool, bucketSvc, fileSvc, auditLog, log, cfg.TrustProxy).WithPublicURL(pub.URL),
			Audit:    audit.NewHandler(pool, log),
			System:   systemHTTP,
			Stats:    stats.NewHandler(stats.NewService(pool, version, nil), log), Logger: log, Version: version, UI: web.Handler()}),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", cfg.ListenAddr, "mode", cfg.DeploymentMode, "version", version)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		log.Info("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	}
	return nil
}

// trashRetention maps TRASH_RETENTION=0 ("off") to the files package's
// negative value, since its zero means the default.
func trashRetention(d time.Duration) time.Duration {
	if d == 0 {
		return -1
	}
	return d
}

// traefikDir is where to write the bundled Traefik's route: only in server
// mode, where the install script runs Traefik next to the app.
func traefikDir(cfg config.Config) string {
	if cfg.DeploymentMode != "server" {
		return ""
	}
	return cfg.TraefikDynamicDir
}
