package s3x

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/minio/minio-go/v7"
)

// ErrNoSuchKey is returned when an object does not exist.
var ErrNoSuchKey = errors.New("s3x: no such object")

func open(c Conn) (*minio.Client, error) {
	cl, err := Client(c, 3)
	if err != nil {
		return nil, &Error{"bad_endpoint", "The endpoint is not valid.", err}
	}
	return cl, nil
}

// PresignPut returns a URL that accepts one PUT of the object.
func PresignPut(ctx context.Context, c Conn, key string, expiry time.Duration) (string, error) {
	cl, err := open(c)
	if err != nil {
		return "", err
	}
	u, err := cl.PresignedPutObject(ctx, c.Bucket, key, expiry)
	if err != nil {
		return "", Explain(err, c.Bucket)
	}
	return u.String(), nil
}

// PresignGet returns a download URL. filename sets the name the browser saves
// it as; inline asks the browser to show it instead of saving.
func PresignGet(ctx context.Context, c Conn, key string, expiry time.Duration, filename string, inline bool) (string, error) {
	cl, err := open(c)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	if filename != "" {
		disp := "attachment"
		if inline {
			disp = "inline"
		}
		q.Set("response-content-disposition", ContentDisposition(disp, filename))
	}
	u, err := cl.PresignedGetObject(ctx, c.Bucket, key, expiry, q)
	if err != nil {
		return "", Explain(err, c.Bucket)
	}
	return u.String(), nil
}

// ContentDisposition builds a header value that keeps non-ASCII names intact.
func ContentDisposition(disp, filename string) string {
	if v := mime.FormatMediaType(disp, map[string]string{"filename": filename}); v != "" {
		return v
	}
	return disp
}

// CreateMultipart starts a multipart upload and returns its UploadId.
func CreateMultipart(ctx context.Context, c Conn, key, contentType string) (string, error) {
	cl, err := open(c)
	if err != nil {
		return "", err
	}
	id, err := minio.Core{Client: cl}.NewMultipartUpload(ctx, c.Bucket, key, minio.PutObjectOptions{ContentType: contentType})
	if err != nil {
		return "", Explain(err, c.Bucket)
	}
	return id, nil
}

// PresignPart returns a URL for uploading one part (1-based) of a multipart upload.
func PresignPart(ctx context.Context, c Conn, key, uploadID string, part int, expiry time.Duration) (string, error) {
	cl, err := open(c)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	q.Set("partNumber", strconv.Itoa(part))
	q.Set("uploadId", uploadID)
	u, err := cl.Presign(ctx, "PUT", c.Bucket, key, expiry, q)
	if err != nil {
		return "", Explain(err, c.Bucket)
	}
	return u.String(), nil
}

// Part is an uploaded part of a multipart upload.
type Part struct {
	Number int    `json:"number"`
	ETag   string `json:"etag"`
	Size   int64  `json:"size"`
}

// ListParts returns every part uploaded so far, in order.
func ListParts(ctx context.Context, c Conn, key, uploadID string) ([]Part, error) {
	cl, err := open(c)
	if err != nil {
		return nil, err
	}
	core := minio.Core{Client: cl}
	var out []Part
	marker := 0
	for {
		res, err := core.ListObjectParts(ctx, c.Bucket, key, uploadID, marker, 1000)
		if err != nil {
			if minio.ToErrorResponse(err).Code == "NoSuchUpload" {
				return nil, &Error{"no_such_upload", "This upload no longer exists at the provider. Start it again.", err}
			}
			return nil, Explain(err, c.Bucket)
		}
		for _, p := range res.ObjectParts {
			out = append(out, Part{Number: p.PartNumber, ETag: p.ETag, Size: p.Size})
		}
		if !res.IsTruncated || res.NextPartNumberMarker <= marker {
			return out, nil
		}
		marker = res.NextPartNumberMarker
	}
}

// CompleteMultipart joins the parts into the final object.
func CompleteMultipart(ctx context.Context, c Conn, key, uploadID string, parts []Part) error {
	cl, err := open(c)
	if err != nil {
		return err
	}
	cp := make([]minio.CompletePart, len(parts))
	for i, p := range parts {
		cp[i] = minio.CompletePart{PartNumber: p.Number, ETag: p.ETag}
	}
	_, err = minio.Core{Client: cl}.CompleteMultipartUpload(ctx, c.Bucket, key, uploadID, cp, minio.PutObjectOptions{})
	if err != nil {
		if minio.ToErrorResponse(err).Code == "NoSuchUpload" {
			return &Error{"no_such_upload", "This upload no longer exists at the provider. Start it again.", err}
		}
		return Explain(err, c.Bucket)
	}
	return nil
}

