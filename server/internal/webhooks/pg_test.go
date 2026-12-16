package webhooks_test

// Webhook tests against real Postgres and a local receiver. They run only
// when FB_TEST_DATABASE_URL is set, and they wipe the public schema.

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/flexibuckets/flexibuckets/server/internal/audit"
	"github.com/flexibuckets/flexibuckets/server/internal/auth"
	"github.com/flexibuckets/flexibuckets/server/internal/crypto"
	"github.com/flexibuckets/flexibuckets/server/internal/db"
	"github.com/flexibuckets/flexibuckets/server/internal/server"
	"github.com/flexibuckets/flexibuckets/server/internal/webhooks"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type hit struct {
	header http.Header
	body   []byte
}

type receiver struct {
	*httptest.Server
	mu     sync.Mutex
	hits   []hit
	status int
}

func newReceiver(t *testing.T) *receiver {
	r := &receiver{status: 200}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.hits = append(r.hits, hit{req.Header.Clone(), b})
		st := r.status
		r.mu.Unlock()
		w.WriteHeader(st)
	}))
	t.Cleanup(r.Close)
	return r
}

func (r *receiver) set(status int) { r.mu.Lock(); r.status = status; r.mu.Unlock() }
func (r *receiver) count() int     { r.mu.Lock(); defer r.mu.Unlock(); return len(r.hits) }
func (r *receiver) last() hit      { r.mu.Lock(); defer r.mu.Unlock(); return r.hits[len(r.hits)-1] }

type env struct {
	t      *testing.T
	ctx    context.Context
	pool   *pgxpool.Pool
	clk    *clock
	svc    *webhooks.Service
	tap    audit.Logger
	h      http.Handler
	cookie string
	annID  string
	key    string // ann's API key
}

func setup(t *testing.T, allowPrivate bool) *env {
	t.Helper()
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
	authSvc := auth.NewService(auth.NewPGStore(pool), auth.Options{Logger: quiet})
	ann, err := authSvc.Register(ctx, "ann@example.com", "correct horse battery", "Ann", auth.ClientMeta{})
	if err != nil {
		t.Fatal(err)
	}
	_, tok, err := authSvc.Login(ctx, "ann@example.com", "correct horse battery", auth.ClientMeta{})
	if err != nil {
		t.Fatal(err)
	}
	key := "flex_webhookTestKey00000000000000000"
	if _, err := pool.Exec(ctx, `INSERT INTO "ApiKey" ("id", "name", "hashedKey", "userId") VALUES ('k', 'k', $1, $2)`, crypto.HashAPIKey(key), ann.ID); err != nil {
		t.Fatal(err)
	}
	cipher, _ := crypto.NewCipher(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	clk := &clock{t: time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)}
	base := audit.NewPG(pool, quiet)
	svc := webhooks.NewService(pool, webhooks.Options{Cipher: cipher, Audit: base, Logger: quiet, AllowPrivate: allowPrivate,
		Timeout: 3 * time.Second, Now: clk.now})
	h := server.New(server.Deps{
		Auth:     auth.NewHandler(authSvc, auth.HTTPOptions{Logger: quiet}),
		Webhooks: webhooks.NewHandler(svc, webhooks.HTTPOptions{Logger: quiet}),
		Logger:   quiet,
	})
	return &env{t: t, ctx: ctx, pool: pool, clk: clk, svc: svc, tap: webhooks.Tap(base, svc), h: h, cookie: tok, annID: ann.ID, key: key}
}

func (e *env) json(method, path string, body any, want int) map[string]any {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	r := httptest.NewRequest(method, "http://fb.test"+path, rd)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", "http://fb.test")
	r.AddCookie(&http.Cookie{Name: auth.CookieName, Value: e.cookie})
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	if w.Code != want {
		e.t.Fatalf("%s %s = %d, want %d: %s", method, path, w.Code, want, w.Body)
	}
	out := map[string]any{}
	if w.Body.Len() > 0 {
		_ = json.Unmarshal(w.Body.Bytes(), &out)
	}
	return out
}

