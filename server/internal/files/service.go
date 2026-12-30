package files

import (
	"archive/zip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/flexibuckets/flexibuckets/server/internal/audit"
	"github.com/flexibuckets/flexibuckets/server/internal/buckets"
	"github.com/flexibuckets/flexibuckets/server/internal/ids"
	"github.com/flexibuckets/flexibuckets/server/internal/s3x"
)

// ErrForbidden: the user can see the bucket but not do this.
var ErrForbidden = errors.New("files: your access to this bucket doesn't allow that")

// TooLargeError: the file is over the size the upload link allows.
type TooLargeError struct{ Max int64 }

func (e *TooLargeError) Error() string {
	return fmt.Sprintf("Files can be %d bytes at most through this link.", e.Max)
}

// IncompleteError: complete was called before every byte reached S3.
type IncompleteError struct {
	Missing []int // part numbers not uploaded yet; empty for a single PUT
}

func (e *IncompleteError) Error() string {
	if len(e.Missing) == 0 {
		return "The file has not been uploaded to the bucket yet."
	}
	return fmt.Sprintf("%d part(s) have not been uploaded yet.", len(e.Missing))
}

// Buckets is the access check, provided by the buckets package.
type Buckets interface {
	Conn(ctx context.Context, userID, id string, need buckets.Permission) (s3x.Conn, buckets.View, error)
}

// S3 is the object storage the service uses; tests swap in a fake.
type S3 interface {
	PresignPut(ctx context.Context, c s3x.Conn, key string, exp time.Duration) (string, error)
	PresignGet(ctx context.Context, c s3x.Conn, key string, exp time.Duration, filename string, inline bool) (string, error)
	CreateMultipart(ctx context.Context, c s3x.Conn, key, contentType string) (string, error)
	PresignPart(ctx context.Context, c s3x.Conn, key, uploadID string, part int, exp time.Duration) (string, error)
	ListParts(ctx context.Context, c s3x.Conn, key, uploadID string) ([]s3x.Part, error)
	CompleteMultipart(ctx context.Context, c s3x.Conn, key, uploadID string, parts []s3x.Part) error
	AbortMultipart(ctx context.Context, c s3x.Conn, key, uploadID string) error
	Stat(ctx context.Context, c s3x.Conn, key string) (s3x.ObjectInfo, error)
	Get(ctx context.Context, c s3x.Conn, key string) (io.ReadCloser, error)
	Remove(ctx context.Context, c s3x.Conn, keys []string) map[string]error
	Walk(ctx context.Context, c s3x.Conn, fn func(s3x.ObjectInfo) bool) error
}

type liveS3 struct{}

func (liveS3) PresignPut(ctx context.Context, c s3x.Conn, key string, exp time.Duration) (string, error) {
	return s3x.PresignPut(ctx, c, key, exp)
}
func (liveS3) PresignGet(ctx context.Context, c s3x.Conn, key string, exp time.Duration, fn string, inline bool) (string, error) {
	return s3x.PresignGet(ctx, c, key, exp, fn, inline)
}
func (liveS3) CreateMultipart(ctx context.Context, c s3x.Conn, key, ct string) (string, error) {
	return s3x.CreateMultipart(ctx, c, key, ct)
}
func (liveS3) PresignPart(ctx context.Context, c s3x.Conn, key, id string, part int, exp time.Duration) (string, error) {
	return s3x.PresignPart(ctx, c, key, id, part, exp)
}
func (liveS3) ListParts(ctx context.Context, c s3x.Conn, key, id string) ([]s3x.Part, error) {
	return s3x.ListParts(ctx, c, key, id)
}
func (liveS3) CompleteMultipart(ctx context.Context, c s3x.Conn, key, id string, parts []s3x.Part) error {
	return s3x.CompleteMultipart(ctx, c, key, id, parts)
}
func (liveS3) AbortMultipart(ctx context.Context, c s3x.Conn, key, id string) error {
	return s3x.AbortMultipart(ctx, c, key, id)
}
func (liveS3) Stat(ctx context.Context, c s3x.Conn, key string) (s3x.ObjectInfo, error) {
	return s3x.Stat(ctx, c, key)
}
func (liveS3) Get(ctx context.Context, c s3x.Conn, key string) (io.ReadCloser, error) {
	return s3x.Get(ctx, c, key)
}
func (liveS3) Remove(ctx context.Context, c s3x.Conn, keys []string) map[string]error {
	return s3x.Remove(ctx, c, keys)
}
func (liveS3) Walk(ctx context.Context, c s3x.Conn, fn func(s3x.ObjectInfo) bool) error {
	return s3x.Walk(ctx, c, fn)
}

// LiveS3 talks to real providers.
func LiveS3() S3 { return liveS3{} }

type Options struct {
	S3     S3
	Audit  audit.Logger
	Logger *slog.Logger
	Now    func() time.Time

	// Files larger than MultipartThreshold upload in parts of at least
	// MinPartSize, so they can resume after a failure.
	MultipartThreshold int64
	MinPartSize        int64
	URLExpiry          time.Duration // presigned URLs
	SingleTTL          time.Duration // how long a single-PUT upload may take
	MultipartTTL       time.Duration // how long a multipart upload can be resumed
	ImportLimit        int           // objects listed per import call

	// PublicURL is where the web UI is served, for building share links.
	PublicURL string
	// PublicURLFn, if set, is used instead of PublicURL.
	PublicURLFn func() string
	// TrashRetention is how long deleted items wait in the trash before
	// their objects are deleted. 0 means 30 days; negative turns the trash
	// off, so deletes are final.
	TrashRetention time.Duration
}

