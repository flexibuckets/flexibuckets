// Package s3x wraps minio-go for the operations FlexiBuckets runs against
// users' S3-compatible buckets, and turns provider errors into messages a
// person can act on.
package s3x

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/cors"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// Conn is everything needed to reach one bucket. Keys are plaintext here;
// they are only ever held in memory.
type Conn struct {
	Endpoint  string // as stored: "host[:port]" (HTTPS) or "http://host[:port]"
	Region    string
	Bucket    string
	AccessKey string
	SecretKey string
}

var hostPort = regexp.MustCompile(`^[A-Za-z0-9.-]+(:[0-9]{1,5})?$`)

// NormaliseEndpoint turns user input into the stored form. v1 stored a bare
// host and always used HTTPS on port 443, so a bare host keeps meaning HTTPS.
// "http://host:port" is kept with its scheme so local MinIO works over HTTP.
func NormaliseEndpoint(in string) (string, error) {
	s := strings.TrimSpace(in)
	insecure := false
	switch {
	case strings.HasPrefix(strings.ToLower(s), "https://"):
		s = s[len("https://"):]
	case strings.HasPrefix(strings.ToLower(s), "http://"):
		s = s[len("http://"):]
		insecure = true
	case strings.Contains(s, "://"):
		return "", errors.New("Endpoint must start with https:// or http://, or be a bare host name")
	}
	s = strings.TrimRight(s, "/")
	if strings.Contains(s, "/") {
		return "", errors.New("Endpoint must be a host name without a path, e.g. s3.eu-central-1.wasabisys.com")
	}
	if s == "" || len(s) > 253 || !hostPort.MatchString(s) {
		return "", errors.New("Enter a valid endpoint host name, e.g. <account>.r2.cloudflarestorage.com")
	}
	s = strings.ToLower(s)
	if insecure {
		return "http://" + s, nil
	}
	return s, nil
}

// splitEndpoint returns the host and whether to use TLS for a stored endpoint.
func splitEndpoint(stored string) (host string, secure bool) {
	if rest, ok := strings.CutPrefix(stored, "http://"); ok {
		return rest, false
	}
	return strings.TrimPrefix(stored, "https://"), true
}

var regionRe = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)

// NormaliseRegion lower-cases and checks a region; empty means "auto",
// which v1 also used as its default.
func NormaliseRegion(in string) (string, error) {
	r := strings.ToLower(strings.TrimSpace(in))
	if r == "" {
		return "auto", nil
	}
	if !regionRe.MatchString(r) {
		return "", errors.New("Region may only contain letters, digits and dashes, e.g. auto, us-east-1 or fsn1")
	}
	return r, nil
}

