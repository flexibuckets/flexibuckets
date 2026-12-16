// Package buckets manages S3 bucket connections (v1's S3Credential rows):
// adding, checking, listing, updating and disconnecting them, and who may
// use each one.
package buckets

import (
	"context"
	"errors"
	"time"
)

var (
	ErrNotFound  = errors.New("buckets: not found")
	ErrDuplicate = errors.New("buckets: these credentials are already connected")
)

// Permission mirrors the v1 "BucketPermission" enum. Owners always have
// FullAccess.
type Permission string

const (
	ReadOnly   Permission = "READ_ONLY"
	ReadWrite  Permission = "READ_WRITE"
	FullAccess Permission = "FULL_ACCESS"
)

func (p Permission) CanWrite() bool  { return p == ReadWrite || p == FullAccess }
func (p Permission) CanDelete() bool { return p == FullAccess }

// Providers allowed by the v1 "S3Provider" enum. Empty means generic.
var Providers = []string{"CLOUDFLARE", "MINIO", "FLYTIGRIS", "WASABI", "TEBI", "IDRIVE", "BACKBLAZE", "STORJ", "HETZNER", "VULTR"}

// Credential is an S3Credential row. Keys are stored encrypted.
type Credential struct {
	ID           string
	UserID       string
	Bucket       string
	Region       string
	Provider     string
	Endpoint     string
	AccessKeyEnc string
	SecretKeyEnc string
	Hash         string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// TeamShare is the TeamSharedBucket row for a credential, if any.
type TeamShare struct {
	TeamID      string
	TeamName    string
	DisplayName string
	Permission  Permission
}

// Row is a credential together with how one user can reach it.
type Row struct {
	Credential
	Team *TeamShare // shared with a team (at most one in v1's schema)
	// IsTeamMember: the requesting user is in Team.
	IsTeamMember bool
}

type Counts struct {
	Files   int64 `json:"files"`
	Folders int64 `json:"folders"`
}

type Store interface {
	// ListForUser returns credentials the user owns or reaches via a team.
	ListForUser(ctx context.Context, userID string) ([]Row, error)
	// GetForUser returns the credential with the user's team membership
	// filled in, or ErrNotFound if it doesn't exist.
	GetForUser(ctx context.Context, id, userID string) (Row, error)
	CountOwned(ctx context.Context, userID string) (int, error)
	Insert(ctx context.Context, c Credential) (Credential, error)
	Update(ctx context.Context, c Credential) (Credential, error)
	// Delete removes the credential and FlexiBuckets' file/folder/share
	// records for it. Objects in the bucket are not touched.
	Delete(ctx context.Context, id string) error
	Counts(ctx context.Context, id string) (Counts, error)
	// ListAll returns every connected bucket (for instance-wide jobs).
	ListAll(ctx context.Context) ([]Credential, error)
}
