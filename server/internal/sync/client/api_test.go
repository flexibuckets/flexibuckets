package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAPITransport(t *testing.T) {
	for _, raw := range []string{"http://example.com", "https://user:pass@example.com", "https://example.com/?token=x", "file:///tmp/data"} {
		if _, err := NewAPI(raw, "", false, 0); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
	if _, err := NewAPI("http://example.com", "", true, 0); err != nil {
		t.Fatal(err)
	}
	storage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("device token sent to storage")
		}
		data, err := io.ReadAll(r.Body)
		if err != nil || string(data) != "contents" {
			t.Errorf("storage body = %q, %v", data, err)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer storage.Close()
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fbdev_secret" {
			t.Error("missing device token")
		}
		if r.URL.Path != "/api/v2/device/buckets" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		_, _ = io.WriteString(w, `{"buckets":[]}`)
	}))
	defer control.Close()
	api, err := NewAPI(control.URL, "fbdev_secret", false, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = api.Buckets(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err = api.Put(context.Background(), storage.URL+"?signature=secret", strings.NewReader("contents"), 8); err != nil {
		t.Fatal(err)
	}
}

func TestStorageErrorsDoNotExposeSignedURLs(t *testing.T) {
	api, err := NewAPI("https://example.com", "", false, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"http://example.com/file?secret=signature", "https://user:pass@example.com/file?secret=signature"} {
		err := api.Put(context.Background(), raw, strings.NewReader("x"), 1)
		if err == nil || strings.Contains(err.Error(), "signature") {
			t.Fatalf("unsafe error: %v", err)
		}
	}
}

func TestReportProgress(t *testing.T) {
	var body map[string]any
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "PUT" || r.URL.Path != "/api/v2/device/progress" || r.Header.Get("Authorization") != "Bearer fbdev_secret" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer control.Close()
	api, err := NewAPI(control.URL, "fbdev_secret", false, 0)
	if err != nil {
		t.Fatal(err)
	}
	eta := int64(7)
	if err = api.ReportProgress(context.Background(), Progress{State: "uploading", FilesTotal: 3, ETA: &eta, UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if _, ok := body["updatedAt"]; ok {
		t.Fatal("updatedAt sent; the server sets it")
	}
	if body["state"] != "uploading" || body["filesTotal"] != float64(3) || body["eta"] != float64(7) {
		t.Fatalf("body = %v", body)
	}
}
