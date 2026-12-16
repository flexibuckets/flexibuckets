package devices

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPathsAndPolicies(t *testing.T) {
	for _, p := range []string{"", "Backups", "Backups/Laptop", "a b/file.txt"} {
		if !validPath(p, true) {
			t.Errorf("valid path rejected: %q", p)
		}
	}
	for _, p := range []string{"/etc/passwd", "a/../b", "a//b", "a/", "a\\b", "a\x00b", " a", "a/./b"} {
		if validPath(p, false) {
			t.Errorf("unsafe path accepted: %q", p)
		}
	}
	if validPath("", false) {
		t.Fatal("empty file path accepted")
	}
	for _, tc := range []struct {
		p    []string
		key  string
		want bool
	}{
		{nil, "anything", true}, {[]string{}, "anything", false}, {[]string{""}, "file", true},
		{[]string{"Backups"}, "Backups/file", true}, {[]string{"Backups"}, "Backups2/file", false},
		{[]string{"Backups"}, "Backups", false}, {[]string{"Backups/Laptop"}, "Backups/Other/file", false},
	} {
		if got := allowed(tc.p, tc.key); got != tc.want {
			t.Errorf("allowed(%v,%q) = %v", tc.p, tc.key, got)
		}
	}
}

func TestDeviceScopeIntersection(t *testing.T) {
	if _, ok := bucketScope([]Scope{}, "a"); ok {
		t.Fatal("empty scope allowed bucket")
	}
	if _, ok := bucketScope(nil, "a"); !ok {
		t.Fatal("unrestricted scope denied bucket")
	}
	if _, ok := bucketScope([]Scope{{BucketID: "b"}}, "a"); ok {
		t.Fatal("scope allowed other bucket")
	}
	for _, tc := range []struct {
		a, b []string
		want string
	}{
		{nil, []string{"A"}, "[A]"},
		{[]string{"A"}, []string{"A/B", "C"}, "[A/B]"},
		{[]string{"A/B"}, []string{"A"}, "[A/B]"},
		{[]string{"A"}, []string{"AB"}, "[]"},
	} {
		if got := fmt.Sprint(intersect(tc.a, tc.b)); got != tc.want {
			t.Errorf("intersection = %s, want %s", got, tc.want)
		}
	}
}

func TestProgressStore(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s := newProgressStore(func() time.Time { return now })
	if s.get("dev") != nil {
		t.Fatal("empty store returned progress")
	}
	eta := int64(9)
	in := ProgressReport{State: "uploading", LocalPath: "/home/me/Photos", FilesDone: 1, FilesTotal: 3, ETA: &eta}
	if !s.put("dev", in) {
		t.Fatal("first report rejected")
	}
	got := s.get("dev")
	if got == nil || got.State != "uploading" || got.LocalPath != "/home/me/Photos" || !got.UpdatedAt.Equal(now) || got.Stale {
		t.Fatalf("get = %+v", got)
	}
	// The stored copy is not shared with the caller.
	*got.ETA = 100
	if *s.get("dev").ETA != 9 {
		t.Fatal("ETA aliased")
	}
	now = now.Add(500 * time.Millisecond)
	if s.put("dev", in) {
		t.Fatal("report within 1 s accepted")
	}
	if !s.put("other", in) {
		t.Fatal("rate limit shared between devices")
	}
	now = now.Add(600 * time.Millisecond)
	in.FilesDone = 2
	if !s.put("dev", in) {
		t.Fatal("report after 1 s rejected")
	}
	now = now.Add(30 * time.Second)
	if p := s.get("dev"); p.Stale || p.FilesDone != 2 {
		t.Fatalf("stale too early: %+v", p)
	}
	now = now.Add(time.Second)
	if p := s.get("dev"); !p.Stale {
		t.Fatalf("not stale after 30 s: %+v", p)
	}
	s.delete("dev")
	if s.get("dev") != nil {
		t.Fatal("revoked device kept progress")
	}
}

