package s3x

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/minio/minio-go/v7"
)

func TestVerifyDetectsContentsWithOneKey(t *testing.T) {
	for _, key := range []string{"", "nested/photo.jpg", "empty-folder/"} {
		t.Run("key="+key, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				if r.Method != "GET" || q.Get("max-keys") != "1" || q.Get("delimiter") != "" {
					t.Errorf("unexpected list request: %s %s", r.Method, r.URL.Path)
				}
				w.Header().Set("Content-Type", "application/xml")
				fmt.Fprint(w, "<ListBucketResult>")
				if key != "" {
					fmt.Fprintf(w, "<Contents><Key>%s</Key><Size>0</Size></Contents>", key)
				}
				fmt.Fprint(w, "</ListBucketResult>")
			}))
			defer srv.Close()
			has, err := Verify(context.Background(), Conn{Endpoint: srv.URL, Bucket: "photos", Region: "us-east-1", AccessKey: "test", SecretKey: "test"})
			if err != nil || has != (key != "") {
				t.Fatalf("hasObjects=%v err=%v", has, err)
			}
		})
	}
}

func TestNormaliseEndpoint(t *testing.T) {
	ok := map[string]string{
		"abc.r2.cloudflarestorage.com":   "abc.r2.cloudflarestorage.com",
		"https://S3.Wasabisys.com/":      "s3.wasabisys.com",
		"  fsn1.your-objectstorage.com ": "fsn1.your-objectstorage.com",
		"http://localhost:9000":          "http://localhost:9000",
		"HTTP://192.168.1.10:9000/":      "http://192.168.1.10:9000",
		"minio.lan:9443":                 "minio.lan:9443",
	}
	for in, want := range ok {
		got, err := NormaliseEndpoint(in)
		if err != nil || got != want {
			t.Errorf("NormaliseEndpoint(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "ftp://x.com", "https://x.com/bucket", "x .com", "https://", "a/b"} {
		if got, err := NormaliseEndpoint(in); err == nil {
			t.Errorf("NormaliseEndpoint(%q) = %q, want error", in, got)
		}
	}
}

func TestSplitEndpointKeepsV1Meaning(t *testing.T) {
	if h, sec := splitEndpoint("s3.example.com"); h != "s3.example.com" || !sec {
		t.Error("bare host (v1 rows) must mean HTTPS")
	}
	if h, sec := splitEndpoint("http://localhost:9000"); h != "localhost:9000" || sec {
		t.Error("http:// must mean plain HTTP")
	}
}

func TestNormaliseRegion(t *testing.T) {
	for in, want := range map[string]string{"": "auto", "AUTO": "auto", "ap-south-1": "ap-south-1", "fsn1": "fsn1"} {
		if got, err := NormaliseRegion(in); err != nil || got != want {
			t.Errorf("%q -> %q, %v", in, got, err)
		}
	}
	if _, err := NormaliseRegion("us east"); err == nil {
		t.Error("want error")
	}
}

func TestExplain(t *testing.T) {
	cases := map[string]error{
		"bad_access_key": minio.ErrorResponse{Code: "InvalidAccessKeyId"},
		"bad_secret_key": minio.ErrorResponse{Code: "SignatureDoesNotMatch"},
		"no_such_bucket": minio.ErrorResponse{Code: "NoSuchBucket"},
		"access_denied":  minio.ErrorResponse{Code: "AccessDenied"},
		"wrong_region":   minio.ErrorResponse{Code: "AuthorizationHeaderMalformed", Region: "eu-west-1"},
		"timeout":        context.DeadlineExceeded,
		"unreachable":    &net.OpError{Op: "dial", Err: errors.New("connection refused")},
	}
	for code, err := range cases {
		if got := Explain(err, "b"); got.Code != code {
			t.Errorf("Explain(%v).Code = %s, want %s", err, got.Code, code)
		}
	}
	if got := Explain(minio.ErrorResponse{Code: "AuthorizationHeaderMalformed", Region: "eu-west-1"}, "b"); got.Message != `The region does not match this bucket. Try "eu-west-1".` {
		t.Errorf("region hint missing: %s", got.Message)
	}
}

func TestExplainDoesNotExposeProviderSecrets(t *testing.T) {
	for _, err := range []error{
		errors.New("request https://example.test/?secret=private failed"),
		minio.ErrorResponse{Code: "Unknown", Message: "secret=private"},
	} {
		got := Explain(err, "bucket")
		if got.Code != "provider_error" || strings.Contains(got.Message, "private") {
			t.Fatalf("unsafe provider error: %s", got.Message)
		}
	}
}
