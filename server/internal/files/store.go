// Package files manages what FlexiBuckets records about objects in connected
// buckets: folders, files, uploads (straight to S3 with presigned URLs),
// downloads, and importing objects that are already in a bucket.
//
// Folders exist only in the database, as in v1. A file's object key is fixed
// when it is uploaded ("Folder/Sub/name.ext", v1's layout); renaming or moving
// a file or folder changes only the database, never the object.
package files

import (
	"context"
	"errors"
	"time"
)

var (
	ErrNotFound = errors.New("files: not found")
	// ErrBusy: another upload is writing the same object right now.
	ErrBusy = errors.New("files: an upload to this path is already in progress")
)

// ValidationError is a bad request the user can fix.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

// NameTakenError: an item with that name is already in the folder.
type NameTakenError struct {
	Kind       string // "file" or "folder"
	ExistingID string
}

func (e *NameTakenError) Error() string {
	return "files: a " + e.Kind + " with that name already exists here"
}

// Share is the public link of a shared file or folder, if any.
type Share struct {
	Token     string     `json:"token"`
	ExpiresAt *time.Time `json:"expiresAt"`
}

type File struct {
	ID         string    `json:"id"`
	BucketID   string    `json:"bucketId"`
	FolderID   *string   `json:"folderId"`
	Name       string    `json:"name"`
	Type       string    `json:"type"`
	Size       int64     `json:"size"`
	Key        string    `json:"key"`
	ETag       string    `json:"-"` // Populated when an upload completes.
	UserID     string    `json:"uploadedById"`
	UploadedBy string    `json:"uploadedBy"`
	Share      *Share    `json:"share"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

type Folder struct {
	ID        string    `json:"id"`
	BucketID  string    `json:"bucketId"`
	ParentID  *string   `json:"parentId"`
	Name      string    `json:"name"`
	Size      int64     `json:"size"`  // bytes in this folder and below
	Items     int64     `json:"items"` // direct files and subfolders
	UserID    string    `json:"createdById"`
	Share     *Share    `json:"share"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Crumb is one folder on the path from the bucket root.
type Crumb struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Session is an upload in progress.
type Session struct {
	UniqueKey   bool // only used when reserving the object key
	ID          string
	UserID      string
	BucketID    string
	FolderID    *string
	FileID      string
	Replace     bool
	Name        string
	ContentType string
	Size        int64
	Key         string
	MultipartID string
	PartSize    int64
	CreatedAt   time.Time
	ExpiresAt   time.Time
	// LinkID: started by a visitor through a public upload link.
	LinkID string
}

// Conflict says what to do when the name is already used in the folder.
type Conflict string

const (
	ConflictRename  Conflict = "rename"  // pick "name (1).ext"
	ConflictFail    Conflict = "fail"    // NameTakenError
	ConflictReplace Conflict = "replace" // overwrite the existing file's object
)

// TreeFile is a file under a folder, with its path relative to that folder.
type TreeFile struct {
	ID     string
	UserID string
	Key    string
	Size   int64
	Path   string // "Sub/name.ext"
}

// ImportObject is an object found in the bucket.
type ImportObject struct {
	Key      string
	Size     int64
	Type     string
	Modified time.Time // the object's last-modified time in storage; zero if unknown
}

type ImportResult struct {
	Files   int   `json:"importedFiles"`
	Folders int   `json:"importedFolders"`
	Skipped int   `json:"skipped"` // already recorded
	Bytes   int64 `json:"importedBytes"`
	Retimed int   `json:"retimedFiles"` // files synced earlier that got their storage time back
}

// Page is a cursor into a file listing, ordered by name then id.
type Page struct {
	AfterName string
	AfterID   string
	Limit     int
}

type Store interface {
	GetFile(ctx context.Context, id string) (File, error)
	GetFolder(ctx context.Context, id string) (Folder, error)
	// Path is root → folder, including the folder itself.
	Path(ctx context.Context, folderID string) ([]Crumb, error)
	ListFolders(ctx context.Context, bucketID string, parentID *string) ([]Folder, error)
	ListFiles(ctx context.Context, bucketID string, folderID *string, p Page) ([]File, error)
	Search(ctx context.Context, bucketID, q string, limit int) ([]Folder, []File, error)

	// CreateFolder fails with NameTakenError if the name is used.
	CreateFolder(ctx context.Context, f Folder) (Folder, error)
	// EnsurePath finds or creates each folder of names under parentID and
	// returns the last one and how many were created.
	EnsurePath(ctx context.Context, bucketID, userID string, parentID *string, names []string) (Folder, int, error)
	// UpdateFolder renames and/or moves a folder (newParent: nil keeps it,
	// pointer to nil moves to the root). Folder sizes follow the move.
	UpdateFolder(ctx context.Context, id string, name *string, newParent **string) (Folder, error)
	// TreeFiles lists every file under the folder (any depth).
	TreeFiles(ctx context.Context, folderID string) ([]TreeFile, error)

	UpdateFile(ctx context.Context, id string, name *string, newFolder **string) (File, error)

	// Trash (see trash_store.go). Live reads never return trashed items.
	Trash(ctx context.Context, kind, id, byID string) (TrashRow, error)
	GetTrashed(ctx context.Context, kind, id string) (TrashRow, error)
	ListTrash(ctx context.Context, bucketID string, byID *string, p TrashPage) ([]TrashRow, error)
	Restore(ctx context.Context, kind, id string) (TrashRow, error)
	TrashedFiles(ctx context.Context, rootID string) ([]TreeFile, error)
	Purge(ctx context.Context, bucketID, rootID string, fileIDs []string, folders bool) (nFiles, nFolders int, err error)
	ExpiredTrash(ctx context.Context, olderThan time.Duration, limit int) ([]TrashRow, error)
	BucketOwner(ctx context.Context, bucketID string) (string, error)

	// ReserveUpload picks the final name and key under the conflict rule and
	// records the session. s.Key and s.Name are filled in.
	ReserveUpload(ctx context.Context, s Session, c Conflict) (Session, error)
	SetMultipart(ctx context.Context, sessionID, uploadID string) error
	GetSession(ctx context.Context, id string) (Session, error)
	GetSessionByFile(ctx context.Context, fileID string) (Session, error)
	DeleteSession(ctx context.Context, id string) error
	ExpiredSessions(ctx context.Context, limit int) ([]Session, error)
	// CompleteUpload writes the File row (or updates the replaced one) with
	// the confirmed size and removes the session.
	CompleteUpload(ctx context.Context, sessionID string, size int64) (File, error)

	// Share links (see shares_store.go).
	GetShare(ctx context.Context, kind, itemID string) (ShareRow, error)
	UpsertShare(ctx context.Context, r ShareRow) (ShareRow, bool, error)
	DeleteShare(ctx context.Context, kind, itemID string) error
	ShareByToken(ctx context.Context, token string) (ShareRow, error)
	ListShares(ctx context.Context, sharedByID string) ([]ShareRow, error)
	CountShareDownload(ctx context.Context, r ShareRow, bytes int64) error
	FolderInTree(ctx context.Context, rootID, folderID string) (bool, error)

	// Public upload links (see uploadlinks_store.go).
	CreateUploadLink(ctx context.Context, l UploadLink) (UploadLink, error)
	GetUploadLink(ctx context.Context, id string) (UploadLink, error)
	UploadLinkByToken(ctx context.Context, token string) (UploadLink, error)
	ListUploadLinks(ctx context.Context, userID string) ([]UploadLink, error)
	UpdateUploadLink(ctx context.Context, l UploadLink) (UploadLink, error)
	DeleteUploadLink(ctx context.Context, id string) error

	KnownKeys(ctx context.Context, bucketID string) (map[string]bool, error)
	// Import records objs. seen are objects already recorded: files synced
	// before their storage time was kept get it back.
	Import(ctx context.Context, bucketID, userID string, objs, seen []ImportObject) (ImportResult, error)
}
