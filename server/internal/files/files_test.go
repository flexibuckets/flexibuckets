package files

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/flexibuckets/flexibuckets/server/internal/buckets"
	"github.com/flexibuckets/flexibuckets/server/internal/s3x"
)

func TestCleanName(t *testing.T) {
	ok := map[string]string{
		"report.pdf":     "report.pdf",
		"  spaced  ":     "spaced",
		"Ünïcødé 写真.jpg": "Ünïcødé 写真.jpg",
		".env":           ".env",
		`back\slash`:     `back\slash`,
	}
	for in, want := range ok {
		got, err := CleanName(in)
		if err != nil || got != want {
			t.Errorf("CleanName(%q) = %q, %v", in, got, err)
		}
	}
	long := make([]byte, 256)
	for i := range long {
		long[i] = 'a'
	}
	for _, bad := range []string{"", "   ", ".", "..", "a/b", "tab\there", "nul\x00", string(long), "\xff\xfe"} {
		var ve *ValidationError
		if _, err := CleanName(bad); !errors.As(err, &ve) {
			t.Errorf("CleanName(%q) should fail, got %v", bad, err)
		}
	}
}

func TestWithSuffix(t *testing.T) {
	cases := map[string]string{
		"a.txt":    "a (1).txt",
		"a":        "a (1)",
		".env":     ".env (1)",
		"a.tar.gz": "a.tar (1).gz",
		"dir.v2/x": "dir.v2/x (1)",
	}
	for in, want := range cases {
		if got := WithSuffix(in, " (1)"); got != want {
			t.Errorf("WithSuffix(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestGuessType(t *testing.T) {
	for name, want := range map[string]string{"A.JPG": "image/jpeg", "x.pdf": "application/pdf", "noext": "application/octet-stream"} {
		if got := GuessType(name); got != want {
			t.Errorf("GuessType(%q) = %q", name, got)
		}
	}
	if _, err := cleanType("not a type", "x"); err == nil {
		t.Error("bad content type accepted")
	}
	if got, _ := cleanType("", "a.png"); got != "image/png" {
		t.Errorf("empty type should be guessed, got %q", got)
	}
}

func TestZipEntryPath(t *testing.T) {
	cases := map[string]string{
		"a/b.txt":        "a/b.txt",
		"../../etc/pass": "_/_/etc/pass",
		"/abs//x":        "abs/x",
		`win\evil`:       "win_evil",
		"./a/./b":        "_/a/_/b",
	}
	for in, want := range cases {
		if got := ZipEntryPath(in); got != want {
			t.Errorf("ZipEntryPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCursorRoundTrip(t *testing.T) {
	p, err := decodeCursor(encodeCursor("name with\x01 bytes", "c123"))
	if err != nil || p.AfterName != "name with\x01 bytes" || p.AfterID != "c123" {
		t.Fatalf("round trip = %+v, %v", p, err)
	}
	if _, err := decodeCursor("!!!"); err == nil {
		t.Fatal("garbage cursor accepted")
	}
}

func TestOptionalID(t *testing.T) {
	var p FilePatch
	if err := json.Unmarshal([]byte(`{"name":"x"}`), &p); err != nil || p.FolderID.Set || p.FolderID.ptr() != nil {
		t.Fatalf("absent: %+v %v", p, err)
	}
	p = FilePatch{}
	if err := json.Unmarshal([]byte(`{"folderId":null}`), &p); err != nil || !p.FolderID.Set || *p.FolderID.ptr() != nil {
		t.Fatalf("null should mean move to root: %+v %v", p, err)
	}
	p = FilePatch{}
	if err := json.Unmarshal([]byte(`{"folderId":"f1"}`), &p); err != nil || **p.FolderID.ptr() != "f1" {
		t.Fatalf("set: %+v %v", p, err)
	}
}

func TestCanDelete(t *testing.T) {
	v := func(p buckets.Permission) buckets.View { return buckets.View{Access: buckets.Access{Permission: p}} }
	if !canDelete(v(buckets.FullAccess), "bob", "alice") {
		t.Error("full access deletes anything")
	}
	if !canDelete(v(buckets.ReadWrite), "bob", "bob") || canDelete(v(buckets.ReadWrite), "bob", "alice") {
		t.Error("read-write deletes only own uploads")
	}
	if canDelete(v(buckets.ReadOnly), "bob", "bob") {
		t.Error("read-only deletes nothing")
	}
}

func TestPartSize(t *testing.T) {
	const mib = 1 << 20
	cases := []struct {
		size, min, wantSize int64
		wantParts           int
	}{
		{0, 16 * mib, 16 * mib, 1},
		{40 * mib, 16 * mib, 16 * mib, 3},
		{12 * mib, 1, 5 * mib, 3}, // never below S3's 5 MiB minimum
		{s3x.MaxObject, 16 * mib, 525 * mib, 9987},
	}
	for _, c := range cases {
		ps, n := s3x.PartSize(c.size, c.min)
		if ps != c.wantSize || n != c.wantParts {
			t.Errorf("PartSize(%d, %d) = %d, %d; want %d, %d", c.size, c.min, ps, n, c.wantSize, c.wantParts)
		}
		if n > s3x.MaxParts {
			t.Errorf("PartSize(%d) needs %d parts", c.size, n)
		}
	}
}