type Service struct {
	store   Store
	buckets Buckets
	s3      S3
	audit   audit.Logger
	log     *slog.Logger
	now     func() time.Time
	o       Options
}

func NewService(store Store, b Buckets, o Options) *Service {
	if o.S3 == nil {
		o.S3 = LiveS3()
	}
	if o.Audit == nil {
		o.Audit = audit.Nop{}
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.MultipartThreshold == 0 {
		o.MultipartThreshold = 32 << 20
	}
	if o.MinPartSize == 0 {
		o.MinPartSize = 16 << 20
	}
	if o.URLExpiry == 0 {
		o.URLExpiry = time.Hour
	}
	if o.SingleTTL == 0 {
		o.SingleTTL = 24 * time.Hour
	}
	if o.MultipartTTL == 0 {
		o.MultipartTTL = 7 * 24 * time.Hour
	}
	if o.TrashRetention == 0 {
		o.TrashRetention = 30 * 24 * time.Hour
	}
	if o.ImportLimit == 0 {
		o.ImportLimit = 100_000
	}
	return &Service{store: store, buckets: b, s3: o.S3, audit: o.Audit, log: o.Logger, now: o.Now, o: o}
}

type Actor = buckets.Actor

// ---- names ----

// CleanName checks a file or folder name. Names are single path segments:
// the object key is built from the folder names and the file name.
func CleanName(in string) (string, error) {
	s := strings.TrimSpace(in)
	switch {
	case s == "":
		return "", &ValidationError{Msg: "Enter a name."}
	case !utf8.ValidString(s):
		return "", &ValidationError{Msg: "The name is not valid text."}
	case len(s) > 255:
		return "", &ValidationError{Msg: "The name is too long (255 bytes at most)."}
	case s == "." || s == "..":
		return "", &ValidationError{Msg: "That name is reserved."}
	case strings.Contains(s, "/"):
		return "", &ValidationError{Msg: "Names can't contain /."}
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return "", &ValidationError{Msg: "Names can't contain control characters."}
		}
	}
	return s, nil
}

var knownTypes = map[string]string{
	".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png", ".gif": "image/gif", ".webp": "image/webp",
	".svg": "image/svg+xml", ".heic": "image/heic", ".avif": "image/avif", ".pdf": "application/pdf",
	".doc": "application/msword", ".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".xls": "application/vnd.ms-excel", ".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	".ppt": "application/vnd.ms-powerpoint", ".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	".txt": "text/plain", ".md": "text/markdown", ".csv": "text/csv", ".json": "application/json", ".xml": "application/xml",
	".html": "text/html", ".css": "text/css", ".js": "application/javascript", ".ts": "application/typescript",
	".mp4": "video/mp4", ".mov": "video/quicktime", ".webm": "video/webm", ".avi": "video/x-msvideo", ".mkv": "video/x-matroska",
	".mp3": "audio/mpeg", ".wav": "audio/wav", ".flac": "audio/flac", ".m4a": "audio/mp4", ".ogg": "audio/ogg",
	".zip": "application/zip", ".rar": "application/vnd.rar", ".7z": "application/x-7z-compressed",
	".tar": "application/x-tar", ".gz": "application/gzip",
}

// GuessType picks a MIME type from the file extension. It uses a fixed table
// first because mime.TypeByExtension depends on the host (the registry on
// Windows, mime.types elsewhere).
func GuessType(name string) string {
	ext := strings.ToLower(path.Ext(name))
	if t, ok := knownTypes[ext]; ok {
		return t
	}
	if t := mime.TypeByExtension(ext); t != "" {
		return t
	}
	return "application/octet-stream"
}

func cleanType(t, name string) (string, error) {
	t = strings.TrimSpace(t)
	if t == "" {
		return GuessType(name), nil
	}
	if len(t) > 255 {
		return "", &ValidationError{Msg: "The content type is too long."}
	}
	if _, _, err := mime.ParseMediaType(t); err != nil || !strings.Contains(t, "/") {
		return "", &ValidationError{Msg: "The content type is not valid, e.g. image/png."}
	}
	return t, nil
}

// ---- access ----

// file loads a file and checks the user can reach its bucket with need.
func (s *Service) file(ctx context.Context, userID, id string, need buckets.Permission) (File, s3x.Conn, buckets.View, error) {
	f, err := s.store.GetFile(ctx, id)
	if err != nil {
		return File{}, s3x.Conn{}, buckets.View{}, err
	}
	c, v, err := s.conn(ctx, userID, f.BucketID, need)
	return f, c, v, err
}

func (s *Service) folder(ctx context.Context, userID, id string, need buckets.Permission) (Folder, s3x.Conn, buckets.View, error) {
	f, err := s.store.GetFolder(ctx, id)
	if err != nil {
		return Folder{}, s3x.Conn{}, buckets.View{}, err
	}
	c, v, err := s.conn(ctx, userID, f.BucketID, need)
	return f, c, v, err
}

