package files

import (
	"context"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/flexibuckets/flexibuckets/server/internal/buckets"
	"github.com/flexibuckets/flexibuckets/server/internal/s3x"
)

// The trash works like Drive's: deleting a file or folder hides it (and
// stops its share link) but keeps its objects, so it can be restored. Items
// are purged, objects and all, by hand or once they have been in the trash
// for the retention period. Trashed bytes still take space in the bucket,
// so they still count toward the uploader's storage until purged.

// TrashOn reports whether deletes go to the trash.
func (s *Service) TrashOn() bool { return s.o.TrashRetention > 0 }

// DeleteResult says what a delete did.
type DeleteResult struct {
	// Trashed: the item is in the trash until PurgeAt.
	Trashed        bool         `json:"trashed"`
	PurgeAt        *time.Time   `json:"purgeAt,omitempty"`
	DeletedFiles   int          `json:"deletedFiles"`
	DeletedFolders int          `json:"deletedFolders"`
	Failed         []FailedFile `json:"failed"`
}

// FailedFile is a file whose object could not be deleted. It stays in the
// trash, and the purge sweep tries again later.
type FailedFile struct {
	ID    string `json:"id"`
	Path  string `json:"path"`
	Error string `json:"error"`
	err   error
}

// oneFileError turns a failed single-file purge into the S3 error itself.
func oneFileError(kind string, res DeleteResult) error {
	if kind == KindFile && len(res.Failed) == 1 {
		return res.Failed[0].err
	}
	return nil
}

func (s *Service) purgeAt(t time.Time) *time.Time {
	if !s.TrashOn() {
		return nil
	}
	p := t.Add(s.o.TrashRetention).UTC()
	return &p
}

func trashAction(kind string) string {
	if kind == KindFolder {
		return "FOLDER_TRASH"
	}
	return "FILE_TRASH"
}

func deleteAction(kind string) string {
	if kind == KindFolder {
		return "FOLDER_DELETE"
	}
	return "FILE_DELETE"
}

// mayDelete: a file can be deleted by its uploader (read-write) or anyone
// with full access; a folder, which can hold others' files, needs full
// access.
func mayDelete(v buckets.View, userID, kind, ownerID string) bool {
	if kind == KindFolder {
		return v.Access.Permission == buckets.FullAccess
	}
	return canDelete(v, userID, ownerID)
}

// DeleteFile moves a file to the trash, or deletes it for good when
// permanent is set or the trash is off.
func (s *Service) DeleteFile(ctx context.Context, act Actor, id string, permanent bool) (DeleteResult, error) {
	return s.remove(ctx, act, KindFile, id, permanent)
}

// DeleteFolder moves a folder and everything in it to the trash, or deletes
// it for good.
func (s *Service) DeleteFolder(ctx context.Context, act Actor, id string, permanent bool) (DeleteResult, error) {
	return s.remove(ctx, act, KindFolder, id, permanent)
}

func (s *Service) remove(ctx context.Context, act Actor, kind, id string, permanent bool) (DeleteResult, error) {
	var owner, name string
	var c s3x.Conn
	var v buckets.View
	var err error
	if kind == KindFolder {
		var f Folder
		f, c, v, err = s.folder(ctx, act.UserID, id, buckets.ReadWrite)
		owner, name = f.UserID, f.Name
	} else {
		var f File
		f, c, v, err = s.file(ctx, act.UserID, id, buckets.ReadWrite)
		owner, name = f.UserID, f.Name
	}
	if err != nil {
		return DeleteResult{}, err
	}
	if !mayDelete(v, act.UserID, kind, owner) {
		return DeleteResult{}, ErrForbidden
	}
	// Deleting for good goes through the trash too, so a delete that fails
	// part-way leaves the rest in the trash rather than half-visible.
	t, err := s.store.Trash(ctx, kind, id, act.UserID)
	if err != nil {
		return DeleteResult{}, err
	}
	if s.TrashOn() && !permanent {
		s.audit.Log(ctx, s.entry(act, v, trashAction(kind), kind, id, name, map[string]any{"size": t.Size, "files": t.Files}))
		return DeleteResult{Trashed: true, PurgeAt: s.purgeAt(t.TrashedAt), Failed: []FailedFile{}}, nil
	}
	res, err := s.purge(ctx, act, c, v, t, "deleted")
	if err == nil {
		err = oneFileError(kind, res)
	}
	return res, err
}

