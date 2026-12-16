package files_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/flexibuckets/flexibuckets/server/internal/files"
)

func names[T any](items []T, name func(T) string) []string {
	out := []string{}
	for _, i := range items {
		out = append(out, name(i))
	}
	return out
}

func (e *pgEnv) liveNames(folder *string) []string {
	e.t.Helper()
	l, err := e.svc.List(e.ctx, "alice", e.bucket, folder, "", 0)
	if err != nil {
		e.t.Fatal(err)
	}
	out := names(l.Folders, func(f files.Folder) string { return f.Name + "/" })
	return append(out, names(l.Files, func(f files.File) string { return f.Name })...)
}

func (e *pgEnv) trash(user string) []files.TrashItem {
	e.t.Helper()
	l, err := e.svc.ListTrash(e.ctx, user, e.bucket, "", 0)
	if err != nil {
		e.t.Fatal(err)
	}
	return l.Items
}

func join(s []string) string { return strings.Join(s, ",") }

func TestTrashAndRestore(t *testing.T) {
	e := newPG(t, files.Options{PublicURL: "https://drive.example"})
	c := e.client()
	docs, _, _ := e.svc.EnsureFolder(e.ctx, alice, e.bucket, nil, "Docs")
	a := e.mustUpload(alice, &docs.ID, "a.txt", "aaaa")
	e.mustUpload(alice, &docs.ID, "b.txt", "bb")
	total := e.userTotal("alice")

	share := c.json(aliceKey, "PUT", "/api/v2/files/"+a.ID+"/share", nil, 200)["share"].(map[string]any)["token"].(string)

	// Deleting hides the file but keeps its object and the storage it uses.
	del := c.json(aliceKey, "DELETE", "/api/v2/files/"+a.ID, nil, 200)
	if del["trashed"] != true || del["purgeAt"] == nil {
		t.Fatalf("delete = %v", del)
	}
	if got := join(e.liveNames(&docs.ID)); got != "b.txt" {
		t.Fatalf("listing = %s", got)
	}
	if res, _ := e.svc.Search(e.ctx, "alice", e.bucket, "a.txt"); len(res.Files) != 0 {
		t.Fatalf("search finds trashed file: %+v", res.Files)
	}
	if _, err := e.svc.DownloadURL(e.ctx, alice, a.ID, false); !errors.Is(err, files.ErrNotFound) {
		t.Fatalf("download trashed: %v", err)
	}
	if !e.s3.has(a.Key) || e.userTotal("alice") != total || e.folderSize(docs.ID) != 2 {
		t.Fatalf("after trash: object %v, total %s (was %s), folder %d", e.s3.has(a.Key), e.userTotal("alice"), total, e.folderSize(docs.ID))
	}
	c.json("", "GET", "/api/v2/public/shares/"+share, nil, 404)

	items := e.trash("alice")
	if len(items) != 1 || items[0].Name != "a.txt" || items[0].Size != 4 || len(items[0].RestoreTo) != 1 ||
		items[0].RestoreTo[0].Name != "Docs" || items[0].TrashedBy.Name != "Alice" {
		t.Fatalf("trash = %+v", items)
	}
	if d := items[0].PurgeAt.Sub(items[0].TrashedAt); d != 30*24*time.Hour {
		t.Fatalf("purge in %v", d)
	}

	// The name is free again, but the object key is not.
	again := e.mustUpload(alice, &docs.ID, "a.txt", "new!")
	if again.Name != "a.txt" || again.Key == a.Key {
		t.Fatalf("re-upload = %+v", again)
	}
	// Restoring finds the name taken and picks another; the link works again.
	r := c.json(aliceKey, "POST", "/api/v2/trash/files/"+a.ID+"/restore", nil, 200)
	if r["file"].(map[string]any)["name"] != "a (1).txt" {
		t.Fatalf("restore = %v", r)
	}
	if got := join(e.liveNames(&docs.ID)); got != "a (1).txt,a.txt,b.txt" || e.folderSize(docs.ID) != 10 {
		t.Fatalf("after restore: %s, size %d", got, e.folderSize(docs.ID))
	}
	c.json("", "GET", "/api/v2/public/shares/"+share, nil, 200)
	if len(e.trash("alice")) != 0 {
		t.Fatal("trash not empty after restore")
	}
	c.json(aliceKey, "POST", "/api/v2/trash/files/"+a.ID+"/restore", nil, 404)
}