// conn maps the buckets package's errors to this package's, so ids of
// buckets the user can't see come back as not found.
func (s *Service) conn(ctx context.Context, userID, bucketID string, need buckets.Permission) (s3x.Conn, buckets.View, error) {
	c, v, err := s.buckets.Conn(ctx, userID, bucketID, need)
	switch {
	case errors.Is(err, buckets.ErrNotFound):
		return c, v, ErrNotFound
	case errors.Is(err, buckets.ErrForbidden):
		return c, v, ErrForbidden
	}
	return c, v, err
}

func (s *Service) entry(act Actor, v buckets.View, action, kind, id, name string, details map[string]any) audit.Entry {
	if details == nil {
		details = map[string]any{}
	}
	details["bucketId"] = v.ID
	e := audit.Entry{UserID: act.UserID, Action: action, ResourceType: kind, ResourceID: id, ResourceName: name,
		Details: details, IP: act.IP, UserAgent: act.UserAgent}
	if v.Team != nil {
		e.TeamID = v.Team.ID
	}
	return e
}

// ---- listing ----

type Listing struct {
	Bucket  BucketRef `json:"bucket"`
	Folder  *Folder   `json:"folder"` // nil at the bucket root
	Path    []Crumb   `json:"path"`
	Folders []Folder  `json:"folders"`
	Files   []File    `json:"files"`
	// Next is the cursor for the next page of files, empty on the last page.
	Next string `json:"next"`
}

type BucketRef struct {
	ID     string         `json:"id"`
	Name   string         `json:"name"`
	Access buckets.Access `json:"access"`
}

func ref(v buckets.View) BucketRef { return BucketRef{ID: v.ID, Name: v.Name, Access: v.Access} }

const (
	defaultPage = 500
	maxPage     = 2000
)

// List returns one folder's contents (folderID nil = bucket root). Folders
// come with the first page only; files are paged by name.
func (s *Service) List(ctx context.Context, userID, bucketID string, folderID *string, cursor string, limit int) (Listing, error) {
	_, v, err := s.conn(ctx, userID, bucketID, buckets.ReadOnly)
	if err != nil {
		return Listing{}, err
	}
	out := Listing{Bucket: ref(v), Path: []Crumb{}, Folders: []Folder{}}
	if folderID != nil {
		f, err := s.store.GetFolder(ctx, *folderID)
		if err != nil || f.BucketID != bucketID {
			return Listing{}, ErrNotFound
		}
		out.Folder = &f
		if out.Path, err = s.store.Path(ctx, f.ID); err != nil {
			return Listing{}, err
		}
	}
	p, err := decodeCursor(cursor)
	if err != nil {
		return Listing{}, err
	}
	if limit <= 0 {
		limit = defaultPage
	}
	p.Limit = min(limit, maxPage) + 1
	if p.AfterID == "" {
		if out.Folders, err = s.store.ListFolders(ctx, bucketID, folderID); err != nil {
			return Listing{}, err
		}
	}
	files, err := s.store.ListFiles(ctx, bucketID, folderID, p)
	if err != nil {
		return Listing{}, err
	}
	if len(files) == p.Limit {
		files = files[:len(files)-1]
		last := files[len(files)-1]
		out.Next = encodeCursor(last.Name, last.ID)
	}
	out.Files = files
	return out, nil
}

func encodeCursor(name, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(name + "\x00" + id))
}

