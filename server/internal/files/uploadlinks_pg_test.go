package files_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/flexibuckets/flexibuckets/server/internal/files"
)

func (c client) publicPut(e *pgEnv, token, name, typ, content string, declared int) (map[string]any, int) {
	c.t.Helper()
	w := c.do("", "POST", "/api/v2/public/upload-links/"+token+"/uploads", map[string]any{"name": name, "type": typ, "size": declared})
	if w.Code != 201 {
		return nil, w.Code
	}
	var start struct {
		Upload struct{ ID, URL string } `json:"upload"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &start); err != nil || !strings.HasPrefix(start.Upload.URL, "fake://put/") {
		c.t.Fatalf("start = %s", w.Body)
	}
	e.s3.put(strings.TrimPrefix(start.Upload.URL, "fake://put/"), content)
	w = c.do("", "POST", "/api/v2/public/upload-links/"+token+"/uploads/"+start.Upload.ID+"/complete", nil)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return out, w.Code
}

func (e *pgEnv) liveFile(folderID, name string) files.File {
	e.t.Helper()
	l, err := e.svc.List(e.ctx, "alice", e.bucket, &folderID, "", 0)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, f := range l.Files {
		if f.Name == name {
			return f
		}
	}
	e.t.Fatalf("no %s", name)
	return files.File{}
}

func TestPublicUploadLinks(t *testing.T) {
	e := newPG(t, files.Options{PublicURL: "https://drive.example"})
	c := e.client()

	// Alice asks for files: two at most, 10 bytes each, PDFs and images.
	l := c.json(aliceKey, "POST", "/api/v2/buckets/"+e.bucket+"/upload-links", map[string]any{
		"folder": "Inbox/Forms", "maxFileSize": 10, "maxFileCount": 2, "allowedTypes": []string{".pdf", "image/*"},
	}, 201)["uploadLink"].(map[string]any)
	token := l["token"].(string)
	if l["url"] != "https://drive.example/u/"+token || l["status"] != "open" || l["folder"] != "Inbox/Forms" {
		t.Fatalf("link = %v", l)
	}

	// Visitors see the limits, nothing about the bucket.
	w := c.do("", "GET", "/api/v2/public/upload-links/"+token, nil)
	if w.Code != 200 || strings.Contains(w.Body.String(), e.bucket) || !strings.Contains(w.Body.String(), `"folder":"Forms"`) ||
		!strings.Contains(w.Body.String(), `"filesLeft":2`) {
		t.Fatalf("public info = %d %s", w.Code, w.Body)
	}

	// Checked before anything is signed.
	if _, code := c.publicPut(e, token, "run.exe", "", "x", 1); code != 400 {
		t.Fatalf("wrong type = %d", code)
	}
	if _, code := c.publicPut(e, token, "big.pdf", "", "x", 11); code != 413 {
		t.Fatalf("declared too big = %d", code)
	}

	// An upload lands in the folder as Alice's, and never overwrites.
	if out, code := c.publicPut(e, token, "scan.pdf", "", "12345", 5); code != 200 || out["file"].(map[string]any)["name"] != "scan.pdf" {
		t.Fatalf("upload = %d %v", code, out)
	}
	// Lying about the size: the object is checked and thrown away.
	if out, code := c.publicPut(e, token, "scan.pdf", "", strings.Repeat("x", 20), 5); code != 413 || out["code"] != "too_large" {
		t.Fatalf("real size over limit = %d %v", code, out)
	}
	if out, code := c.publicPut(e, token, "scan.pdf", "image/png", "png", 3); code != 200 || out["file"].(map[string]any)["name"] != "scan (1).pdf" {
		t.Fatalf("same name = %d %v", code, out)
	}
	forms, _, _ := e.svc.EnsureFolder(e.ctx, alice, e.bucket, nil, "Inbox/Forms")
	got := join(e.liveNames(&forms.ID))
	if got != "scan (1).pdf,scan.pdf" {
		t.Fatalf("folder = %s", got)
	}
	for _, k := range []string{"Inbox/Forms/scan.pdf"} {
		if !e.s3.has(k) {
			t.Fatalf("object %s missing", k)
		}
	}
	if f := e.liveFile(forms.ID, "scan.pdf"); f.UserID != "alice" || f.Size != 5 {
		t.Fatalf("recorded = %+v", f)
	}

	// Two files received: full.
	if out := c.json("", "GET", "/api/v2/public/upload-links/"+token, nil, 403); out["code"] != "limit_reached" {
		t.Fatalf("full = %v", out)
	}
	if mine := c.json(aliceKey, "GET", "/api/v2/upload-links", nil, 200)["uploadLinks"].([]any); mine[0].(map[string]any)["status"] != "full" ||
		mine[0].(map[string]any)["filesReceived"] != float64(2) {
		t.Fatalf("my links = %v", mine)
	}
	if !strings.Contains(join(e.auditActions()), "PUBLIC_UPLOAD_RECEIVED") {
		t.Fatalf("audit = %v", e.auditActions())
	}

	// v1's info endpoint keeps its shape.
	c.json(aliceKey, "PATCH", "/api/v2/upload-links/"+l["id"].(string), map[string]any{"maxFileCount": nil}, 200)
	v1 := c.json("", "GET", "/api/public-upload/info/"+token, nil, 200)
	if v1["currentFileCount"] != float64(2) || v1["maxFileSize"] != float64(10) || v1["isExpired"] != false || v1["allowedTypes"] != ".pdf,image/*" {
		t.Fatalf("v1 info = %v", v1)
	}

	// Turning it off: 410. Deleting it: 404.
	c.json(aliceKey, "PATCH", "/api/v2/upload-links/"+l["id"].(string), map[string]any{"disabled": true}, 200)
	if out := c.json("", "GET", "/api/v2/public/upload-links/"+token, nil, 410); out["code"] != "expired" {
		t.Fatalf("disabled = %v", out)
	}
	if w := c.do(bobKey, "DELETE", "/api/v2/upload-links/"+l["id"].(string), nil); w.Code != 404 {
		t.Fatalf("bob deleting alice's link = %d", w.Code)
	}
	if w := c.do(aliceKey, "DELETE", "/api/v2/upload-links/"+l["id"].(string), nil); w.Code != 204 {
		t.Fatalf("delete = %d", w.Code)
	}
	c.json("", "GET", "/api/v2/public/upload-links/"+token, nil, 404)
}

func TestUploadLinkLimitsInFlight(t *testing.T) {
	e := newPG(t, files.Options{})
	c := e.client()
	// Bob (read-write through the team) makes a link for one file.
	l := c.json(bobKey, "POST", "/api/v2/buckets/"+e.bucket+"/upload-links", map[string]any{"maxFileCount": 1, "maxFileSize": 0}, 201)["uploadLink"].(map[string]any)
	token := l["token"].(string)
	first := c.json("", "POST", "/api/v2/public/upload-links/"+token+"/uploads", map[string]any{"name": "a.txt", "size": 1}, 201)["upload"].(map[string]any)
	// The slot is taken while the first upload runs.
	if out := c.json("", "POST", "/api/v2/public/upload-links/"+token+"/uploads", map[string]any{"name": "b.txt", "size": 1}, 403); out["code"] != "limit_reached" {
		t.Fatalf("second while first runs = %v", out)
	}
	// Uploads are only reachable through their own link, and Bob can't
	// finish them through his own API.
	other := c.json(aliceKey, "POST", "/api/v2/buckets/"+e.bucket+"/upload-links", nil, 201)["uploadLink"].(map[string]any)["token"].(string)
	c.json("", "GET", "/api/v2/public/upload-links/"+other+"/uploads/"+first["id"].(string), nil, 404)
	c.json(bobKey, "POST", "/api/v2/uploads/"+first["id"].(string)+"/complete", nil, 404)
	// Giving up frees the slot.
	if w := c.do("", "DELETE", "/api/v2/public/upload-links/"+token+"/uploads/"+first["id"].(string), nil); w.Code != 204 {
		t.Fatalf("abort = %d", w.Code)
	}
	c.json("", "POST", "/api/v2/public/upload-links/"+token+"/uploads", map[string]any{"name": "b.txt", "size": 1}, 201)

	// The default folder, and the link dies with Bob's access.
	if l["folder"] != "public-uploads" || l["maxFileSize"] != float64(0) {
		t.Fatalf("defaults = %v", l)
	}
	if _, err := e.pool.Exec(e.ctx, `DELETE FROM "TeamMember" WHERE "userId" = 'bob'`); err != nil {
		t.Fatal(err)
	}
	c.json("", "GET", "/api/v2/public/upload-links/"+token, nil, 404)
	// Read-only access can't make links.
	if _, err := e.svc.CreateUploadLink(e.ctx, carol, e.bucket, files.UploadLinkInput{}); err == nil {
		t.Fatal("stranger made a link")
	}
}

func TestTypeAllowedRules(t *testing.T) {
	e := newPG(t, files.Options{})
	c := e.client()
	l := c.json(aliceKey, "POST", "/api/v2/buckets/"+e.bucket+"/upload-links", map[string]any{"allowedTypes": []string{"pdf", "video", "text/csv"}}, 201)["uploadLink"].(map[string]any)
	token := l["token"].(string)
	for name, want := range map[string]int{"a.PDF": 201, "clip.mp4": 201, "data.csv": 201, "x.png": 400, "noext": 400} {
		if w := c.do("", "POST", "/api/v2/public/upload-links/"+token+"/uploads", map[string]any{"name": name, "size": 1}); w.Code != want {
			t.Errorf("%s = %d, want %d: %s", name, w.Code, want, w.Body)
		}
	}
}