// purge deletes a trashed item's objects, then the records of those that
// went.
func (s *Service) purge(ctx context.Context, act Actor, c s3x.Conn, v buckets.View, t TrashRow, reason string) (DeleteResult, error) {
	files, err := s.store.TrashedFiles(ctx, t.ID)
	if err != nil {
		return DeleteResult{}, err
	}
	keys := make([]string, len(files))
	for i, f := range files {
		keys[i] = f.Key
	}
	failed := map[string]error{}
	if len(keys) > 0 {
		failed = s.s3.Remove(ctx, c, keys)
	}
	res := DeleteResult{Failed: []FailedFile{}}
	gone := []string{}
	for _, f := range files {
		if e, ok := failed[f.Key]; ok {
			res.Failed = append(res.Failed, FailedFile{ID: f.ID, Path: f.Path, Error: e.Error(), err: e})
			continue
		}
		gone = append(gone, f.ID)
	}
	if res.DeletedFiles, res.DeletedFolders, err = s.store.Purge(ctx, t.BucketID, t.ID, gone, len(res.Failed) == 0); err != nil {
		return DeleteResult{}, err
	}
	if len(res.Failed) > 0 {
		res.Trashed, res.PurgeAt = true, s.purgeAt(t.TrashedAt)
	}
	s.audit.Log(ctx, s.entry(act, v, deleteAction(t.Kind), t.Kind, t.ID, t.Name, map[string]any{
		"files": res.DeletedFiles, "folders": res.DeletedFolders, "failed": len(res.Failed), "bytes": t.Size, "reason": reason}))
	return res, nil
}

// trashed loads a trashed item and checks the user may act on it: whoever
// trashed it, or anyone allowed to delete it.
func (s *Service) trashed(ctx context.Context, userID, kind, id string) (TrashRow, s3x.Conn, buckets.View, error) {
	t, err := s.store.GetTrashed(ctx, kind, id)
	if err != nil {
		return TrashRow{}, s3x.Conn{}, buckets.View{}, err
	}
	c, v, err := s.conn(ctx, userID, t.BucketID, buckets.ReadWrite)
	if err != nil {
		return TrashRow{}, s3x.Conn{}, buckets.View{}, err
	}
	if !mayDelete(v, userID, kind, t.OwnerID) {
		return TrashRow{}, s3x.Conn{}, buckets.View{}, ErrForbidden
	}
	return t, c, v, nil
}

// Restored is the item back in place, under its (possibly new) name.
type Restored struct {
	Kind   string  `json:"kind"`
	File   *File   `json:"file,omitempty"`
	Folder *Folder `json:"folder,omitempty"`
}

// Restore puts a trashed item back where it was (or at the bucket root if
// that folder is gone), renaming it if the name was taken meanwhile.
func (s *Service) Restore(ctx context.Context, act Actor, kind, id string) (Restored, error) {
	t, _, v, err := s.trashed(ctx, act.UserID, kind, id)
	if err != nil {
		return Restored{}, err
	}
	r, err := s.store.Restore(ctx, kind, id)
	if err != nil {
		return Restored{}, err
	}
	out := Restored{Kind: kind}
	if kind == KindFolder {
		f, err := s.store.GetFolder(ctx, id)
		if err != nil {
			return Restored{}, err
		}
		out.Folder = &f
	} else {
		f, err := s.store.GetFile(ctx, id)
		if err != nil {
			return Restored{}, err
		}
		out.File = &f
	}
	action := "FILE_RESTORE"
	if kind == KindFolder {
		action = "FOLDER_RESTORE"
	}
	s.audit.Log(ctx, s.entry(act, v, action, kind, id, r.Name, map[string]any{
		"from": t.Name, "parentId": r.ParentID, "files": t.Files}))
	return out, nil
}

// PurgeItem deletes a trashed item for good.
func (s *Service) PurgeItem(ctx context.Context, act Actor, kind, id string) (DeleteResult, error) {
	t, c, v, err := s.trashed(ctx, act.UserID, kind, id)
	if err != nil {
		return DeleteResult{}, err
	}
	res, err := s.purge(ctx, act, c, v, t, "deleted from trash")
	if err == nil {
		err = oneFileError(kind, res)
	}
	return res, err
}

// TrashItem is one entry of a bucket's trash.
type TrashItem struct {
	Kind      string     `json:"kind"`
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Size      int64      `json:"size"`
	Files     int64      `json:"files"`
	TrashedAt time.Time  `json:"trashedAt"`
	TrashedBy Person     `json:"trashedBy"`
	PurgeAt   *time.Time `json:"purgeAt"`
	// RestoreTo is the folder it goes back to (empty: the bucket root,
	// either where it was or because its folder is gone).
	RestoreTo []Crumb `json:"restoreTo"`
}

type TrashListing struct {
	Bucket BucketRef   `json:"bucket"`
	Items  []TrashItem `json:"items"`
	Next   string      `json:"next"`
}

func encodeTrashCursor(t TrashRow) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(t.TrashedAt.UnixMilli(), 10) + ":" + t.ID))
}

