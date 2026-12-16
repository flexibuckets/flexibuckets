// Package client implements one-way, resumable desktop backups.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/time/rate"
)

type Bucket struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Prefixes []string `json:"prefixes"`
}
type Part struct {
	Number int    `json:"number"`
	ETag   string `json:"etag"`
	Size   int64  `json:"size"`
}
type PartURL struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
}
type Upload struct {
	ID        string    `json:"id"`
	Key       string    `json:"key"`
	Mode      string    `json:"mode"`
	URL       string    `json:"url"`
	PartSize  int64     `json:"partSize"`
	PartCount int       `json:"partCount"`
	Parts     []PartURL `json:"parts"`
	Uploaded  []Part    `json:"uploaded"`
}
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string { return e.Message }

type API struct {
	base, token string
	allowHTTP   bool
	http        *http.Client
	limit       *rate.Limiter
}

// NewAPI refuses credentials in URLs and requires HTTPS except on loopback.
// Explicit allowHTTP permits trusted LAN installations using plain HTTP.
func NewAPI(base, token string, allowHTTP bool, bytesPerSecond int64) (*API, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(base), "/"))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || !safeScheme(u, allowHTTP) {
		return nil, fmt.Errorf("Use an HTTPS server URL, or explicitly allow HTTP for a trusted LAN")
	}
	a := &API{base: u.String(), token: token, allowHTTP: allowHTTP, http: &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	if bytesPerSecond > 0 {
		a.limit = rate.NewLimiter(rate.Limit(bytesPerSecond), 64<<10)
	}
	return a, nil
}
func safeScheme(u *url.URL, allow bool) bool {
	if u.Scheme == "https" {
		return true
	}
	if u.Scheme != "http" {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	return allow || strings.EqualFold(u.Hostname(), "localhost") || (ip != nil && ip.IsLoopback())
}
func (a *API) call(ctx context.Context, method, route string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, a.base+"/api/v2/device"+route, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if a.token != "" {
		req.Header.Set("Authorization", "Bearer "+a.token)
	}
	res, err := a.http.Do(req)
	if err != nil {
		return fmt.Errorf("cannot reach backup server: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(res.Body, 8192)).Decode(&e)
		if e.Error == "" {
			e.Error = fmt.Sprintf("Server returned HTTP %d", res.StatusCode)
		}
		return &APIError{res.StatusCode, e.Error}
	}
	if out != nil {
		return json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(out)
	}
	return nil
}
func (a *API) Pair(ctx context.Context, code, name, platform string) (string, error) {
	var out struct {
		Token string `json:"token"`
	}
	err := a.call(ctx, "POST", "/pair", map[string]string{"code": code, "name": name, "platform": platform}, &out)
	return out.Token, err
}
func (a *API) Buckets(ctx context.Context) ([]Bucket, error) {
	var out struct {
		Buckets []Bucket `json:"buckets"`
	}
	err := a.call(ctx, "GET", "/buckets", nil, &out)
	return out.Buckets, err
}
func (a *API) Start(ctx context.Context, bucket, key string, size int64) (Upload, error) {
	var out struct {
		Upload Upload `json:"upload"`
	}
	err := a.call(ctx, "POST", "/uploads", map[string]any{"bucketId": bucket, "path": key, "size": size, "type": ""}, &out)
	return out.Upload, err
}
func (a *API) Status(ctx context.Context, id string) (Upload, error) {
	var out struct {
		Upload Upload `json:"upload"`
	}
	err := a.call(ctx, "GET", "/uploads/"+url.PathEscape(id), nil, &out)
	return out.Upload, err
}
func (a *API) Sign(ctx context.Context, id string, parts []int) (Upload, error) {
	var out struct {
		Upload Upload `json:"upload"`
	}
	err := a.call(ctx, "POST", "/uploads/"+url.PathEscape(id)+"/sign", map[string]any{"parts": parts}, &out)
	return out.Upload, err
}
func (a *API) Complete(ctx context.Context, id string) (string, error) {
	var out struct {
		ETag string `json:"etag"`
	}
	err := a.call(ctx, "POST", "/uploads/"+url.PathEscape(id)+"/complete", nil, &out)
	return out.ETag, err
}
func (a *API) Abort(ctx context.Context, id string) error {
	return a.call(ctx, "DELETE", "/uploads/"+url.PathEscape(id), nil, nil)
}

// ReportProgress sends the device's backup progress. The server sets the
// time it was received, so updatedAt is left out.
func (a *API) ReportProgress(ctx context.Context, p Progress) error {
	body := struct {
		Progress
		UpdatedAt *struct{} `json:"updatedAt,omitempty"`
	}{Progress: p}
	return a.call(ctx, "PUT", "/progress", body, nil)
}

type limitedReader struct {
	ctx   context.Context
	r     io.Reader
	limit *rate.Limiter
}

func (r *limitedReader) Read(p []byte) (int, error) {
	if len(p) > 32<<10 {
		p = p[:32<<10]
	}
	if err := r.limit.WaitN(r.ctx, len(p)); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

// Put streams exactly one part directly to the signed storage URL.
func (a *API) Put(ctx context.Context, rawURL string, source io.Reader, size int64) error {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" || u.User != nil || !safeScheme(u, a.allowHTTP) {
		return fmt.Errorf("Storage URL must use HTTPS")
	}
	var body io.Reader
	if size > 0 {
		body = source
		if a.limit != nil {
			body = &limitedReader{ctx, source, a.limit}
		}
	}
	req, err := http.NewRequestWithContext(ctx, "PUT", u.String(), body)
	if err != nil {
		return fmt.Errorf("invalid storage URL")
	}
	req.ContentLength = size
	res, err := a.http.Do(req)
	if err != nil {
		return fmt.Errorf("storage upload failed")
	} // URLs contain credentials.
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 8192))
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("storage returned HTTP %d", res.StatusCode)
	}
	return nil
}
