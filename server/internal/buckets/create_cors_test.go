package buckets_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/flexibuckets/flexibuckets/server/internal/auth"
	"github.com/flexibuckets/flexibuckets/server/internal/buckets"
	"github.com/flexibuckets/flexibuckets/server/internal/crypto"
	"github.com/flexibuckets/flexibuckets/server/internal/s3x"
	"github.com/flexibuckets/flexibuckets/server/internal/server"
)

// corsS3 counts CORS calls and can fail them.
type corsS3 struct {
	fakeS3
	calls int
	err   error
}

func (c *corsS3) SetCORS(ctx context.Context, conn s3x.Conn, origins []string) error {
	c.mu.Lock()
	c.calls++
	err := c.err
	c.mu.Unlock()
	if err != nil {
		return err
	}
	return c.fakeS3.SetCORS(ctx, conn, origins)
}

type createResp struct {
	Bucket buckets.View       `json:"bucket"`
	CORS   buckets.CORSResult `json:"cors"`
}

func createWithCORS(t *testing.T, s3 *corsS3, origins func() []string, body string) (*httptest.ResponseRecorder, createResp) {
	t.Helper()
	cipher, err := crypto.NewCipher(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := buckets.NewService(newStore(), cipher, buckets.Options{S3: s3, Audit: &recAudit{}, Logger: log, MaxBucketsPerUser: 3, CORSOrigins: origins})
	as := authStore{users: map[string]auth.User{crypto.HashAPIKey(aliceKey): {ID: "alice", Email: "alice@example.com"}}}
	authH := auth.NewHandler(auth.NewService(as, auth.Options{Logger: log}), auth.HTTPOptions{Logger: log})
	h := server.New(server.Deps{Auth: authH, Buckets: buckets.NewHandler(svc, buckets.HTTPOptions{Logger: log}), Logger: log})
	r := httptest.NewRequest("POST", "http://files.test/api/v2/buckets", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-API-Key", aliceKey)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var out createResp
	if w.Code == http.StatusCreated {
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
	}
	return w, out
}

const noCORSReason = "This provider does not support setting CORS through the S3 API. Set it in the provider's console."

func TestCreateReportsCORS(t *testing.T) {
	origins := func() []string { return []string{"https://files.example.com"} }
	generic := `{"bucket":"photos","endpoint":"http://s3.test","region":"us-east-1","accessKey":"AKIAEXAMPLE1234","secretKey":"s"}`

	t.Run("applied", func(t *testing.T) {
		s3 := &corsS3{}
		w, got := createWithCORS(t, s3, origins, generic)
		want(t, w, 201)
		if !got.CORS.Applied || !slices.Equal(got.CORS.Origins, []string{"https://files.example.com"}) || got.CORS.Reason != "" {
			t.Fatalf("cors = %+v", got.CORS)
		}
	})
	t.Run("provider without a CORS API", func(t *testing.T) {
		s3 := &corsS3{}
		body := strings.Replace(generic, `"region"`, `"provider":"BACKBLAZE","region"`, 1)
		w, got := createWithCORS(t, s3, origins, body)
		want(t, w, 201)
		if got.CORS.Applied || got.CORS.Reason != noCORSReason || s3.calls != 0 {
			t.Fatalf("cors = %+v, calls = %d", got.CORS, s3.calls)
		}
	})
	t.Run("provider without a CORS API and no origins", func(t *testing.T) {
		s3 := &corsS3{}
		body := strings.Replace(generic, `"region"`, `"provider":"STORJ","region"`, 1)
		w, got := createWithCORS(t, s3, nil, body)
		want(t, w, 201)
		if got.CORS.Applied || got.CORS.Reason != noCORSReason || s3.calls != 0 {
			t.Fatalf("cors = %+v, calls = %d", got.CORS, s3.calls)
		}
	})
	t.Run("merge fails", func(t *testing.T) {
		s3 := &corsS3{err: errors.New("access denied")}
		w, got := createWithCORS(t, s3, origins, generic)
		want(t, w, 201)
		if got.CORS.Applied || got.CORS.Reason == "" || got.Bucket.ID == "" {
			t.Fatalf("cors = %+v, bucket = %+v", got.CORS, got.Bucket)
		}
	})
	t.Run("no origins configured", func(t *testing.T) {
		for _, fn := range []func() []string{nil, func() []string { return nil }} {
			s3 := &corsS3{}
			w, got := createWithCORS(t, s3, fn, generic)
			want(t, w, 201)
			if got.CORS.Applied || got.CORS.Reason != "No address to allow yet. Set the instance domain or PUBLIC_URL." || s3.calls != 0 {
				t.Fatalf("cors = %+v, calls = %d", got.CORS, s3.calls)
			}
		}
	})
}
