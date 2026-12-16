package files

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"time"

	"github.com/flexibuckets/flexibuckets/server/internal/audit"
	"github.com/flexibuckets/flexibuckets/server/internal/buckets"
)

// Share links work like Drive's "anyone with the link": one link per file or
// folder, optional expiry, view and download only. A folder link shows
// everything below the folder. Bytes still go straight from S3 to the
// visitor through presigned URLs, except zip downloads.

// ErrExpired: the link existed but its expiry has passed.
var ErrExpired = errors.New("files: this link has expired")

// tokenRe accepts v2 tokens and v1's (6 base36 chars, or nanoid's 21).
var tokenRe = regexp.MustCompile(`^[A-Za-z0-9_-]{4,64}$`)

const tokenAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"

// newToken returns 22 random characters, about 128 bits.
func newToken() string {
	b := make([]byte, 22)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = tokenAlphabet[int(b[i])%len(tokenAlphabet)]
	}
	return string(b)
}

// OptionalTime is a JSON field that can be absent, null (never expires) or
// an RFC 3339 time.
type OptionalTime struct {
	Set   bool
	Value *time.Time
}

func (o *OptionalTime) UnmarshalJSON(b []byte) error {
	o.Set = true
	if string(b) == "null" {
		o.Value = nil
		return nil
	}
	var t time.Time
	if err := json.Unmarshal(b, &t); err != nil {
		return err
	}
	o.Value = &t
	return nil
}

type ShareInput struct {
	// ExpiresAt: absent keeps the current expiry (none for a new link),
	// null removes it.
	ExpiresAt OptionalTime `json:"expiresAt"`
}