func TestTrashFolders(t *testing.T) {
	e := newPG(t, files.Options{})
	trip, _, _ := e.svc.EnsureFolder(e.ctx, alice, e.bucket, nil, "Trip")
	day, _, _ := e.svc.EnsureFolder(e.ctx, alice, e.bucket, &trip.ID, "Day 1")
	photo := e.mustUpload(alice, &day.ID, "p.jpg", "PPPP")
	early := e.mustUpload(alice, &trip.ID, "early.txt", "ee")
	e.mustUpload(alice, nil, "root.txt", "r")

	// A file deleted on its own first, then the whole folder.
	if _, err := e.svc.DeleteFile(e.ctx, alice, early.ID, false); err != nil {
		t.Fatal(err)
	}
	// An upload into the folder is still running when it goes.
	up, err := e.svc.StartUpload(e.ctx, alice, e.bucket, files.UploadInput{FolderID: &day.ID, Name: "late.txt", Size: 3})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.DeleteFolder(e.ctx, alice, trip.ID, false); err != nil {
		t.Fatal(err)
	}
	e.s3.put(up.Key, "lat")
	late, err := e.svc.CompleteUpload(e.ctx, alice, up.ID)
	if err != nil {
		t.Fatalf("upload into trashed folder: %v", err)
	}
	for _, id := range []string{photo.ID, late.ID} {
		if _, err := e.svc.GetFile(e.ctx, "alice", id); !errors.Is(err, files.ErrNotFound) {
			t.Fatalf("file in trashed folder still visible: %v", err)
		}
	}
	if _, err := e.svc.GetFolder(e.ctx, "alice", day.ID); !errors.Is(err, files.ErrNotFound) {
		t.Fatalf("subfolder still visible: %v", err)
	}
	if got := join(e.liveNames(nil)); got != "root.txt" {
		t.Fatalf("root = %s", got)
	}
	items := e.trash("alice")
	if len(items) != 2 || items[0].Name != "Trip" || items[0].Files != 2 || items[0].Size != 7 || items[1].Name != "early.txt" {
		t.Fatalf("trash = %+v", items)
	}
	// Its folder is in the trash, so the early file would go to the root.
	if len(items[1].RestoreTo) != 0 {
		t.Fatalf("restoreTo = %+v", items[1].RestoreTo)
	}
	// Moving or uploading into a trashed folder is refused.
	if _, err := e.svc.StartUpload(e.ctx, alice, e.bucket, files.UploadInput{FolderID: &day.ID, Name: "x", Size: 1}); !errors.Is(err, files.ErrNotFound) {
		t.Fatalf("upload into trash: %v", err)
	}

	// Import neither re-imports trashed objects nor files things into the
	// trashed folder.
	e.s3.put("Trip/new.txt", "nn")
	rep, err := e.svc.Import(e.ctx, alice, e.bucket)
	if err != nil || rep.Files != 1 || rep.Folders != 1 {
		t.Fatalf("import = %+v, %v", rep, err)
	}
	if got := join(e.liveNames(nil)); got != "Trip/,root.txt" {
		t.Fatalf("root after import = %s", got)
	}

	// Restoring the folder: the live "Trip" now holds the name.
	res, err := e.svc.Restore(e.ctx, alice, files.KindFolder, trip.ID)
	if err != nil || res.Folder.Name != "Trip (1)" || res.Folder.Size != 7 {
		t.Fatalf("restore folder = %+v, %v", res.Folder, err)
	}
	if got := join(e.liveNames(&day.ID)); got != "late.txt,p.jpg" {
		t.Fatalf("restored subfolder = %s", got)
	}
	if got := join(e.liveNames(&trip.ID)); got != "Day 1/" {
		t.Fatalf("restored folder = %s (early.txt stays in the trash)", got)
	}
	if res, err := e.svc.Restore(e.ctx, alice, files.KindFile, early.ID); err != nil || res.File.FolderID == nil || *res.File.FolderID != trip.ID {
		t.Fatalf("restore early file = %+v, %v", res.File, err)
	}
}