func TestProgressValidation(t *testing.T) {
	ok := ProgressReport{State: "idle"}
	if err := validateProgress(ok); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"idle", "scanning", "uploading", "paused", "error"} {
		if err := validateProgress(ProgressReport{State: s}); err != nil {
			t.Errorf("state %q rejected", s)
		}
	}
	neg := int64(-1)
	for name, p := range map[string]ProgressReport{
		"bad state":      {State: "done"},
		"empty state":    {},
		"long path":      {State: "idle", LocalPath: strings.Repeat("é", 1025)},
		"long file":      {State: "idle", File: strings.Repeat("a", 1025)},
		"negative bytes": {State: "idle", BytesDone: -1},
		"negative files": {State: "idle", FilesTotal: -1},
		"negative file":  {State: "idle", FileBytes: -1},
		"negative speed": {State: "idle", Speed: -1},
		"negative eta":   {State: "idle", ETA: &neg},
	} {
		if validateProgress(p) == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if validateProgress(ProgressReport{State: "idle", LocalPath: strings.Repeat("é", 1024)}) != nil {
		t.Error("1024-rune path rejected")
	}
}

func TestDecodeProgress(t *testing.T) {
	req := func(body string) *http.Request {
		r := httptest.NewRequest("PUT", "/api/v2/device/progress", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		return r
	}
	w := httptest.NewRecorder()
	p, ok := decodeProgress(w, req(`{"state":"uploading","file":"a.txt","filesTotal":2,"eta":null}`))
	if !ok || p.State != "uploading" || p.File != "a.txt" || p.FilesTotal != 2 {
		t.Fatalf("decode = %+v %v (%d)", p, ok, w.Code)
	}
	// Every field is valid (1024 runes, 2048 bytes each), so only the size
	// limit can reject the larger body.
	long := strings.Repeat("é", 1024)
	fields := func(names ...string) string {
		b := `{"state":"uploading"`
		for _, n := range names {
			b += `,"` + n + `":"` + long + `"`
		}
		return b + "}"
	}
	under := fields("mappingId", "localPath", "bucketId")
	if len(under) >= progressMaxBody {
		t.Fatalf("under-limit body is %d bytes", len(under))
	}
	w = httptest.NewRecorder()
	if p, ok = decodeProgress(w, req(under)); !ok || p.LocalPath != long {
		t.Fatalf("valid %d-byte body rejected: %d", len(under), w.Code)
	}
	over := fields("mappingId", "localPath", "bucketId", "prefix", "file")
	if len(over) <= progressMaxBody {
		t.Fatalf("over-limit body is only %d bytes", len(over))
	}
	var check ProgressReport
	if err := json.Unmarshal([]byte(over), &check); err != nil || validateProgress(check) != nil {
		t.Fatalf("over-limit body is not otherwise valid: %v %v", err, validateProgress(check))
	}
	w = httptest.NewRecorder()
	if _, ok = decodeProgress(w, req(over)); ok || w.Code != http.StatusBadRequest {
		t.Fatalf("%d-byte body accepted: ok=%v code=%d", len(over), ok, w.Code)
	}
	for _, body := range []string{`{"state":"bogus"}`, `{"state":"idle","bytesDone":-5}`, `{"state":"idle","updatedAt":"2026-01-01T00:00:00Z"}`, `{"state":"idle","stale":true}`} {
		w = httptest.NewRecorder()
		if _, ok = decodeProgress(w, req(body)); ok || w.Code != http.StatusBadRequest {
			t.Errorf("%s: ok=%v code=%d", body, ok, w.Code)
		}
	}
}

func TestDeviceProgressVisibility(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s := newProgressStore(func() time.Time { return now })
	s.put("mine", ProgressReport{State: "uploading", LocalPath: "/home/me"})
	s.put("theirs", ProgressReport{State: "uploading", LocalPath: "/home/them"})
	out := []Device{{ID: "mine", UserID: "me"}, {ID: "theirs", UserID: "them"}}
	attachProgress(s, out, "me")
	if out[0].Progress == nil || out[0].Progress.LocalPath != "/home/me" {
		t.Fatalf("own device progress missing: %+v", out[0].Progress)
	}
	if out[1].Progress != nil {
		t.Fatal("another user's local path exposed")
	}
}
