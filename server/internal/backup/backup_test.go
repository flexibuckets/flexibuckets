package backup_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/flexibuckets/flexibuckets/server/internal/auth"
	"github.com/flexibuckets/flexibuckets/server/internal/backup"
	"github.com/flexibuckets/flexibuckets/server/internal/crypto"
	"github.com/flexibuckets/flexibuckets/server/internal/db"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func cipher(t *testing.T, b byte) *crypto.Cipher {
	k := make([]byte, 32)
	for i := range k {
		k[i] = b
	}
	c, err := crypto.NewCipher(base64.StdEncoding.EncodeToString(k))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCrypto(t *testing.T) {
	enc, err := backup.Encrypt([]byte(`{"a":1}`), "keyword-123456")
	if err != nil {
		t.Fatal(err)
	}
	if out, err := backup.Decrypt(enc, "keyword-123456"); err != nil || string(out) != `{"a":1}` {
		t.Fatalf("round trip = %q, %v", out, err)
	}
	if _, err := backup.Decrypt(enc, "wrong-keyword-1"); !errors.Is(err, backup.ErrKeyword) {
		t.Fatalf("wrong keyword: %v", err)
	}
	if _, err := backup.Decrypt("bm90IGEgYmFja3Vw", "x"); !errors.Is(err, backup.ErrNotBackup) {
		t.Fatalf("garbage: %v", err)
	}
	// A file made by v1's Node code decrypts.
	raw, _ := os.ReadFile("testdata/v1.flexibak")
	out, err := backup.Decrypt(string(raw), "v1-keyword-123")
	if err != nil || !strings.Contains(string(out), `"Admin@Example.com"`) {
		t.Fatalf("v1 fixture: %v", err)
	}
}

func fresh(t *testing.T) (*pgxpool.Pool, context.Context) {
	url := os.Getenv("FB_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("FB_TEST_DATABASE_URL not set; skipping Postgres test")
	}
	ctx := context.Background()
	pool, err := db.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, pool, quiet); err != nil {
		t.Fatal(err)
	}
	return pool, ctx
}

func decode(t *testing.T, enc, kw string) backup.Payload {
	t.Helper()
	plain, err := backup.Decrypt(enc, kw)
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(strings.NewReader(string(plain)))
	dec.UseNumber()
	var p backup.Payload
	if err := dec.Decode(&p); err != nil {
		t.Fatal(err)
	}
	return p
}