func (e *env) run() int {
	e.t.Helper()
	n, err := e.svc.RunOnce(e.ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *env) upload(user, name string) {
	e.tap.Log(e.ctx, audit.Entry{UserID: user, Action: "FILE_UPLOAD", ResourceType: "file", ResourceID: "f1", ResourceName: name,
		Details: map[string]any{"size": 5}})
}

func (e *env) deliveries(hook string) []any {
	return e.json("GET", "/api/v2/webhooks/"+hook+"/deliveries", nil, 200)["deliveries"].([]any)
}

func sign(secret string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(body)
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

func TestDeliveryAndSigning(t *testing.T) {
	e := setup(t, true)
	rcv := newReceiver(t)

	w := e.json("POST", "/api/v2/webhooks", map[string]any{"url": rcv.URL + "/hook", "events": []string{"file_upload", "FILE_TRASH"},
		"description": "n8n"}, 201)["webhook"].(map[string]any)
	id, secret := w["id"].(string), w["secret"].(string)
	if !strings.HasPrefix(secret, "whsec_") || len(secret) != 38 || w["enabled"] != true {
		t.Fatalf("created = %v", w)
	}
	// The secret is encrypted at rest and never listed.
	var stored string
	_ = e.pool.QueryRow(e.ctx, `SELECT "secret" FROM "Webhook" WHERE "id" = $1`, id).Scan(&stored)
	if !strings.HasPrefix(stored, "enc:") {
		t.Fatalf("stored = %q", stored)
	}
	if l := e.json("GET", "/api/v2/webhooks", nil, 200)["webhooks"].([]any); len(l) != 1 || l[0].(map[string]any)["secret"] != nil {
		t.Fatalf("list = %v", l)
	}

	// Subscribed events from Ann are delivered, signed; others aren't queued.
	e.upload(e.annID, "a.txt")
	e.tap.Log(e.ctx, audit.Entry{UserID: e.annID, Action: "FOLDER_CREATE"})
	e.upload("someone-else", "b.txt")
	if n := e.run(); n != 1 || rcv.count() != 1 {
		t.Fatalf("delivered %d, receiver saw %d", n, rcv.count())
	}
	h := rcv.last()
	if h.header.Get("X-FlexiBuckets-Event") != "FILE_UPLOAD" || h.header.Get("X-FlexiBuckets-Signature") != sign(secret, h.body) ||
		h.header.Get("X-FlexiBuckets-Timestamp") != "1797415200000" {
		t.Fatalf("headers = %v", h.header)
	}
	var body struct {
		ID, Event string
		Timestamp int64
		Data      map[string]any
	}
	if err := json.Unmarshal(h.body, &body); err != nil || body.Event != "FILE_UPLOAD" || body.ID != h.header.Get("X-FlexiBuckets-Delivery") ||
		body.Data["resourceName"] != "a.txt" || body.Data["action"] != "FILE_UPLOAD" || body.Data["details"].(map[string]any)["size"] != float64(5) {
		t.Fatalf("body = %s (%v)", h.body, err)
	}
	d := e.deliveries(id)
	if len(d) != 1 || d[0].(map[string]any)["status"] != "delivered" || d[0].(map[string]any)["lastStatus"] != float64(200) {
		t.Fatalf("log = %v", d)
	}
	if l := e.json("GET", "/api/v2/webhooks", nil, 200)["webhooks"].([]any); l[0].(map[string]any)["lastTriggeredAt"] == nil {
		t.Fatal("lastTriggeredAt not set")
	}

	// Test pings go out at once and aren't logged.
	if r := e.json("POST", "/api/v2/webhooks/"+id+"/test", nil, 200)["result"].(map[string]any); r["success"] != true ||
		rcv.last().header.Get("X-FlexiBuckets-Event") != "test" {
		t.Fatalf("test = %v", r)
	}
	// Redelivery is a new delivery with the same data; rotation re-signs.
	fresh := e.json("POST", "/api/v2/webhooks/"+id+"/rotate-secret", nil, 200)["webhook"].(map[string]any)["secret"].(string)
	e.json("POST", "/api/v2/webhooks/"+id+"/deliveries/"+body.ID+"/redeliver", nil, 202)
	e.run()
	if h := rcv.last(); h.header.Get("X-FlexiBuckets-Signature") != sign(fresh, h.body) || h.header.Get("X-FlexiBuckets-Delivery") == body.ID ||
		!bytes.Contains(h.body, []byte(`"a.txt"`)) {
		t.Fatalf("redelivered = %v %s", h.header, h.body)
	}

	// API keys can't touch webhooks.
	r := httptest.NewRequest("GET", "http://fb.test/api/v2/webhooks", nil)
	r.Header.Set("Authorization", "Bearer "+e.key)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	if rec.Code != 403 {
		t.Fatalf("api key = %d", rec.Code)
	}
	e.json("POST", "/api/v2/webhooks", map[string]any{"url": rcv.URL, "events": []string{"NOPE"}}, 400)
	e.json("POST", "/api/v2/webhooks", map[string]any{"url": rcv.URL, "events": []string{}}, 400)
	e.json("DELETE", "/api/v2/webhooks/"+id, nil, 204)
	e.json("GET", "/api/v2/webhooks/"+id+"/deliveries", nil, 404)
}

func TestRetriesAndAutoDisable(t *testing.T) {
	e := setup(t, true)
	rcv := newReceiver(t)
	rcv.set(500)
	id := e.json("POST", "/api/v2/webhooks", map[string]any{"url": rcv.URL, "events": []string{"FILE_UPLOAD"}}, 201)["webhook"].(map[string]any)["id"].(string)

	e.upload(e.annID, "x")
	e.run()
	if e.run() != 0 {
		t.Fatal("retried before its time")
	}
	// 1m, 5m, 30m, 2h, 6h later: six attempts, then failed.
	for _, d := range []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 6 * time.Hour} {
		e.clk.add(d)
		if e.run() != 1 {
			t.Fatalf("no retry after %v", d)
		}
	}
	e.clk.add(24 * time.Hour)
	if e.run() != 0 || rcv.count() != 6 {
		t.Fatalf("attempts = %d", rcv.count())
	}
	log := e.deliveries(id)[0].(map[string]any)
	if log["status"] != "failed" || log["attempts"] != float64(6) || log["lastStatus"] != float64(500) || !strings.Contains(log["lastError"].(string), "500") {
		t.Fatalf("log = %v", log)
	}

	// A success in between resets the count; five failures in a row turn it off.
	rcv.set(204)
	e.upload(e.annID, "ok")
	e.run()
	rcv.set(500)
	failFully := func() {
		e.upload(e.annID, "x")
		for range 6 {
			e.run()
			e.clk.add(7 * time.Hour)
		}
	}
	for range 4 {
		failFully()
	}
	if w := e.json("GET", "/api/v2/webhooks", nil, 200)["webhooks"].([]any)[0].(map[string]any); w["enabled"] != true || w["failureCount"] != float64(4) {
		t.Fatalf("after 4 = %v", w)
	}
	e.upload(e.annID, "queued behind") // pending when the fifth fails
	failFully()
	w := e.json("GET", "/api/v2/webhooks", nil, 200)["webhooks"].([]any)[0].(map[string]any)
	if w["enabled"] != false || w["failureCount"] != float64(5) {
		t.Fatalf("after 5 = %v", w)
	}
	statuses := map[string]int{}
	for _, d := range e.deliveries(id) {
		statuses[d.(map[string]any)["status"].(string)]++
	}
	if statuses["pending"] != 0 {
		t.Fatalf("statuses = %v", statuses)
	}
	// Off: nothing is queued, redelivery is refused. On again: count reset.
	before := rcv.count()
	e.upload(e.annID, "while off")
	e.run()
	if rcv.count() != before {
		t.Fatal("delivered while off")
	}
	e.json("POST", "/api/v2/webhooks/"+id+"/deliveries/"+e.deliveries(id)[0].(map[string]any)["id"].(string)+"/redeliver", nil, 400)
	if w := e.json("PATCH", "/api/v2/webhooks/"+id, map[string]any{"enabled": true}, 200)["webhook"].(map[string]any); w["failureCount"] != float64(0) {
		t.Fatalf("re-enabled = %v", w)
	}
}

func TestPrivateAddressesAndV1Secrets(t *testing.T) {
	e := setup(t, false)
	rcv := newReceiver(t) // on 127.0.0.1

	out := e.json("POST", "/api/v2/webhooks", map[string]any{"url": rcv.URL, "events": []string{"FILE_UPLOAD"}}, 400)
	if !strings.Contains(out["error"].(string), "WEBHOOK_ALLOW_PRIVATE") {
		t.Fatalf("error = %v", out)
	}
	// A v1 row: plain-text secret, URL saved before v2 checked it.
	if _, err := e.pool.Exec(e.ctx, `INSERT INTO "Webhook" ("id", "userId", "url", "secret", "events", "updatedAt")
		VALUES ('v1hook', $1, $2, 'whsec_v1PlainSecret', '{FILE_UPLOAD}', now())`, e.annID, rcv.URL); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SealLegacySecrets(e.ctx); err != nil {
		t.Fatal(err)
	}
	var stored string
	_ = e.pool.QueryRow(e.ctx, `SELECT "secret" FROM "Webhook" WHERE "id" = 'v1hook'`).Scan(&stored)
	if !strings.HasPrefix(stored, "enc:") {
		t.Fatalf("not sealed: %q", stored)
	}
	// Delivering to it is blocked at connect time.
	e.upload(e.annID, "x")
	e.run()
	d := e.deliveries("v1hook")[0].(map[string]any)
	if rcv.count() != 0 || !strings.Contains(d["lastError"].(string), "blocked") {
		t.Fatalf("delivery = %v, hits %d", d, rcv.count())
	}
	if r := e.json("POST", "/api/v2/webhooks/v1hook/test", nil, 200)["result"].(map[string]any); r["success"] != false {
		t.Fatalf("test = %v", r)
	}

	// With private addresses allowed, the old secret still signs.
	e2 := &env{t: t, ctx: e.ctx, pool: e.pool, clk: e.clk}
	e2.svc = webhooks.NewService(e.pool, webhooks.Options{Cipher: mustCipher(), Logger: quiet, AllowPrivate: true, Now: e.clk.now})
	e.clk.add(time.Minute)
	e2.run()
	if rcv.count() != 1 || rcv.last().header.Get("X-FlexiBuckets-Signature") != sign("whsec_v1PlainSecret", rcv.last().body) {
		t.Fatalf("v1 secret signing failed: %d hits", rcv.count())
	}
}

func mustCipher() *crypto.Cipher {
	c, _ := crypto.NewCipher(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	return c
}
