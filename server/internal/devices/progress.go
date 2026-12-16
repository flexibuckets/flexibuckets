package devices

import (
	"errors"
	"net/http"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/flexibuckets/flexibuckets/server/internal/httpx"
)

// ProgressReport is what a desktop device sends about its backup run. It
// matches the sync engine's Progress, minus updatedAt, which the server sets.
type ProgressReport struct {
	State      string  `json:"state"`
	MappingID  string  `json:"mappingId"`
	LocalPath  string  `json:"localPath"`
	BucketID   string  `json:"bucketId"`
	Prefix     string  `json:"prefix"`
	File       string  `json:"file"`
	FileBytes  int64   `json:"fileBytes"`
	FileSize   int64   `json:"fileSize"`
	FilesDone  int     `json:"filesDone"`
	FilesTotal int     `json:"filesTotal"`
	BytesDone  int64   `json:"bytesDone"`
	BytesTotal int64   `json:"bytesTotal"`
	Speed      float64 `json:"speed"`
	ETA        *int64  `json:"eta"`
}

// Progress is a device's last report as shown to its owner.
type Progress struct {
	ProgressReport
	UpdatedAt time.Time `json:"updatedAt"`
	Stale     bool      `json:"stale,omitempty"`
}

const (
	progressMaxBody     = 8 << 10
	progressMinInterval = time.Second
	progressStaleAfter  = 30 * time.Second
	progressMaxRunes    = 1024
)

// progressStore keeps the latest report per device in memory only. It is
// lost on restart, which is acceptable for live progress.
type progressStore struct {
	mu   sync.Mutex
	now  func() time.Time
	byID map[string]Progress
}

func newProgressStore(now func() time.Time) *progressStore {
	if now == nil {
		now = time.Now
	}
	return &progressStore{now: now, byID: map[string]Progress{}}
}

// put stores a report. It returns false when the device reported less than
// progressMinInterval ago.
func (s *progressStore) put(deviceID string, p ProgressReport) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if old, ok := s.byID[deviceID]; ok && now.Sub(old.UpdatedAt) < progressMinInterval {
		return false
	}
	if p.ETA != nil {
		eta := *p.ETA
		p.ETA = &eta
	}
	s.byID[deviceID] = Progress{ProgressReport: p, UpdatedAt: now}
	return true
}

func (s *progressStore) get(deviceID string) *Progress {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.byID[deviceID]
	if !ok {
		return nil
	}
	if p.ETA != nil {
		eta := *p.ETA
		p.ETA = &eta
	}
	p.Stale = s.now().Sub(p.UpdatedAt) > progressStaleAfter
	return &p
}

func (s *progressStore) delete(deviceID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.byID, deviceID)
}

func validateProgress(p ProgressReport) error {
	switch p.State {
	case "idle", "scanning", "uploading", "paused", "error":
	default:
		return errors.New("Invalid progress state")
	}
	for _, s := range []string{p.MappingID, p.LocalPath, p.BucketID, p.Prefix, p.File} {
		if utf8.RuneCountInString(s) > progressMaxRunes {
			return errors.New("Progress text is too long")
		}
	}
	if p.FileBytes < 0 || p.FileSize < 0 || p.FilesDone < 0 || p.FilesTotal < 0 || p.BytesDone < 0 || p.BytesTotal < 0 ||
		!(p.Speed >= 0) || (p.ETA != nil && *p.ETA < 0) {
		return errors.New("Progress numbers must not be negative")
	}
	return nil
}

// decodeProgress reads and validates a report, writing the error response
// itself when it fails.
func decodeProgress(w http.ResponseWriter, r *http.Request) (ProgressReport, bool) {
	var p ProgressReport
	if !httpx.Decode(w, r, &p, progressMaxBody) {
		return p, false
	}
	if err := validateProgress(p); err != nil {
		httpx.Error(w, http.StatusBadRequest, err.Error())
		return p, false
	}
	return p, true
}

func (h *Handler) reportProgress(w http.ResponseWriter, r *http.Request, d Device) {
	p, ok := decodeProgress(w, r)
	if !ok {
		return
	}
	if !h.progress.put(d.ID, p) {
		httpx.Error(w, http.StatusTooManyRequests, "Progress reported too often")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// attachProgress adds live progress to the caller's own devices only: the
// local folder paths it contains are private, even from instance admins.
func attachProgress(s *progressStore, devices []Device, userID string) {
	for i := range devices {
		if devices[i].UserID == userID {
			devices[i].Progress = s.get(devices[i].ID)
		}
	}
}