// AbortMultipart discards an unfinished multipart upload and its parts.
func AbortMultipart(ctx context.Context, c Conn, key, uploadID string) error {
	cl, err := open(c)
	if err != nil {
		return err
	}
	err = minio.Core{Client: cl}.AbortMultipartUpload(ctx, c.Bucket, key, uploadID)
	if err != nil && minio.ToErrorResponse(err).Code != "NoSuchUpload" {
		return Explain(err, c.Bucket)
	}
	return nil
}

// ObjectInfo is what Stat reports.
type ObjectInfo struct {
	Key          string
	Size         int64
	ETag         string
	ContentType  string
	LastModified time.Time
}

// Stat reads an object's metadata, or ErrNoSuchKey.
func Stat(ctx context.Context, c Conn, key string) (ObjectInfo, error) {
	cl, err := open(c)
	if err != nil {
		return ObjectInfo{}, err
	}
	oi, err := cl.StatObject(ctx, c.Bucket, key, minio.StatObjectOptions{})
	if err != nil {
		if r := minio.ToErrorResponse(err); r.Code == "NoSuchKey" || r.StatusCode == 404 {
			return ObjectInfo{}, ErrNoSuchKey
		}
		return ObjectInfo{}, Explain(err, c.Bucket)
	}
	return ObjectInfo{Key: oi.Key, Size: oi.Size, ETag: oi.ETag, ContentType: oi.ContentType, LastModified: oi.LastModified}, nil
}

// Get opens an object for reading.
func Get(ctx context.Context, c Conn, key string) (io.ReadCloser, error) {
	cl, err := open(c)
	if err != nil {
		return nil, err
	}
	rc, _, _, err := minio.Core{Client: cl}.GetObject(ctx, c.Bucket, key, minio.GetObjectOptions{})
	if err != nil {
		if r := minio.ToErrorResponse(err); r.Code == "NoSuchKey" {
			return nil, ErrNoSuchKey
		}
		return nil, Explain(err, c.Bucket)
	}
	return rc, nil
}

// Remove deletes objects one by one (a few at a time) and returns the keys
// that could not be deleted. Missing objects count as deleted. It avoids the
// multi-object DeleteObjects call, which some providers don't implement.
func Remove(ctx context.Context, c Conn, keys []string) map[string]error {
	failed := map[string]error{}
	if len(keys) == 0 {
		return failed
	}
	cl, err := open(c)
	if err != nil {
		for _, k := range keys {
			failed[k] = err
		}
		return failed
	}
	var mu sync.Mutex
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for _, k := range keys {
		wg.Add(1)
		sem <- struct{}{}
		go func(k string) {
			defer wg.Done()
			defer func() { <-sem }()
			err := cl.RemoveObject(ctx, c.Bucket, k, minio.RemoveObjectOptions{})
			if err != nil && minio.ToErrorResponse(err).Code != "NoSuchKey" {
				mu.Lock()
				failed[k] = Explain(err, c.Bucket)
				mu.Unlock()
			}
		}(k)
	}
	wg.Wait()
	return failed
}

// Walk lists every object in the bucket, calling fn for each until it returns
// false. Keys ending in "/" (folder markers) are included.
func Walk(ctx context.Context, c Conn, fn func(ObjectInfo) bool) error {
	cl, err := open(c)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	for obj := range cl.ListObjects(ctx, c.Bucket, minio.ListObjectsOptions{Recursive: true}) {
		if obj.Err != nil {
			return Explain(obj.Err, c.Bucket)
		}
		if !fn(ObjectInfo{Key: obj.Key, Size: obj.Size, ETag: obj.ETag, ContentType: obj.ContentType, LastModified: obj.LastModified}) {
			return nil
		}
	}
	return ctx.Err()
}

// Multipart limits shared by every S3-compatible provider.
const (
	MaxSinglePut = 5 << 30 // 5 GiB
	MaxObject    = 5 << 40 // 5 TiB
	MaxParts     = 10000
	minPart      = 5 << 20 // 5 MiB, except the last part
)

// PartSize picks a part size for an object of size bytes: at least min, a
// whole number of MiB, and small enough to need no more than MaxParts parts.
func PartSize(size, min int64) (partSize int64, parts int) {
	if min < minPart {
		min = minPart
	}
	ps := min
	if need := (size + MaxParts - 1) / MaxParts; need > ps {
		const mib = 1 << 20
		ps = (need + mib - 1) / mib * mib
	}
	n := (size + ps - 1) / ps
	if n == 0 {
		n = 1
	}
	return ps, int(n)
}

// ValidKey reports whether key is usable as an object name.
func ValidKey(key string) error {
	switch {
	case key == "":
		return errors.New("empty object key")
	case len(key) > 1024:
		return fmt.Errorf("the full path is %d bytes; S3 allows 1024", len(key))
	case strings.HasPrefix(key, "/"):
		return errors.New("object key starts with /")
	}
	return nil
}