func TestTrashPermissionsAndPurge(t *testing.T) {
	e := newPG(t, files.Options{})
	c := e.client()
	docs, _, _ := e.svc.EnsureFolder(e.ctx, alice, e.bucket, nil, "Docs")
	mine := e.mustUpload(alice, &docs.ID, "alice.txt", "aaaa")
	his := e.mustUpload(bob, &docs.ID, "bob.txt", "bbb")

	if _, err := e.svc.DeleteFile(e.ctx, alice, mine.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.DeleteFile(e.ctx, bob, his.ID, false); err != nil {
		t.Fatal(err)
	}
	// Bob (read-write) sees what he deleted; Alice (full access) sees all.
	if got := join(names(e.trash("bob"), func(i files.TrashItem) string { return i.Name })); got != "bob.txt" {
		t.Fatalf("bob's trash = %s", got)
	}
	if len(e.trash("alice")) != 2 {
		t.Fatal("alice should see both")
	}
	if _, err := e.svc.Restore(e.ctx, bob, files.KindFile, mine.ID); !errors.Is(err, files.ErrForbidden) {
		t.Fatalf("bob restoring alice's file: %v", err)
	}
	if _, err := e.svc.ListTrash(e.ctx, "carol", e.bucket, "", 0); !errors.Is(err, files.ErrNotFound) {
		t.Fatalf("stranger listing trash: %v", err)
	}
	if w := c.do(bobKey, "DELETE", "/api/v2/buckets/"+e.bucket+"/trash", nil); w.Code != 403 {
		t.Fatalf("bob emptying trash = %d", w.Code)
	}
	// Bob deletes his own for good.
	if w := c.do(bobKey, "DELETE", "/api/v2/trash/files/"+his.ID, nil); w.Code != 200 || e.s3.has(his.Key) || e.userTotal("bob") != "0" {
		t.Fatalf("bob purge = %d %s, total %s", w.Code, w.Body, e.userTotal("bob"))
	}

	// After the retention period the sweep purges the rest.
	old := e.mustUpload(alice, nil, "old.txt", "ooo")
	if _, err := e.svc.DeleteFile(e.ctx, alice, old.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE "File" SET "trashedAt" = "trashedAt" - interval '31 days' WHERE "id" = $1`, mine.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := e.svc.PurgeExpired(e.ctx); err != nil || n != 1 || e.s3.has(mine.Key) || !e.s3.has(old.Key) {
		t.Fatalf("purge expired = %d, %v", n, err)
	}
	if e.userTotal("alice") != "3" {
		t.Fatalf("alice total = %s", e.userTotal("alice"))
	}

	// Emptying the trash deletes what is left.
	b := c.json(aliceKey, "DELETE", "/api/v2/buckets/"+e.bucket+"/trash", nil, 200)
	if b["items"] != float64(1) || e.s3.has(old.Key) || e.userTotal("alice") != "0" {
		t.Fatalf("empty = %v, total %s", b, e.userTotal("alice"))
	}
	acts := join(e.auditActions())
	for _, a := range []string{"FILE_TRASH", "FILE_DELETE"} {
		if !strings.Contains(acts, a) {
			t.Errorf("audit missing %s: %s", a, acts)
		}
	}
}

func TestTrashOff(t *testing.T) {
	e := newPG(t, files.Options{TrashRetention: -1})
	f := e.mustUpload(alice, nil, "gone.txt", "g")
	res, err := e.svc.DeleteFile(e.ctx, alice, f.ID, false)
	if err != nil || res.Trashed || res.DeletedFiles != 1 || e.s3.has(f.Key) {
		t.Fatalf("delete with trash off = %+v, %v", res, err)
	}
	if len(e.trash("alice")) != 0 {
		t.Fatal("trash should be empty")
	}
}
