package client

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/flexibuckets/flexibuckets/server/internal/ids"
	_ "modernc.org/sqlite"
)

type Mapping struct {
	ID        string `json:"id"`
	LocalPath string `json:"localPath"`
	BucketID  string `json:"bucketId"`
	Prefix    string `json:"prefix"`
}
type Record struct {
	Size, Mtime            int64
	SHA256, ETag, UploadID string
}
type State struct {
	db  *sql.DB
	dir string
}

func OpenState(filename string) (*State, error) {
	if err := os.MkdirAll(filepath.Dir(filename), 0700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", filename)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`PRAGMA busy_timeout=5000;
		CREATE TABLE IF NOT EXISTS mappings(id TEXT PRIMARY KEY, local_path TEXT NOT NULL, bucket_id TEXT NOT NULL, prefix TEXT NOT NULL);
		CREATE TABLE IF NOT EXISTS files(mapping_id TEXT NOT NULL, path TEXT NOT NULL, size INTEGER NOT NULL,
		mtime INTEGER NOT NULL, sha256 TEXT NOT NULL, etag TEXT NOT NULL, upload_id TEXT NOT NULL,
		PRIMARY KEY(mapping_id,path));
		CREATE TABLE IF NOT EXISTS settings(key TEXT PRIMARY KEY, value TEXT NOT NULL);`)
	if err != nil {
		db.Close()
		return nil, err
	}
	_ = os.Chmod(filename, 0600)
	return &State{db: db, dir: filepath.Dir(filename)}, nil
}
func (s *State) Close() error { return s.db.Close() }
func (s *State) Setting(key string) string {
	var value string
	_ = s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, key).Scan(&value)
	return value
}
func (s *State) SetSetting(key, value string) error {
	_, err := s.db.Exec(`INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}
func ValidPrefix(p string) bool {
	if p == "" {
		return true
	}
	if strings.ContainsAny(p, "\\\x00") || strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") {
		return false
	}
	for _, part := range strings.Split(p, "/") {
		if part == "" || part == "." || part == ".." || strings.TrimSpace(part) != part || len(part) > 255 {
			return false
		}
		for _, r := range part {
			if r < 32 || r == 127 {
				return false
			}
		}
	}
	return len(p) <= 1024
}
func (s *State) AddMapping(ctx context.Context, local, bucket, prefix string) (Mapping, error) {
	if local == "" || bucket == "" || !ValidPrefix(prefix) {
		return Mapping{}, fmt.Errorf("Choose a bucket and a valid relative folder prefix")
	}
	abs, err := filepath.Abs(local)
	if err != nil {
		return Mapping{}, err
	}
	abs, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return Mapping{}, err
	}
	fi, err := os.Stat(abs)
	if err != nil || !fi.IsDir() {
		return Mapping{}, fmt.Errorf("Choose an existing local folder")
	}
	stateDir, err := filepath.Abs(s.dir)
	if err != nil {
		return Mapping{}, err
	}
	if within(stateDir, abs) {
		return Mapping{}, fmt.Errorf("The application state folder cannot be backed up")
	}
	maps, err := s.Mappings(ctx)
	if err != nil {
		return Mapping{}, err
	}
	for _, m := range maps {
		if m.BucketID == bucket && (prefix == "" || m.Prefix == "" || prefix == m.Prefix ||
			strings.HasPrefix(prefix, m.Prefix+"/") || strings.HasPrefix(m.Prefix, prefix+"/")) {
			return Mapping{}, fmt.Errorf("Destination overlaps an existing backup mapping")
		}
	}
	m := Mapping{ID: ids.New(), LocalPath: abs, BucketID: bucket, Prefix: prefix}
	_, err = s.db.ExecContext(ctx, `INSERT INTO mappings(id,local_path,bucket_id,prefix) VALUES(?,?,?,?)`, m.ID, m.LocalPath, m.BucketID, m.Prefix)
	return m, err
}
func within(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && !filepath.IsAbs(rel) && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
func (s *State) Mappings(ctx context.Context) ([]Mapping, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,local_path,bucket_id,prefix FROM mappings ORDER BY local_path,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Mapping{}
	for rows.Next() {
		var m Mapping
		if err := rows.Scan(&m.ID, &m.LocalPath, &m.BucketID, &m.Prefix); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// RemoveMapping forgets local state only. It never sends a remote deletion.
func (s *State) RemoveMapping(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `DELETE FROM files WHERE mapping_id=?`, id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM mappings WHERE id=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *State) Get(ctx context.Context, id, path string) (Record, bool, error) {
	var r Record
	err := s.db.QueryRowContext(ctx, `SELECT size,mtime,sha256,etag,upload_id FROM files WHERE mapping_id=? AND path=?`, id, path).
		Scan(&r.Size, &r.Mtime, &r.SHA256, &r.ETag, &r.UploadID)
	if errors.Is(err, sql.ErrNoRows) {
		return r, false, nil
	}
	return r, err == nil, err
}
func (s *State) Save(ctx context.Context, id, path string, r Record) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO files(mapping_id,path,size,mtime,sha256,etag,upload_id) VALUES(?,?,?,?,?,?,?)
		ON CONFLICT(mapping_id,path) DO UPDATE SET size=excluded.size,mtime=excluded.mtime,sha256=excluded.sha256,
		etag=excluded.etag,upload_id=excluded.upload_id`, id, path, r.Size, r.Mtime, r.SHA256, r.ETag, r.UploadID)
	return err
}