func decodeCursor(c string) (Page, error) {
	if c == "" {
		return Page{}, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(c)
	name, id, ok := strings.Cut(string(b), "\x00")
	if err != nil || !ok || id == "" {
		return Page{}, &ValidationError{Msg: "The page cursor is not valid."}
	}
	return Page{AfterName: name, AfterID: id}, nil
}

type SearchResult struct {
	Bucket  BucketRef `json:"bucket"`
	Folders []Folder  `json:"folders"`
	Files   []File    `json:"files"`
}

func (s *Service) Search(ctx context.Context, userID, bucketID, q string) (SearchResult, error) {
	_, v, err := s.conn(ctx, userID, bucketID, buckets.ReadOnly)
	if err != nil {
		return SearchResult{}, err
	}
	q = strings.TrimSpace(q)
	if q == "" || len(q) > 255 {
		return SearchResult{}, &ValidationError{Msg: "Enter something to search for."}
	}
	folders, files, err := s.store.Search(ctx, bucketID, q, 200)
	if err != nil {
		return SearchResult{}, err
	}
	return SearchResult{Bucket: ref(v), Folders: folders, Files: files}, nil
}

type FileDetail struct {
	File
	Path   []Crumb   `json:"path"` // folders above the file
	Bucket BucketRef `json:"bucket"`
}

func (s *Service) GetFile(ctx context.Context, userID, id string) (FileDetail, error) {
	f, _, v, err := s.file(ctx, userID, id, buckets.ReadOnly)
	if err != nil {
		return FileDetail{}, err
	}
	d := FileDetail{File: f, Path: []Crumb{}, Bucket: ref(v)}
	if f.FolderID != nil {
		if d.Path, err = s.store.Path(ctx, *f.FolderID); err != nil {
			return FileDetail{}, err
		}
	}
	return d, nil
}

type FolderDetail struct {
	Folder
	Path   []Crumb   `json:"path"` // root → this folder
	Bucket BucketRef `json:"bucket"`
}

func (s *Service) GetFolder(ctx context.Context, userID, id string) (FolderDetail, error) {
	f, _, v, err := s.folder(ctx, userID, id, buckets.ReadOnly)
	if err != nil {
		return FolderDetail{}, err
	}
	p, err := s.store.Path(ctx, id)
	if err != nil {
		return FolderDetail{}, err
	}
	return FolderDetail{Folder: f, Path: p, Bucket: ref(v)}, nil
}

// ---- downloads ----

type Download struct {
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expiresAt"`
	Name      string    `json:"name"`
}

func (s *Service) DownloadURL(ctx context.Context, act Actor, id string, inline bool) (Download, error) {
	return s.signedFileURL(ctx, act, id, inline, "FILE_DOWNLOAD")
}

// PreviewURL records a read without counting it as an explicit download.
func (s *Service) PreviewURL(ctx context.Context, act Actor, id string) (Download, error) {
	return s.signedFileURL(ctx, act, id, true, "FILE_PREVIEW")
}

func (s *Service) signedFileURL(ctx context.Context, act Actor, id string, inline bool, action string) (Download, error) {
	f, c, v, err := s.file(ctx, act.UserID, id, buckets.ReadOnly)
	if err != nil {
		return Download{}, err
	}
	u, err := s.s3.PresignGet(ctx, c, f.Key, s.o.URLExpiry, f.Name, inline)
	if err != nil {
		return Download{}, err
	}
	s.audit.Log(ctx, s.entry(act, v, action, "file", f.ID, f.Name, map[string]any{"size": f.Size}))
	return Download{URL: u, ExpiresAt: s.now().Add(s.o.URLExpiry).UTC(), Name: f.Name}, nil
}

// ZipEntryPath makes a stored path safe to extract: no absolute paths and no
// "." or ".." segments (imported object keys can contain anything).
func ZipEntryPath(p string) string {
	segs := strings.Split(p, "/")
	out := segs[:0]
	for _, s := range segs {
		switch s {
		case "":
			continue
		case ".", "..":
			s = "_"
		}
		out = append(out, strings.ReplaceAll(s, `\`, "_"))
	}
	return strings.Join(out, "/")
}

// WriteZip streams a folder and everything under it as a zip. start is
// called once the checks pass, with the zip's file name, and returns where to
// write; errors after that are reported inside the zip as ERRORS.txt.
func (s *Service) WriteZip(ctx context.Context, act Actor, folderID string, start func(name string) io.Writer) error {
	f, c, v, err := s.folder(ctx, act.UserID, folderID, buckets.ReadOnly)
	if err != nil {
		return err
	}
	files, err := s.store.TreeFiles(ctx, folderID)
	if err != nil {
		return err
	}
	s.audit.Log(ctx, s.entry(act, v, "FILE_DOWNLOAD", "folder", f.ID, f.Name, map[string]any{"files": len(files), "zip": true}))
	return s.writeZip(ctx, c, f, files, start)
}

func (s *Service) writeZip(ctx context.Context, c s3x.Conn, f Folder, files []TreeFile, start func(name string) io.Writer) error {
	root := ZipEntryPath(f.Name)
	if root == "" {
		root = "folder"
	}
	zw := zip.NewWriter(start(root + ".zip"))
	var failed []string
	for _, tf := range files {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := s.zipOne(ctx, zw, c, tf, root+"/"+ZipEntryPath(tf.Path)); err != nil {
			s.log.Warn("zip: skipping file", "file", tf.ID, "err", err)
			failed = append(failed, tf.Path+": "+err.Error())
		}
	}
	if len(failed) > 0 {
		if w, err := zw.Create(root + "/ERRORS.txt"); err == nil {
			_, _ = io.WriteString(w, "These files could not be read from the bucket:\n\n"+strings.Join(failed, "\n")+"\n")
		}
	}
	return zw.Close()
}

func (s *Service) zipOne(ctx context.Context, zw *zip.Writer, c s3x.Conn, tf TreeFile, name string) error {
	rc, err := s.s3.Get(ctx, c, tf.Key)
	if err != nil {
		return err
	}
	defer rc.Close()
	// Store, don't deflate: most large files (photos, video, archives) are
	// already compressed, and storing keeps the server's CPU idle.
	w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store, Modified: s.now()})
	if err != nil {
		return err
	}
	_, err = io.Copy(w, rc)
	return err
}

// ---- edits ----

// OptionalID is a JSON field that can be absent, null or a string.
type OptionalID struct {
	Set   bool
	Value *string
}

func (o *OptionalID) UnmarshalJSON(b []byte) error {
	o.Set = true
	if string(b) == "null" {
		o.Value = nil
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	o.Value = &s
	return nil
}

func (o OptionalID) ptr() **string {
	if !o.Set {
		return nil
	}
	v := o.Value
	return &v
}

type FilePatch struct {
	Name     *string    `json:"name"`
	FolderID OptionalID `json:"folderId"`
}

func (s *Service) UpdateFile(ctx context.Context, act Actor, id string, p FilePatch) (File, error) {
	if p.Name == nil && !p.FolderID.Set {
		return File{}, &ValidationError{Msg: "Nothing to change."}
	}
	if p.Name != nil {
		n, err := CleanName(*p.Name)
		if err != nil {
			return File{}, err
		}
		p.Name = &n
	}
	before, _, v, err := s.file(ctx, act.UserID, id, buckets.ReadWrite)
	if err != nil {
		return File{}, err
	}
	after, err := s.store.UpdateFile(ctx, id, p.Name, p.FolderID.ptr())
	if err != nil {
		return File{}, err
	}
	if after.Name != before.Name {
		s.audit.Log(ctx, s.entry(act, v, "FILE_RENAME", "file", id, after.Name, map[string]any{"from": before.Name}))
	}
	if !sameID(after.FolderID, before.FolderID) {
		s.audit.Log(ctx, s.entry(act, v, "FILE_MOVE", "file", id, after.Name, map[string]any{"from": before.FolderID, "to": after.FolderID}))
	}
	return after, nil
}

// canDelete: full access, or read-write on a file the user uploaded.
func canDelete(v buckets.View, userID, ownerID string) bool {
	return v.Access.Permission == buckets.FullAccess || (v.Access.Permission == buckets.ReadWrite && userID == ownerID)
}

// ---- folders ----

func (s *Service) CreateFolder(ctx context.Context, act Actor, bucketID string, parentID *string, name string) (Folder, error) {
	n, err := CleanName(name)
	if err != nil {
		return Folder{}, err
	}
	_, v, err := s.conn(ctx, act.UserID, bucketID, buckets.ReadWrite)
	if err != nil {
		return Folder{}, err
	}
	f, err := s.store.CreateFolder(ctx, Folder{BucketID: bucketID, ParentID: parentID, Name: n, UserID: act.UserID})
	if err != nil {
		return Folder{}, err
	}
	s.audit.Log(ctx, s.entry(act, v, "FOLDER_CREATE", "folder", f.ID, f.Name, nil))
	return f, nil
}

// EnsureFolder finds or creates every folder on path ("a/b/c") under parentID.
func (s *Service) EnsureFolder(ctx context.Context, act Actor, bucketID string, parentID *string, p string) (Folder, int, error) {
	var names []string
	for _, seg := range strings.Split(p, "/") {
		if strings.TrimSpace(seg) == "" {
			continue
		}
		n, err := CleanName(seg)
		if err != nil {
			return Folder{}, 0, err
		}
		names = append(names, n)
	}
	if len(names) == 0 {
		return Folder{}, 0, &ValidationError{Msg: "Enter a folder path, e.g. Photos/2026."}
	}
	if len(names) > 64 {
		return Folder{}, 0, &ValidationError{Msg: "That path is too deep (64 folders at most)."}
	}
	_, v, err := s.conn(ctx, act.UserID, bucketID, buckets.ReadWrite)
	if err != nil {
		return Folder{}, 0, err
	}
	f, created, err := s.store.EnsurePath(ctx, bucketID, act.UserID, parentID, names)
	if err != nil {
		return Folder{}, 0, err
	}
	if created > 0 {
		s.audit.Log(ctx, s.entry(act, v, "FOLDER_CREATE", "folder", f.ID, f.Name, map[string]any{"path": strings.Join(names, "/"), "created": created}))
	}
	return f, created, nil
}

type FolderPatch struct {
	Name     *string    `json:"name"`
	ParentID OptionalID `json:"parentId"`
}

func (s *Service) UpdateFolder(ctx context.Context, act Actor, id string, p FolderPatch) (Folder, error) {
	if p.Name == nil && !p.ParentID.Set {
		return Folder{}, &ValidationError{Msg: "Nothing to change."}
	}
	if p.Name != nil {
		n, err := CleanName(*p.Name)
		if err != nil {
			return Folder{}, err
		}
		p.Name = &n
	}
	before, _, v, err := s.folder(ctx, act.UserID, id, buckets.ReadWrite)
	if err != nil {
		return Folder{}, err
	}
	after, err := s.store.UpdateFolder(ctx, id, p.Name, p.ParentID.ptr())
	if err != nil {
		return Folder{}, err
	}
	if after.Name != before.Name {
		s.audit.Log(ctx, s.entry(act, v, "FOLDER_RENAME", "folder", id, after.Name, map[string]any{"from": before.Name}))
	}
	if !sameID(after.ParentID, before.ParentID) {
		s.audit.Log(ctx, s.entry(act, v, "FOLDER_MOVE", "folder", id, after.Name, map[string]any{"from": before.ParentID, "to": after.ParentID}))
	}
	return after, nil
}

// ---- import ----

type ImportReport struct {
	ImportResult
	Truncated bool `json:"truncated"` // more objects remain; run it again
}

// Import records objects already in the bucket that FlexiBuckets doesn't
// know about, creating folders from their key prefixes. Each call imports up
// to ImportLimit unknown objects. Repeating the scan skips completed work.
func (s *Service) Import(ctx context.Context, act Actor, bucketID string) (ImportReport, error) {
	c, v, err := s.conn(ctx, act.UserID, bucketID, buckets.FullAccess)
	if err != nil {
		return ImportReport{}, err
	}
	known, err := s.store.KnownKeys(ctx, bucketID)
	if err != nil {
		return ImportReport{}, err
	}
	var objs, seen []ImportObject
	var rep ImportReport
	lctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	err = s.s3.Walk(lctx, c, func(o s3x.ObjectInfo) bool {
		if strings.HasSuffix(o.Key, "/") {
			// Match the path normalization used when creating folders.
			o.Key = strings.Join(splitKey(o.Key), "/") + "/"
			if o.Key == "/" {
				return true
			}
		}
		if known[o.Key] {
			rep.Skipped++
			if !strings.HasSuffix(o.Key, "/") && !o.LastModified.IsZero() {
				seen = append(seen, ImportObject{Key: o.Key, Modified: o.LastModified})
			}
			return true
		}
		if len(objs) >= s.o.ImportLimit {
			rep.Truncated = true
			return false
		}
		objs = append(objs, ImportObject{Key: o.Key, Size: o.Size, Type: GuessType(o.Key), Modified: o.LastModified})
		return true
	})
	if errors.Is(err, context.DeadlineExceeded) {
		rep.Truncated, err = true, nil
	}
	if err != nil {
		return ImportReport{}, err
	}
	res, err := s.store.Import(ctx, bucketID, act.UserID, objs, seen)
	if err != nil {
		return ImportReport{}, err
	}
	res.Skipped += rep.Skipped
	rep.ImportResult = res
	s.audit.Log(ctx, s.entry(act, v, "BUCKET_IMPORT_OBJECTS", "bucket", bucketID, v.Name, map[string]any{
		"files": res.Files, "folders": res.Folders, "bytes": res.Bytes, "retimed": res.Retimed, "truncated": rep.Truncated}))
	return rep, nil
}

// ---- uploads ----

type UploadInput struct {
	FolderID   *string  `json:"folderId"`
	Name       string   `json:"name"`
	Size       int64    `json:"size"`
	Type       string   `json:"type"`
	OnConflict Conflict `json:"onConflict"`
	UniqueKey  bool     `json:"-"` // device copies must not overwrite unindexed storage objects

	single bool // v1 clients: always one presigned PUT
}

type PartURL struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
}

type Upload struct {
	ID        string  `json:"id"`
	FileID    string  `json:"fileId"`
	BucketID  string  `json:"bucketId"`
	FolderID  *string `json:"folderId"`
	Name      string  `json:"name"`
	Key       string  `json:"key"`
	Size      int64   `json:"size"`
	Type      string  `json:"type"`
	Replace   bool    `json:"replace"`
	Mode      string  `json:"mode"` // "single" or "multipart"
	PartSize  int64   `json:"partSize,omitempty"`
	PartCount int     `json:"partCount,omitempty"`
	// URL is the PUT URL of a single upload.
	URL string `json:"url,omitempty"`
	// Parts are PUT URLs for parts of a multipart upload (the first 100
	// when starting; ask for more with sign).
	Parts []PartURL `json:"parts,omitempty"`
	// Uploaded lists the parts S3 already has, for resuming.
	Uploaded     []s3x.Part `json:"uploaded,omitempty"`
	URLExpiresAt time.Time  `json:"urlExpiresAt"`
	ExpiresAt    time.Time  `json:"expiresAt"`
}

const firstParts = 100

func (s *Service) view(ss Session) Upload {
	u := Upload{ID: ss.ID, FileID: ss.FileID, BucketID: ss.BucketID, FolderID: ss.FolderID, Name: ss.Name, Key: ss.Key,
		Size: ss.Size, Type: ss.ContentType, Replace: ss.Replace, Mode: "single",
		URLExpiresAt: s.now().Add(s.o.URLExpiry).UTC(), ExpiresAt: ss.ExpiresAt.UTC()}
	if ss.MultipartID != "" {
		u.Mode, u.PartSize = "multipart", ss.PartSize
		u.PartCount = partCount(ss.Size, ss.PartSize)
	}
	return u
}

func partCount(size, partSize int64) int {
	if partSize <= 0 {
		return 1
	}
	n := (size + partSize - 1) / partSize
	return int(max(n, 1))
}

// StartUpload reserves the name and object key and returns presigned URLs.
// The bytes go straight from the client to the bucket.
func (s *Service) StartUpload(ctx context.Context, act Actor, bucketID string, in UploadInput) (Upload, error) {
	name, err := CleanName(in.Name)
	if err != nil {
		return Upload{}, err
	}
	ct, err := cleanType(in.Type, name)
	if err != nil {
		return Upload{}, err
	}
	switch {
	case in.Size < 0:
		return Upload{}, &ValidationError{Msg: "Size must be 0 or more."}
	case in.Size > s3x.MaxObject:
		return Upload{}, &ValidationError{Msg: "Files can be 5 TiB at most."}
	}
	if in.OnConflict == "" {
		in.OnConflict = ConflictRename
	}
	if in.OnConflict != ConflictRename && in.OnConflict != ConflictFail && in.OnConflict != ConflictReplace {
		return Upload{}, &ValidationError{Msg: `onConflict must be "rename", "fail" or "replace".`}
	}
	c, v, err := s.conn(ctx, act.UserID, bucketID, buckets.ReadWrite)
	if err != nil {
		return Upload{}, err
	}
	return s.startUpload(ctx, act, c, v, bucketID, name, ct, in, "")
}

// startUpload reserves the upload for a checked name and type, as act, in
// a bucket act can write to. linkID ties it to a public upload link.
func (s *Service) startUpload(ctx context.Context, act Actor, c s3x.Conn, v buckets.View, bucketID, name, ct string,
	in UploadInput, linkID string) (Upload, error) {
	multipart := in.Size > s.o.MultipartThreshold && !in.single
	if !multipart && in.Size > s3x.MaxSinglePut {
		return Upload{}, &ValidationError{Msg: "Files over 5 GiB must be uploaded in parts."}
	}
	now := s.now().UTC()
	ss := Session{ID: ids.New(), UserID: act.UserID, BucketID: bucketID, FolderID: in.FolderID, FileID: ids.New(), UniqueKey: in.UniqueKey,
		Name: name, ContentType: ct, Size: in.Size, CreatedAt: now, ExpiresAt: now.Add(s.o.SingleTTL), LinkID: linkID}
	if multipart {
		ss.PartSize, _ = s3x.PartSize(in.Size, s.o.MinPartSize)
		ss.ExpiresAt = now.Add(s.o.MultipartTTL)
	}
	ss, err := s.store.ReserveUpload(ctx, ss, in.OnConflict)
	if err != nil {
		return Upload{}, err
	}
	if ss.Replace {
		// Overwriting may change who can delete it; the same rule applies.
		f, err := s.store.GetFile(ctx, ss.FileID)
		if err == nil {
			if !canDelete(v, act.UserID, f.UserID) {
				_ = s.store.DeleteSession(ctx, ss.ID)
				return Upload{}, ErrForbidden
			}
		}
	}
	if multipart {
		id, err := s.s3.CreateMultipart(ctx, c, ss.Key, ct)
		if err == nil {
			ss.MultipartID = id
			err = s.store.SetMultipart(ctx, ss.ID, id)
		}
		if err != nil {
			_ = s.store.DeleteSession(ctx, ss.ID)
			return Upload{}, err
		}
	}
	u := s.view(ss)
	if err := s.sign(ctx, c, ss, &u, nil); err != nil {
		return Upload{}, err
	}
	return u, nil
}

// sign fills in fresh URLs: the PUT URL of a single upload, or the given
// parts (default: the first 100) of a multipart one.
func (s *Service) sign(ctx context.Context, c s3x.Conn, ss Session, u *Upload, parts []int) error {
	if ss.MultipartID == "" {
		url, err := s.s3.PresignPut(ctx, c, ss.Key, s.o.URLExpiry)
		u.URL = url
		return err
	}
	if len(parts) == 0 {
		for i := 1; i <= min(u.PartCount, firstParts); i++ {
			parts = append(parts, i)
		}
	}
	u.Parts = make([]PartURL, 0, len(parts))
	for _, n := range parts {
		if n < 1 || n > u.PartCount {
			return &ValidationError{Msg: fmt.Sprintf("Part %d is out of range (1–%d).", n, u.PartCount)}
		}
		url, err := s.s3.PresignPart(ctx, c, ss.Key, ss.MultipartID, n, s.o.URLExpiry)
		if err != nil {
			return err
		}
		u.Parts = append(u.Parts, PartURL{Number: n, URL: url})
	}
	return nil
}

// session loads the user's own upload session and its bucket connection.
func (s *Service) session(ctx context.Context, userID, id string) (Session, s3x.Conn, buckets.View, error) {
	ss, err := s.store.GetSession(ctx, id)
	if err != nil || ss.UserID != userID {
		return Session{}, s3x.Conn{}, buckets.View{}, ErrNotFound
	}
	if s.now().After(ss.ExpiresAt) {
		return Session{}, s3x.Conn{}, buckets.View{}, ErrNotFound
	}
	c, v, err := s.conn(ctx, userID, ss.BucketID, buckets.ReadWrite)
	return ss, c, v, err
}

// SignParts returns fresh URLs, e.g. after they expire or for later parts.
func (s *Service) SignParts(ctx context.Context, act Actor, id string, parts []int) (Upload, error) {
	if len(parts) > 500 {
		return Upload{}, &ValidationError{Msg: "Ask for 500 parts at most per call."}
	}
	ss, c, _, err := s.session(ctx, act.UserID, id)
	if err != nil {
		return Upload{}, err
	}
	u := s.view(ss)
	return u, s.sign(ctx, c, ss, &u, parts)
}

// UploadStatus reports which parts S3 already has, so a client can resume.
func (s *Service) UploadStatus(ctx context.Context, act Actor, id string) (Upload, error) {
	ss, c, _, err := s.session(ctx, act.UserID, id)
	if err != nil {
		return Upload{}, err
	}
	u := s.view(ss)
	if ss.MultipartID != "" {
		if u.Uploaded, err = s.s3.ListParts(ctx, c, ss.Key, ss.MultipartID); err != nil {
			return Upload{}, err
		}
		if u.Uploaded == nil {
			u.Uploaded = []s3x.Part{}
		}
	}
	return u, nil
}

// UploadInfo returns the reserved path without signing URLs or contacting S3.
// Device requests use it to recheck the current write policy before each step.
func (s *Service) UploadInfo(ctx context.Context, userID, id string) (Upload, error) {
	ss, _, _, err := s.session(ctx, userID, id)
	if err != nil || ss.LinkID != "" {
		return Upload{}, ErrNotFound
	}
	return s.view(ss), nil
}

// CompleteUpload confirms the object is in the bucket and records the file.
func (s *Service) CompleteUpload(ctx context.Context, act Actor, id string) (File, error) {
	ss, c, v, err := s.session(ctx, act.UserID, id)
	if err != nil {
		return File{}, err
	}
	if ss.LinkID != "" {
		return File{}, ErrNotFound // finished through the link
	}
	return s.complete(ctx, act, c, v, ss, 0, "FILE_UPLOAD")
}

// complete finishes a session: the object must be in the bucket and, with
// maxSize > 0, no larger than that (else it is deleted).
func (s *Service) complete(ctx context.Context, act Actor, c s3x.Conn, v buckets.View, ss Session, maxSize int64, action string) (File, error) {
	if ss.MultipartID != "" {
		parts, err := s.s3.ListParts(ctx, c, ss.Key, ss.MultipartID)
		if err != nil {
			return File{}, err
		}
		want := partCount(ss.Size, ss.PartSize)
		have := map[int]s3x.Part{}
		for _, p := range parts {
			have[p.Number] = p
		}
		var missing []int
		ordered := make([]s3x.Part, 0, want)
		for n := 1; n <= want; n++ {
			p, ok := have[n]
			if !ok {
				missing = append(missing, n)
				continue
			}
			ordered = append(ordered, p)
		}
		if len(missing) > 0 {
			return File{}, &IncompleteError{Missing: missing}
		}
		if err := s.s3.CompleteMultipart(ctx, c, ss.Key, ss.MultipartID, ordered); err != nil {
			return File{}, err
		}
	}
	info, err := s.s3.Stat(ctx, c, ss.Key)
	if errors.Is(err, s3x.ErrNoSuchKey) {
		return File{}, &IncompleteError{}
	}
	if err != nil {
		return File{}, err
	}
	// The presigned PUT doesn't pin the length; record what actually arrived.
	if maxSize > 0 && info.Size > maxSize {
		s.s3.Remove(ctx, c, []string{ss.Key})
		_ = s.store.DeleteSession(ctx, ss.ID)
		return File{}, &TooLargeError{Max: maxSize}
	}
	f, err := s.store.CompleteUpload(ctx, ss.ID, info.Size)
	if err != nil {
		if errors.Is(err, ErrNotFound) && !ss.Replace {
			// The session went away meanwhile (its folder was deleted):
			// don't leave an object nobody knows about.
			s.s3.Remove(ctx, c, []string{ss.Key})
		}
		return File{}, err
	}
	f.ETag = info.ETag
	details := map[string]any{"size": f.Size, "key": f.Key, "replaced": ss.Replace, "multipart": ss.MultipartID != ""}
	if ss.LinkID != "" {
		details["uploadLinkId"] = ss.LinkID
	}
	s.audit.Log(ctx, s.entry(act, v, action, "file", f.ID, f.Name, details))
	return f, nil
}

// AbortUpload cancels an upload and discards any uploaded parts.
func (s *Service) AbortUpload(ctx context.Context, act Actor, id string) error {
	ss, c, _, err := s.session(ctx, act.UserID, id)
	if err != nil {
		return err
	}
	if ss.MultipartID != "" {
		if err := s.s3.AbortMultipart(ctx, c, ss.Key, ss.MultipartID); err != nil {
			return err
		}
	}
	return s.store.DeleteSession(ctx, ss.ID)
}

// Sweep drops expired upload sessions, aborting their multipart uploads so
// the provider stops storing (and billing) the parts.
func (s *Service) Sweep(ctx context.Context) (int, error) {
	list, err := s.store.ExpiredSessions(ctx, 200)
	if err != nil {
		return 0, err
	}
	for _, ss := range list {
		if ss.MultipartID != "" {
			if c, _, err := s.conn(ctx, ss.UserID, ss.BucketID, buckets.ReadOnly); err == nil {
				if err := s.s3.AbortMultipart(ctx, c, ss.Key, ss.MultipartID); err != nil {
					s.log.Warn("sweep: abort multipart", "session", ss.ID, "err", err)
				}
			}
		}
		if err := s.store.DeleteSession(ctx, ss.ID); err != nil {
			return 0, err
		}
	}
	return len(list), nil
}

// SweepLoop runs Sweep and PurgeExpired every interval until ctx ends.
func (s *Service) SweepLoop(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if n, err := s.Sweep(ctx); err != nil {
				s.log.Error("sweep uploads", "err", err)
			} else if n > 0 {
				s.log.Info("swept expired uploads", "count", n)
			}
			if n, err := s.PurgeExpired(ctx); err != nil {
				s.log.Error("purge trash", "err", err)
			} else if n > 0 {
				s.log.Info("purged trash", "items", n)
			}
		}
	}
}