func decodeTrashCursor(c string) (time.Time, string, error) {
	if c == "" {
		return time.Time{}, "", nil
	}
	b, err := base64.RawURLEncoding.DecodeString(c)
	ms, id, ok := strings.Cut(string(b), ":")
	n, perr := strconv.ParseInt(ms, 10, 64)
	if err != nil || !ok || perr != nil || id == "" {
		return time.Time{}, "", &ValidationError{Msg: "Bad cursor."}
	}
	return time.UnixMilli(n).UTC(), id, nil
}

// ListTrash lists a bucket's trash, newest first. People with full access
// see everything; others see what they deleted.
func (s *Service) ListTrash(ctx context.Context, userID, bucketID, cursor string, limit int) (TrashListing, error) {
	_, v, err := s.conn(ctx, userID, bucketID, buckets.ReadOnly)
	if err != nil {
		return TrashListing{}, err
	}
	at, id, err := decodeTrashCursor(cursor)
	if err != nil {
		return TrashListing{}, err
	}
	if limit <= 0 {
		limit = defaultPage
	}
	limit = min(limit, maxPage)
	var by *string
	if v.Access.Permission != buckets.FullAccess {
		by = &userID
	}
	rows, err := s.store.ListTrash(ctx, bucketID, by, TrashPage{BeforeAt: at, BeforeID: id, Limit: limit + 1})
	if err != nil {
		return TrashListing{}, err
	}
	out := TrashListing{Bucket: ref(v), Items: []TrashItem{}}
	if len(rows) > limit {
		rows = rows[:limit]
		out.Next = encodeTrashCursor(rows[len(rows)-1])
	}
	paths := map[string][]Crumb{}
	for _, r := range rows {
		item := TrashItem{Kind: r.Kind, ID: r.ID, Name: r.Name, Size: r.Size, Files: r.Files, TrashedAt: r.TrashedAt.UTC(),
			TrashedBy: Person{ID: r.TrashedByID, Name: r.TrashedByName}, PurgeAt: s.purgeAt(r.TrashedAt), RestoreTo: []Crumb{}}
		if r.ParentID != nil {
			p, ok := paths[*r.ParentID]
			if !ok {
				if _, err := s.store.GetFolder(ctx, *r.ParentID); err == nil { // still there and not in the trash
					if p, err = s.store.Path(ctx, *r.ParentID); err != nil {
						return TrashListing{}, err
					}
				} else if !errors.Is(err, ErrNotFound) {
					return TrashListing{}, err
				}
				paths[*r.ParentID] = p
			}
			if p != nil {
				item.RestoreTo = p
			}
		}
		out.Items = append(out.Items, item)
	}
	return out, nil
}

// EmptyTrash deletes everything in the bucket's trash for good. It needs
// full access. A very large trash takes several calls (Truncated).
type EmptyResult struct {
	DeleteResult
	Items     int  `json:"items"`
	Truncated bool `json:"truncated"`
}

func (s *Service) EmptyTrash(ctx context.Context, act Actor, bucketID string) (EmptyResult, error) {
	c, v, err := s.conn(ctx, act.UserID, bucketID, buckets.FullAccess)
	if err != nil {
		return EmptyResult{}, err
	}
	const batch = 500
	rows, err := s.store.ListTrash(ctx, bucketID, nil, TrashPage{Limit: batch + 1})
	if err != nil {
		return EmptyResult{}, err
	}
	out := EmptyResult{DeleteResult: DeleteResult{Failed: []FailedFile{}}}
	if len(rows) > batch {
		rows, out.Truncated = rows[:batch], true
	}
	for _, t := range rows {
		res, err := s.purge(ctx, act, c, v, t, "trash emptied")
		if err != nil {
			return out, err
		}
		out.Items++
		out.DeletedFiles += res.DeletedFiles
		out.DeletedFolders += res.DeletedFolders
		out.Failed = append(out.Failed, res.Failed...)
	}
	return out, nil
}

// PurgeExpired deletes items that have been in the trash longer than the
// retention period (or, with the trash off, items a failed delete left
// there). It acts as the bucket's owner.
func (s *Service) PurgeExpired(ctx context.Context) (int, error) {
	rows, err := s.store.ExpiredTrash(ctx, max(s.o.TrashRetention, 0), 100)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, t := range rows {
		owner, err := s.store.BucketOwner(ctx, t.BucketID)
		if err != nil {
			s.log.Warn("purge trash: bucket owner", "bucket", t.BucketID, "err", err)
			continue
		}
		c, v, err := s.conn(ctx, owner, t.BucketID, buckets.ReadOnly)
		if err != nil {
			s.log.Warn("purge trash: bucket", "bucket", t.BucketID, "err", err)
			continue
		}
		by := t.TrashedByID
		if by == "" {
			by = owner
		}
		res, err := s.purge(ctx, Actor{UserID: by}, c, v, t, "trash retention")
		if err != nil {
			s.log.Warn("purge trash", "item", t.ID, "err", err)
			continue
		}
		if len(res.Failed) == 0 {
			n++
		}
	}
	return n, nil
}