// A v1 backup restores onto a fresh v2 server whose admin registered with
// the same email: the admin takes the backup's id and stays signed in.
func TestImportV1Backup(t *testing.T) {
	pool, ctx := fresh(t)
	authSvc := auth.NewService(auth.NewPGStore(pool), auth.Options{Logger: quiet})
	if _, err := authSvc.Register(ctx, "admin@example.com", "correct horse battery", "", auth.ClientMeta{}); err != nil {
		t.Fatal(err)
	}
	_, token, err := authSvc.Login(ctx, "admin@example.com", "correct horse battery", auth.ClientMeta{})
	if err != nil {
		t.Fatal(err)
	}
	k2 := cipher(t, 2)
	reloaded := false
	svc := backup.NewService(pool, backup.Options{Cipher: k2, Logger: quiet, OnImport: func(context.Context) { reloaded = true }})
	raw, _ := os.ReadFile("testdata/v1.flexibak")
	res, err := svc.Import(ctx, decode(t, string(raw), "v1-keyword-123"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Counts["users"] != 1 || res.Counts["s3Credentials"] != 1 || res.Counts["webhooks"] != 1 || !reloaded || len(res.Warnings) != 0 {
		t.Fatalf("result = %+v reloaded=%v", res, reloaded)
	}
	u, err := authSvc.UserForSession(ctx, token)
	if err != nil || u.ID != "v1user" || u.Name != "Old Admin" {
		t.Fatalf("session after import = %+v, %v", u, err)
	}
	var ak, sk, hash, secret, smtp, domain string
	var events []string
	if err := pool.QueryRow(ctx, `SELECT "accessKey", "secretKey", "credentialHash" FROM "S3Credential" WHERE "id" = 'v1cred'`).Scan(&ak, &sk, &hash); err != nil {
		t.Fatal(err)
	}
	if a, _ := k2.Decrypt(ak); a != "AKIAOLD" || !crypto.IsEncrypted(sk) || hash != crypto.CredentialHash("photos", "AKIAOLD", "oldsecret") {
		t.Fatalf("s3 keys = %q %q %q", ak, sk, hash)
	}
	_ = pool.QueryRow(ctx, `SELECT "secret", "events"::text[] FROM "Webhook" WHERE "id" = 'v1hook'`).Scan(&secret, &events)
	if s, _ := k2.Decrypt(secret); s != "whsec_old" || len(events) != 2 {
		t.Fatalf("webhook = %q %v", secret, events)
	}
	_ = pool.QueryRow(ctx, `SELECT "smtpConfig"->>'password', "domain" FROM "settings" WHERE "id" = 'current'`).Scan(&smtp, &domain)
	if p, _ := k2.Decrypt(smtp); p != "smtppw" || domain != "files.example.com" {
		t.Fatalf("settings = %q %q", smtp, domain)
	}
	// Importing the same backup again changes nothing and doesn't fail.
	if _, err := svc.Import(ctx, decode(t, string(raw), "v1-keyword-123")); err != nil {
		t.Fatal(err)
	}
}

func TestExportImportRoundTrip(t *testing.T) {
	pool, ctx := fresh(t)
	k1 := cipher(t, 1)
	exec1 := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	ak, _ := k1.Encrypt("AKIA1")
	sk, _ := k1.Encrypt("secret1")
	hs, _ := k1.Encrypt("whsec_1")
	exec1(`INSERT INTO "User" ("id", "email", "password", "isAdmin", "updatedAt") VALUES ('ann', 'ann@example.com', 'hash', true, now()), ('ben', 'ben@example.com', NULL, false, now())`)
	exec1(`INSERT INTO "S3Credential" ("id", "userId", "bucket", "region", "endpointUrl", "accessKey", "secretKey", "updatedAt") VALUES ('c', 'ann', 'b', 'auto', 'http://s3', $1, $2, now())`, ak, sk)
	exec1(`INSERT INTO "Folder" ("id", "name", "userId", "s3CredentialId", "updatedAt") VALUES ('f1', 'A', 'ann', 'c', now())`)
	exec1(`INSERT INTO "Folder" ("id", "name", "userId", "s3CredentialId", "parentId", "updatedAt") VALUES ('f2', 'B', 'ann', 'c', 'f1', now())`)
	exec1(`INSERT INTO "File" ("id", "name", "type", "size", "s3Key", "userId", "s3CredentialId", "folderId", "createdAt", "updatedAt", "trashedAt")
		VALUES ('x', 'x.txt', 'text/plain', '12', 'A/B/x.txt', 'ann', 'c', 'f2', '2025-03-04 05:06:07.891', now(), now())`)
	exec1(`INSERT INTO "SharedFile" ("id", "fileId", "sharedById", "downloadUrl", "updatedAt") VALUES ('s', 'x', 'ann', 'tok', now())`)
	exec1(`INSERT INTO "Webhook" ("id", "userId", "url", "secret", "events", "updatedAt") VALUES ('h', 'ann', 'https://h', $1, ARRAY['FILE_UPLOAD']::"WebhookEvent"[], now())`, hs)
	exec1(`INSERT INTO "ApiKey" ("id", "name", "hashedKey", "userId", "readOnly") VALUES ('k', 'k', 'hashed', 'ann', true)`)
	exec1(`INSERT INTO "settings" ("id", "allowSignups", "domain", "domainHttps", "updatedAt") VALUES ('default', true, 'nas.lan:8080', false, now())`)

	p, err := backup.NewService(pool, backup.Options{Cipher: k1, Version: "test", Logger: quiet}).Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if c := p.Data["s3Credentials"][0]; c["secretKey"] != "secret1" {
		t.Fatalf("export keeps secrets encrypted: %v", c)
	}
	if f := p.Data["files"][0]; f["createdAt"] != "2025-03-04T05:06:07.891Z" {
		t.Fatalf("file time = %v", f["createdAt"])
	}
	plain, _ := json.Marshal(p)
	enc, err := backup.Encrypt(plain, "round-trip-keyword")
	if err != nil {
		t.Fatal(err)
	}
	// v1's decrypt code reads it (when Node is installed).
	if node, err := exec.LookPath("node"); err == nil && os.Getenv("FB_V1_DECRYPT_JS") != "" {
		f := filepath.Join(t.TempDir(), "b.flexibak")
		_ = os.WriteFile(f, []byte(enc), 0o600)
		out, err := exec.Command(node, os.Getenv("FB_V1_DECRYPT_JS"), f, "round-trip-keyword").CombinedOutput()
		if err != nil || !strings.Contains(string(out), `"s3":[["AKIA1","secret1"]]`) || !strings.Contains(string(out), `"created"`) {
			t.Fatalf("v1 decrypt: %s %v", out, err)
		}
		t.Logf("v1 reads it: %s", out)
	}

	// Restore onto an empty server with a different ENCRYPTION_KEY.
	pool, ctx = fresh(t)
	k2 := cipher(t, 2)
	res, err := backup.NewService(pool, backup.Options{Cipher: k2, Logger: quiet}).Import(ctx, decode(t, enc, "round-trip-keyword"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Counts["files"] != 1 || res.Counts["folders"] != 2 || res.Counts["sharedFiles"] != 1 || res.Counts["apiKeys"] != 1 || res.Counts["users"] != 2 {
		t.Fatalf("counts = %+v", res.Counts)
	}
	var gotSK, gotHook, created string
	var https, ro bool
	_ = pool.QueryRow(ctx, `SELECT "secretKey" FROM "S3Credential" WHERE "id" = 'c'`).Scan(&gotSK)
	_ = pool.QueryRow(ctx, `SELECT "secret" FROM "Webhook" WHERE "id" = 'h'`).Scan(&gotHook)
	_ = pool.QueryRow(ctx, `SELECT to_char("createdAt", 'YYYY-MM-DD HH24:MI:SS.MS') FROM "File" WHERE "id" = 'x' AND "trashedAt" IS NOT NULL`).Scan(&created)
	_ = pool.QueryRow(ctx, `SELECT "domainHttps" FROM "settings" WHERE "id" = 'default'`).Scan(&https)
	_ = pool.QueryRow(ctx, `SELECT "readOnly" FROM "ApiKey" WHERE "id" = 'k'`).Scan(&ro)
	if s, _ := k2.Decrypt(gotSK); s != "secret1" {
		t.Fatalf("secret key = %q", gotSK)
	}
	if s, _ := k2.Decrypt(gotHook); s != "whsec_1" || created != "2025-03-04 05:06:07.891" || https || !ro {
		t.Fatalf("hook=%q created=%q https=%v ro=%v", gotHook, created, https, ro)
	}

	// A backup that doesn't fit imports nothing.
	bad := decode(t, enc, "round-trip-keyword")
	bad.Data["users"] = append(bad.Data["users"], map[string]any{"id": "cy", "email": "cy@example.com", "updatedAt": "2025-01-01T00:00:00Z"})
	bad.Data["files"][0]["s3CredentialId"] = "missing"
	var ie *backup.ImportError
	if _, err := backup.NewService(pool, backup.Options{Cipher: k2, Logger: quiet}).Import(ctx, bad); !errors.As(err, &ie) {
		t.Fatalf("bad import: %v", err)
	}
	var n int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM "User" WHERE "id" = 'cy'`).Scan(&n)
	if n != 0 {
		t.Fatal("a failed import left rows behind")
	}
}
