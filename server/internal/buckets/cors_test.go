package buckets_test

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"slices"
	"testing"

	"github.com/flexibuckets/flexibuckets/server/internal/buckets"
	"github.com/flexibuckets/flexibuckets/server/internal/crypto"
	"github.com/flexibuckets/flexibuckets/server/internal/s3x"
	"github.com/minio/minio-go/v7/pkg/cors"
)

func TestSyncCORSAndNewBuckets(t *testing.T) {
	cipher, _ := crypto.NewCipher(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	store, s3, rec := newStore(), &fakeS3{}, &recAudit{}
	origins := []string{"https://files.example.com"}
	svc := buckets.NewService(store, cipher, buckets.Options{S3: s3, Audit: rec, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		CORSOrigins: func() []string { return origins }})
	ctx := context.Background()
	add := func(user, name, provider string) {
		if _, _, err := svc.Create(ctx, buckets.Actor{UserID: user}, buckets.Input{Bucket: name, Endpoint: "http://s3.test", Region: "us-east-1",
			AccessKey: "AKIA" + name, SecretKey: "s", Provider: provider}); err != nil {
			t.Fatal(err)
		}
	}
	add("alice", "one", "")
	add("bob", "two", "")
	add("bob", "b2", "BACKBLAZE")
	// New buckets are set up for the web UI's origin straight away.
	if !slices.Equal(s3.cors["one"], origins) || !slices.Equal(s3.cors["two"], origins) || s3.cors["b2"] != nil {
		t.Fatalf("after create = %v", s3.cors)
	}
	res, err := svc.SyncCORS(ctx, []string{"https://New.example.com/", "http://localhost:3000"}, "domain changed")
	if err != nil || len(res) != 3 {
		t.Fatalf("sync = %v, %v", res, err)
	}
	applied, skipped := 0, 0
	for _, r := range res {
		if r.Applied {
			applied++
		}
		if r.Skipped {
			skipped++
		}
	}
	if applied != 2 || skipped != 1 || s3.cors["one"][0] != "https://new.example.com" {
		t.Fatalf("sync results = %+v, cors = %v", res, s3.cors)
	}
	n := 0
	for _, e := range rec.entries {
		if e.Action == "BUCKET_CORS_UPDATE" && e.Details["reason"] == "domain changed" {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("audit entries = %d", n)
	}
	if _, err := svc.SyncCORS(ctx, []string{"not an origin"}, "x"); err == nil {
		t.Fatal("bad origin accepted")
	}
}

// Against a real S3 server: MergeCORS keeps the origins already allowed and
// rules FlexiBuckets didn't write; SetCORS keeps those rules too.
func TestMergeCORSAgainstRealS3(t *testing.T) {
	_, endpoint := integrationEnv(t)
	makeBucket(t, endpoint, "fb-cors")
	ep, _ := s3x.NormaliseEndpoint(endpoint)
	c := s3x.Conn{Endpoint: ep, Region: "us-east-1", Bucket: "fb-cors", AccessKey: testAK, SecretKey: testSK}
	ctx := context.Background()
	cl, _ := s3x.Client(c, 1)
	other := cors.Rule{ID: "theirs", AllowedOrigin: []string{"https://other.example.com"}, AllowedMethod: []string{"GET"}}
	if err := cl.SetBucketCors(ctx, "fb-cors", cors.NewConfig([]cors.Rule{other})); err != nil {
		var se *s3x.Error
		if errors.As(s3x.Explain(err, "fb-cors"), &se) && se.Code == "not_supported" {
			t.Skip("this S3 server has no bucket CORS")
		}
		t.Fatal(err)
	}
	if err := s3x.SetCORS(ctx, c, []string{"https://old.example.com"}); err != nil {
		t.Fatal(err)
	}
	got, err := s3x.MergeCORS(ctx, c, []string{"https://new.example.com", "https://old.example.com"})
	if err != nil || !slices.Equal(got, []string{"https://new.example.com", "https://old.example.com"}) {
		t.Fatalf("merge = %v, %v", got, err)
	}
	cfg, err := cl.GetBucketCors(ctx, "fb-cors")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range cfg.CORSRules {
		ids = append(ids, r.ID)
		if r.ID == "flexibuckets" && !slices.Equal(r.AllowedOrigin, got) {
			t.Fatalf("stored origins = %v", r.AllowedOrigin)
		}
	}
	if !slices.Contains(ids, "theirs") || !slices.Contains(ids, "flexibuckets") {
		t.Fatalf("rules = %v", ids)
	}
	// The rule holds at most 10 origins; the newest are kept.
	var many []string
	for i := range 12 {
		many = append(many, "https://d"+string(rune('a'+i))+".example.com")
	}
	got, err = s3x.MergeCORS(ctx, c, many)
	if err != nil || len(got) != 10 || got[0] != many[0] {
		t.Fatalf("cap = %v, %v", got, err)
	}
}