// bucketRe follows S3's general naming rules, loosely enough for providers
// that allow uppercase or underscores in legacy bucket names.
var bucketRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{1,254}$`)

func ValidBucketName(b string) bool { return bucketRe.MatchString(b) }

// Client opens a minio client for c. retries=1 disables retries, which is what
// interactive checks want so a wrong endpoint fails fast.
func Client(c Conn, retries int) (*minio.Client, error) {
	host, secure := splitEndpoint(c.Endpoint)
	region := c.Region
	if region == "" {
		region = "auto"
	}
	return minio.New(host, &minio.Options{
		Creds:      credentials.NewStaticV4(c.AccessKey, c.SecretKey, ""),
		Secure:     secure,
		Region:     region,
		MaxRetries: retries,
	})
}

// Error is a provider failure with a message safe to show the user.
type Error struct {
	Code    string // stable, for the UI: unreachable, bad_access_key, ...
	Message string
	cause   error
}

func (e *Error) Error() string { return e.Message }
func (e *Error) Unwrap() error { return e.cause }

// Explain maps a minio/network error to an *Error.
func Explain(err error, bucket string) *Error {
	if err == nil {
		return nil
	}
	var se *Error
	if errors.As(err, &se) {
		return se
	}
	resp := minio.ToErrorResponse(err)
	switch resp.Code {
	case "InvalidAccessKeyId":
		return &Error{"bad_access_key", "The access key was not recognised. Check it and try again.", err}
	case "SignatureDoesNotMatch":
		return &Error{"bad_secret_key", "The secret key does not match the access key.", err}
	case "NoSuchBucket":
		return &Error{"no_such_bucket", fmt.Sprintf("Bucket %q was not found at this endpoint.", bucket), err}
	case "AccessDenied", "Forbidden":
		return &Error{"access_denied", "These keys are not allowed to access this bucket. Check the key's permissions.", err}
	case "AuthorizationHeaderMalformed", "IllegalLocationConstraintException", "PermanentRedirect":
		msg := "The region does not match this bucket."
		if resp.Region != "" {
			msg = fmt.Sprintf("The region does not match this bucket. Try %q.", resp.Region)
		}
		return &Error{"wrong_region", msg, err}
	case "NotImplemented":
		return &Error{"not_supported", "This provider does not support that operation.", err}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &Error{"timeout", "The storage endpoint did not respond in time.", err}
	}
	var netErr net.Error
	var dnsErr *net.DNSError
	var urlErr *url.Error
	if errors.As(err, &dnsErr) || errors.As(err, &netErr) || errors.As(err, &urlErr) {
		return &Error{"unreachable", "Cannot reach the storage endpoint. Check the endpoint and your network.", err}
	}
	if resp.StatusCode == 403 {
		return &Error{"access_denied", "These keys are not allowed to access this bucket. Check the key's permissions.", err}
	}
	// Provider messages and request URLs can contain credentials or signed
	// query parameters. Keep the original error for internal inspection only.
	return &Error{"provider_error", "The storage provider returned an error. Check the bucket configuration and permissions.", err}
}

// Verify checks list access and reports whether the bucket contains objects.
// It only touches that bucket, so scoped keys (e.g. R2 bucket tokens) pass,
// unlike v1's ListBuckets check. It lists one object rather than using
// HeadBucket: HEAD responses have no body, so every key problem would come
// back as a bare 403 instead of InvalidAccessKeyId, SignatureDoesNotMatch...
func Verify(ctx context.Context, c Conn) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cl, err := Client(c, 1)
	if err != nil {
		return false, &Error{"bad_endpoint", "The endpoint is not valid.", err}
	}
	for obj := range cl.ListObjects(ctx, c.Bucket, minio.ListObjectsOptions{MaxKeys: 1, Recursive: true}) {
		if obj.Err != nil {
			return false, Explain(obj.Err, c.Bucket)
		}
		return true, nil
	}
	if err := ctx.Err(); err != nil {
		return false, Explain(err, c.Bucket)
	}
	return false, nil
}

// Usage is a live count of the objects in a bucket.
type Usage struct {
	Objects   int64 `json:"objects"`
	Bytes     int64 `json:"bytes"`
	Truncated bool  `json:"truncated"` // hit the object cap or the time limit
}

// MeasureUsage lists up to maxObjects objects, giving up after timeout.
func MeasureUsage(ctx context.Context, c Conn, maxObjects int64, timeout time.Duration) (Usage, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cl, err := Client(c, 2)
	if err != nil {
		return Usage{}, &Error{"bad_endpoint", "The endpoint is not valid.", err}
	}
	var u Usage
	for obj := range cl.ListObjects(ctx, c.Bucket, minio.ListObjectsOptions{Recursive: true}) {
		if obj.Err != nil {
			if errors.Is(obj.Err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
				u.Truncated = true
				return u, nil
			}
			return u, Explain(obj.Err, c.Bucket)
		}
		u.Objects++
		u.Bytes += obj.Size
		if u.Objects >= maxObjects {
			u.Truncated = true
			break
		}
	}
	if ctx.Err() != nil {
		u.Truncated = true
	}
	return u, nil
}

// corsRuleID marks the rule FlexiBuckets owns; other rules in the bucket's
// CORS config are left as they are.
const corsRuleID = "flexibuckets"

// MaxCORSOrigins caps FlexiBuckets' rule.
const MaxCORSOrigins = 10

// SetCORS makes FlexiBuckets' rule allow exactly the given browser origins
// (presigned uploads need it), keeping any other rules in the bucket.
func SetCORS(ctx context.Context, c Conn, origins []string) error {
	_, err := putCORS(ctx, c, func([]string) []string { return origins })
	return err
}

// MergeCORS adds origins to FlexiBuckets' rule and keeps the ones it
// already allows, so pages on an old domain keep working. The new origins
// come first; past MaxCORSOrigins the oldest are dropped. It returns the
// rule's origins after the change.
func MergeCORS(ctx context.Context, c Conn, add []string) ([]string, error) {
	return putCORS(ctx, c, func(have []string) []string {
		out := []string{}
		for _, o := range append(append([]string{}, add...), have...) {
			if o != "" && !slices.Contains(out, o) {
				out = append(out, o)
			}
		}
		if len(out) > MaxCORSOrigins {
			out = out[:MaxCORSOrigins]
		}
		return out
	})
}

func putCORS(ctx context.Context, c Conn, origins func(have []string) []string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cl, err := Client(c, 1)
	if err != nil {
		return nil, &Error{"bad_endpoint", "The endpoint is not valid.", err}
	}
	var keep []cors.Rule
	var have []string
	// Some keys may set CORS but not read it; then only our rule is written.
	if cur, err := cl.GetBucketCors(ctx, c.Bucket); err == nil && cur != nil {
		for _, r := range cur.CORSRules {
			if r.ID == corsRuleID {
				have = r.AllowedOrigin
			} else {
				keep = append(keep, r)
			}
		}
	}
	list := origins(have)
	cfg := cors.NewConfig(append(keep, cors.Rule{
		ID:            corsRuleID,
		AllowedOrigin: list,
		AllowedMethod: []string{"GET", "PUT", "POST", "DELETE", "HEAD"},
		AllowedHeader: []string{"*"},
		ExposeHeader:  []string{"ETag", "Content-Length", "Content-Type", "Last-Modified", "x-amz-request-id"},
		MaxAgeSeconds: 3600,
	}))
	if err := cl.SetBucketCors(ctx, c.Bucket, cfg); err != nil {
		return nil, Explain(err, c.Bucket)
	}
	return list, nil
}