type Person struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ShareView is a link as its owner sees it.
type ShareView struct {
	Token     string     `json:"token"`
	URL       string     `json:"url"`
	Kind      string     `json:"kind"`
	ItemID    string     `json:"itemId"`
	Name      string     `json:"name"`
	BucketID  string     `json:"bucketId"`
	ExpiresAt *time.Time `json:"expiresAt"`
	Expired   bool       `json:"expired"`
	SharedBy  Person     `json:"sharedBy"`
	// DownloadedBytes is a running total of downloads through the link
	// (file links only, as in v1).
	DownloadedBytes int64     `json:"downloadedBytes"`
	CreatedAt       time.Time `json:"createdAt"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

// ShareURL is the page a link opens. The web UI serves it; v1's
// /shared/<token> and /shared/folder/<token> pages lead there too.
func (s *Service) ShareURL(token string) string { return s.siteURL() + "/s/" + token }

func (s *Service) siteURL() string {
	if s.o.PublicURLFn != nil {
		return s.o.PublicURLFn()
	}
	return s.o.PublicURL
}

func (s *Service) shareView(r ShareRow) ShareView {
	v := ShareView{Token: r.Token, URL: s.ShareURL(r.Token), Kind: r.Kind, ItemID: r.ItemID, Name: r.ItemName,
		BucketID: r.BucketID, Expired: r.Expired(s.now()), SharedBy: Person{ID: r.SharedByID, Name: r.SharedByName},
		DownloadedBytes: r.Downloaded, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
	if !r.Infinite && r.ExpiresAt != nil {
		t := r.ExpiresAt.UTC()
		v.ExpiresAt = &t
	}
	return v
}

// item checks access to a file or folder and returns its bucket view.
func (s *Service) item(ctx context.Context, userID, kind, id string, need buckets.Permission) (name string, v buckets.View, err error) {
	if kind == KindFolder {
		f, _, v, err := s.folder(ctx, userID, id, need)
		return f.Name, v, err
	}
	f, _, v, err := s.file(ctx, userID, id, need)
	return f.Name, v, err
}

func shareAction(kind string, on bool) string {
	switch {
	case kind == KindFolder && on:
		return "FOLDER_SHARE"
	case kind == KindFolder:
		return "FOLDER_UNSHARE"
	case on:
		return "FILE_SHARE"
	}
	return "FILE_UNSHARE"
}

// Share creates or updates the item's link. Anyone who can edit the bucket
// can share from it, as in Drive.
func (s *Service) Share(ctx context.Context, act Actor, kind, id string, in ShareInput) (ShareView, error) {
	name, v, err := s.item(ctx, act.UserID, kind, id, buckets.ReadWrite)
	if err != nil {
		return ShareView{}, err
	}
	expires := in.ExpiresAt.Value
	if !in.ExpiresAt.Set {
		// Keep the current expiry when only re-sharing.
		if cur, err := s.store.GetShare(ctx, kind, id); err == nil && !cur.Infinite {
			expires = cur.ExpiresAt
		}
	}
	if expires != nil && !expires.After(s.now()) {
		return ShareView{}, &ValidationError{Msg: "The expiry must be in the future."}
	}
	row := ShareRow{Kind: kind, ItemID: id, SharedByID: act.UserID, ExpiresAt: expires}
	if v.Access.Role == "team" && v.Team != nil {
		row.TeamID = &v.Team.ID // shared from a team bucket, as v1 recorded it
	}
	var out ShareRow
	var created bool
	for range 3 {
		row.Token = newToken()
		if out, created, err = s.store.UpsertShare(ctx, row); !errors.Is(err, ErrBusy) {
			break
		}
	}
	if err != nil {
		return ShareView{}, err
	}
	s.audit.Log(ctx, s.entry(act, v, shareAction(kind, true), kind, id, name, map[string]any{
		"created": created, "expiresAt": expires}))
	return s.shareView(out), nil
}

// GetShare returns the item's link, or ErrNotFound if it has none.
func (s *Service) GetShare(ctx context.Context, userID, kind, id string) (ShareView, error) {
	if _, _, err := s.item(ctx, userID, kind, id, buckets.ReadOnly); err != nil {
		return ShareView{}, err
	}
	r, err := s.store.GetShare(ctx, kind, id)
	if err != nil {
		return ShareView{}, err
	}
	return s.shareView(r), nil
}

// Unshare turns the link off. The person who made it, or anyone with full
// access to the bucket, can do that.
func (s *Service) Unshare(ctx context.Context, act Actor, kind, id string) error {
	name, v, err := s.item(ctx, act.UserID, kind, id, buckets.ReadWrite)
	if err != nil {
		return err
	}
	r, err := s.store.GetShare(ctx, kind, id)
	if err != nil {
		return err
	}
	if r.SharedByID != act.UserID && v.Access.Permission != buckets.FullAccess {
		return ErrForbidden
	}
	if err := s.store.DeleteShare(ctx, kind, id); err != nil {
		return err
	}
	s.audit.Log(ctx, s.entry(act, v, shareAction(kind, false), kind, id, name, nil))
	return nil
}

// ListShares returns the links the user made, newest first.
func (s *Service) ListShares(ctx context.Context, userID string) ([]ShareView, error) {
	rows, err := s.store.ListShares(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]ShareView, 0, len(rows))
	for _, r := range rows {
		// Hide links into buckets the user can no longer reach.
		if _, _, err := s.conn(ctx, userID, r.BucketID, buckets.ReadOnly); err != nil {
			continue
		}
		out = append(out, s.shareView(r))
	}
	return out, nil
}

// ---- public side: no sign-in, only the token ----

// PublicFile and PublicFolder leave out keys, ids of people and the bucket.
type PublicFile struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Type      string    `json:"type"`
	Size      int64     `json:"size"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type PublicFolder struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Size      int64     `json:"size"`
	Items     int64     `json:"items"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func publicFile(f File) PublicFile {
	return PublicFile{ID: f.ID, Name: f.Name, Type: f.Type, Size: f.Size, UpdatedAt: f.UpdatedAt}
}

func publicFolder(f Folder) PublicFolder {
	return PublicFolder{ID: f.ID, Name: f.Name, Size: f.Size, Items: f.Items, UpdatedAt: f.UpdatedAt}
}

type PublicShare struct {
	Kind      string        `json:"kind"`
	Name      string        `json:"name"`
	SharedBy  string        `json:"sharedBy"`
	ExpiresAt *time.Time    `json:"expiresAt"`
	File      *PublicFile   `json:"file,omitempty"`
	Folder    *PublicFolder `json:"folder,omitempty"`
}

// open resolves a token to a live link. The sharer must still be able to
// read the bucket: a link stops working when its maker loses access.
func (s *Service) open(ctx context.Context, token string) (ShareRow, error) {
	if !tokenRe.MatchString(token) {
		return ShareRow{}, ErrNotFound
	}
	r, err := s.store.ShareByToken(ctx, token)
	if err != nil {
		return ShareRow{}, err
	}
	if r.Expired(s.now()) {
		return ShareRow{}, ErrExpired
	}
	if _, _, err := s.conn(ctx, r.SharedByID, r.BucketID, buckets.ReadOnly); err != nil {
		if errors.Is(err, ErrNotFound) || errors.Is(err, ErrForbidden) {
			return ShareRow{}, ErrNotFound
		}
		return ShareRow{}, err
	}
	return r, nil
}

func (s *Service) OpenShare(ctx context.Context, token string) (PublicShare, error) {
	r, err := s.open(ctx, token)
	if err != nil {
		return PublicShare{}, err
	}
	p := PublicShare{Kind: r.Kind, Name: r.ItemName, SharedBy: r.SharedByName, ExpiresAt: s.shareView(r).ExpiresAt}
	if r.Kind == KindFile {
		f, err := s.store.GetFile(ctx, r.ItemID)
		if err != nil {
			return PublicShare{}, err
		}
		pf := publicFile(f)
		p.File = &pf
	} else {
		f, err := s.store.GetFolder(ctx, r.ItemID)
		if err != nil {
			return PublicShare{}, err
		}
		pf := publicFolder(f)
		p.Folder = &pf
	}
	return p, nil
}

type PublicListing struct {
	Folder  PublicFolder   `json:"folder"`
	Path    []Crumb        `json:"path"` // from the shared folder down
	Folders []PublicFolder `json:"folders"`
	Files   []PublicFile   `json:"files"`
	Next    string         `json:"next"`
}

// inShare checks folderID (nil = the shared folder itself) is inside a
// folder link and returns the folder to use.
func (s *Service) inShare(ctx context.Context, r ShareRow, folderID *string) (string, error) {
	if r.Kind != KindFolder {
		return "", ErrNotFound
	}
	if folderID == nil || *folderID == r.ItemID {
		return r.ItemID, nil
	}
	ok, err := s.store.FolderInTree(ctx, r.ItemID, *folderID)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", ErrNotFound
	}
	return *folderID, nil
}

// BrowseShare lists a folder inside a folder link.
func (s *Service) BrowseShare(ctx context.Context, token string, folderID *string, cursor string, limit int) (PublicListing, error) {
	r, err := s.open(ctx, token)
	if err != nil {
		return PublicListing{}, err
	}
	id, err := s.inShare(ctx, r, folderID)
	if err != nil {
		return PublicListing{}, err
	}
	f, err := s.store.GetFolder(ctx, id)
	if err != nil {
		return PublicListing{}, err
	}
	out := PublicListing{Folder: publicFolder(f), Folders: []PublicFolder{}, Files: []PublicFile{}}
	full, err := s.store.Path(ctx, id)
	if err != nil {
		return PublicListing{}, err
	}
	for i, c := range full { // trim the folders above the shared one
		if c.ID == r.ItemID {
			out.Path = full[i:]
			break
		}
	}
	p, err := decodeCursor(cursor)
	if err != nil {
		return PublicListing{}, err
	}
	if limit <= 0 {
		limit = defaultPage
	}
	p.Limit = min(limit, maxPage) + 1
	if p.AfterID == "" {
		folders, err := s.store.ListFolders(ctx, r.BucketID, &id)
		if err != nil {
			return PublicListing{}, err
		}
		for _, sf := range folders {
			out.Folders = append(out.Folders, publicFolder(sf))
		}
	}
	files, err := s.store.ListFiles(ctx, r.BucketID, &id, p)
	if err != nil {
		return PublicListing{}, err
	}
	if len(files) == p.Limit {
		files = files[:len(files)-1]
		last := files[len(files)-1]
		out.Next = encodeCursor(last.Name, last.ID)
	}
	for _, sf := range files {
		out.Files = append(out.Files, publicFile(sf))
	}
	return out, nil
}

// ShareDownload signs a download of the shared file, or of a file inside a
// shared folder (fileID).
func (s *Service) ShareDownload(ctx context.Context, token, fileID string, inline bool, ip string) (Download, error) {
	r, err := s.open(ctx, token)
	if err != nil {
		return Download{}, err
	}
	if r.Kind == KindFile {
		if fileID != "" && fileID != r.ItemID {
			return Download{}, ErrNotFound
		}
		fileID = r.ItemID
	}
	if fileID == "" {
		return Download{}, &ValidationError{Msg: "Say which file to download (fileId)."}
	}
	f, err := s.store.GetFile(ctx, fileID)
	if err != nil {
		return Download{}, err
	}
	if r.Kind == KindFolder {
		if f.FolderID == nil {
			return Download{}, ErrNotFound
		}
		if _, err := s.inShare(ctx, r, f.FolderID); err != nil {
			return Download{}, err
		}
	}
	c, v, err := s.conn(ctx, r.SharedByID, r.BucketID, buckets.ReadOnly)
	if err != nil {
		return Download{}, err
	}
	u, err := s.s3.PresignGet(ctx, c, f.Key, s.o.URLExpiry, f.Name, inline)
	if err != nil {
		return Download{}, err
	}
	if err := s.store.CountShareDownload(ctx, r, f.Size); err != nil {
		s.log.Warn("count share download", "share", r.ID, "err", err)
	}
	s.audit.Log(ctx, s.shareEntry(r, v, ip, map[string]any{"fileId": f.ID, "file": f.Name, "size": f.Size}))
	return Download{URL: u, ExpiresAt: s.now().Add(s.o.URLExpiry).UTC(), Name: f.Name}, nil
}

// ShareZip streams a folder link (or a folder inside it) as a zip.
func (s *Service) ShareZip(ctx context.Context, token string, folderID *string, ip string, start func(name string) io.Writer) error {
	r, err := s.open(ctx, token)
	if err != nil {
		return err
	}
	id, err := s.inShare(ctx, r, folderID)
	if err != nil {
		return err
	}
	f, err := s.store.GetFolder(ctx, id)
	if err != nil {
		return err
	}
	c, v, err := s.conn(ctx, r.SharedByID, r.BucketID, buckets.ReadOnly)
	if err != nil {
		return err
	}
	tree, err := s.store.TreeFiles(ctx, id)
	if err != nil {
		return err
	}
	var total int64
	for _, t := range tree {
		total += t.Size
	}
	if err := s.store.CountShareDownload(ctx, r, total); err != nil {
		s.log.Warn("count share download", "share", r.ID, "err", err)
	}
	s.audit.Log(ctx, s.shareEntry(r, v, ip, map[string]any{"folderId": id, "files": len(tree), "zip": true}))
	return s.writeZip(ctx, c, f, tree, start)
}

// shareEntry records a download by a visitor. The audit log needs a user,
// so it is filed under the person who made the link.
func (s *Service) shareEntry(r ShareRow, v buckets.View, ip string, details map[string]any) audit.Entry {
	details["token"] = r.Token[:min(4, len(r.Token))] + "…"
	return s.entry(Actor{UserID: r.SharedByID, IP: ip}, v, "SHARE_DOWNLOAD", r.Kind, r.ItemID, r.ItemName, details)
}
