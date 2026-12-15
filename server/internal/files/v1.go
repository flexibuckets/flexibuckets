package files

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/flexibuckets/flexibuckets/server/internal/httpx"
)

// v1 public API (API-key clients): same paths, request and response shapes.
// Access follows v2's rules, so team members can use these on shared buckets.

var timeZero time.Time

func (h *Handler) v1Routes(r func(string, http.HandlerFunc)) {
	r("GET /api/v1/buckets/{id}/files", h.v1BucketFiles)
	r("POST /api/v1/files/upload-request", h.v1UploadRequest)
	r("POST /api/v1/files/upload-complete", h.v1UploadComplete)
	r("PATCH /api/v1/files/{id}", h.v1RenameFile)
	r("DELETE /api/v1/files/{id}", h.v1DeleteFile)
	r("GET /api/v1/files/{id}/download", h.v1Download)
	r("POST /api/v1/folders", h.v1FindOrCreateFolder)
	r("PATCH /api/v1/folders/{id}", h.v1RenameFolder)
	r("DELETE /api/v1/folders/{id}", h.v1DeleteFolder)
}

type v1Shared struct {
	IsShared  bool    `json:"isShared"`
	SharedURL *string `json:"sharedUrl"`
}

func v1Share(s *Share) v1Shared {
	if s == nil {
		return v1Shared{}
	}
	return v1Shared{IsShared: true, SharedURL: &s.Token}
}

func (h *Handler) v1BucketFiles(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := h.actor(r).UserID
	folderID := optionalQuery(r, "folderId")
	search := strings.ToLower(r.URL.Query().Get("search"))

	// v1 returned the whole folder at once; page through it (bounded).
	var all Listing
	cursor := ""
	for i := 0; i < 10; i++ {
		l, err := h.svc.List(ctx, userID, r.PathValue("id"), folderID, cursor, maxPage)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				httpx.Error(w, http.StatusNotFound, "Bucket not found")
				return
			}
			h.fail(w, err)
			return
		}
		if i == 0 {
			all = l
		} else {
			all.Files = append(all.Files, l.Files...)
		}
		if cursor = l.Next; cursor == "" {
			break
		}
	}

	type v1File struct {
		ID        string    `json:"id"`
		Name      string    `json:"name"`
		Type      string    `json:"type"`
		Size      string    `json:"size"`
		S3Key     string    `json:"s3Key"`
		FolderID  *string   `json:"folderId"`
		CreatedAt time.Time `json:"createdAt"`
		UpdatedAt time.Time `json:"updatedAt"`
		v1Shared
	}
	type v1Folder struct {
		ID        string    `json:"id"`
		Name      string    `json:"name"`
		Size      string    `json:"size"`
		ParentID  *string   `json:"parentId"`
		CreatedAt time.Time `json:"createdAt"`
		UpdatedAt time.Time `json:"updatedAt"`
		v1Shared
	}
	match := func(s ...string) bool {
		if search == "" {
			return true
		}
		for _, v := range s {
			if strings.Contains(strings.ToLower(v), search) {
				return true
			}
		}
		return false
	}
	files := []v1File{}
	for _, f := range all.Files {
		if match(f.Name, f.Type) {
			files = append(files, v1File{f.ID, f.Name, f.Type, fmt.Sprint(f.Size), f.Key, f.FolderID, f.CreatedAt, f.UpdatedAt, v1Share(f.Share)})
		}
	}
	folders := []v1Folder{}
	for _, f := range all.Folders {
		if match(f.Name) {
			folders = append(folders, v1Folder{f.ID, f.Name, fmt.Sprint(f.Size), f.ParentID, f.CreatedAt, f.UpdatedAt, v1Share(f.Share)})
		}
	}
	// v1 ordered by most recently updated.
	sort.SliceStable(files, func(i, j int) bool { return files[i].UpdatedAt.After(files[j].UpdatedAt) })
	sort.SliceStable(folders, func(i, j int) bool { return folders[i].UpdatedAt.After(folders[j].UpdatedAt) })
	httpx.JSON(w, http.StatusOK, map[string]any{"files": files, "folders": folders})
}

func (h *Handler) v1UploadRequest(w http.ResponseWriter, r *http.Request) {
	var in struct {
		FileName       string  `json:"fileName"`
		FileSize       int64   `json:"fileSize"`
		ContentType    string  `json:"contentType"`
		FolderID       *string `json:"folderId"`
		S3CredentialID string  `json:"s3CredentialId"`
	}
	if !httpx.Decode(w, r, &in, maxBody) {
		return
	}
	if in.FileName == "" || in.FileSize <= 0 || in.ContentType == "" {
		httpx.Error(w, http.StatusBadRequest, "Missing fields: fileName, fileSize, contentType")
		return
	}
	if in.FolderID != nil && *in.FolderID == "" {
		in.FolderID = nil
	}
	if in.FolderID == nil && in.S3CredentialID == "" {
		httpx.Error(w, http.StatusBadRequest, "Either folderId or s3CredentialId is required")
		return
	}
	ctx := r.Context()
	act := h.actor(r)
	bucketID := in.S3CredentialID
	if in.FolderID != nil {
		// v1 took the bucket from the folder.
		f, err := h.svc.GetFolder(ctx, act.UserID, *in.FolderID)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				httpx.Error(w, http.StatusNotFound, "Folder not found or access denied")
				return
			}
			h.fail(w, err)
			return
		}
		bucketID = f.BucketID
	}
	if in.FileSize > maxSinglePut {
		httpx.Error(w, http.StatusBadRequest, "Files over 5 GiB need the v2 multipart upload API (POST /api/v2/buckets/{id}/uploads)")
		return
	}
	u, err := h.svc.StartUpload(ctx, act, bucketID, UploadInput{FolderID: in.FolderID, Name: in.FileName, Size: in.FileSize,
		Type: in.ContentType, OnConflict: ConflictFail, single: true})
	if err != nil {
		var nt *NameTakenError
		switch {
		case errors.As(err, &nt):
			httpx.Error(w, http.StatusConflict, fmt.Sprintf("File '%s' already exists at this path. Rename or delete the existing one.", in.FileName))
		case errors.Is(err, ErrNotFound):
			httpx.Error(w, http.StatusNotFound, "S3 credentials not found or access denied")
		default:
			h.fail(w, err)
		}
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]string{"uploadUrl": u.URL, "fileId": u.FileID, "s3Key": u.Key})
}

func (h *Handler) v1UploadComplete(w http.ResponseWriter, r *http.Request) {
	var in struct {
		FileID string `json:"fileId"`
	}
	if !httpx.Decode(w, r, &in, maxBody) {
		return
	}
	if in.FileID == "" {
		httpx.Error(w, http.StatusBadRequest, "Missing fileId")
		return
	}
	act := h.actor(r)
	f, err := h.svc.CompleteUploadByFile(r.Context(), act, in.FileID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			httpx.Error(w, http.StatusNotFound, "File not found")
			return
		}
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]string{"message": "Upload successfully completed", "fileId": f.ID})
}

func (h *Handler) v1NotFound(w http.ResponseWriter, err error, what string) {
	if errors.Is(err, ErrNotFound) {
		httpx.Error(w, http.StatusNotFound, what+" not found")
		return
	}
	h.fail(w, err)
}

func (h *Handler) v1RenameFile(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if !httpx.Decode(w, r, &in, maxBody) {
		return
	}
	if in.Name == "" {
		httpx.Error(w, http.StatusBadRequest, "Name is required")
		return
	}
	f, err := h.svc.UpdateFile(r.Context(), h.actor(r), r.PathValue("id"), FilePatch{Name: &in.Name})
	if err != nil {
		h.v1NotFound(w, err, "File")
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"id": f.ID, "name": f.Name, "updatedAt": f.UpdatedAt})
}

func (h *Handler) v1DeleteFile(w http.ResponseWriter, r *http.Request) {
	// v1 deleted at once; v2 moves it to the trash (unless the trash is off).
	if _, err := h.svc.DeleteFile(r.Context(), h.actor(r), r.PathValue("id"), false); err != nil {
		h.v1NotFound(w, err, "File")
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]string{"message": "File deleted successfully"})
}

func (h *Handler) v1Download(w http.ResponseWriter, r *http.Request) {
	d, err := h.svc.DownloadURL(r.Context(), h.actor(r), r.PathValue("id"), false)
	if err != nil {
		h.v1NotFound(w, err, "File")
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]string{"downloadUrl": d.URL, "fileName": d.Name})
}

// v1Folder is the Prisma Folder row v1 returned.
func v1FolderRow(f Folder) map[string]any {
	return map[string]any{"id": f.ID, "name": f.Name, "userId": f.UserID, "parentId": f.ParentID,
		"s3CredentialId": f.BucketID, "size": fmt.Sprint(f.Size), "isShared": f.Share != nil,
		"createdAt": f.CreatedAt, "updatedAt": f.UpdatedAt}
}

// v1FindOrCreateFolder returns the folder with that name under parentId,
// creating it if needed (v1's behaviour).
func (h *Handler) v1FindOrCreateFolder(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name           string  `json:"name"`
		S3CredentialID string  `json:"s3CredentialId"`
		ParentID       *string `json:"parentId"`
	}
	if !httpx.Decode(w, r, &in, maxBody) {
		return
	}
	if in.Name == "" || in.S3CredentialID == "" {
		httpx.Error(w, http.StatusBadRequest, "Missing fields: name, s3CredentialId")
		return
	}
	if in.ParentID != nil && *in.ParentID == "" {
		in.ParentID = nil
	}
	if _, err := CleanName(in.Name); err != nil {
		h.fail(w, err)
		return
	}
	f, _, err := h.svc.EnsureFolder(r.Context(), h.actor(r), in.S3CredentialID, in.ParentID, in.Name)
	if err != nil {
		h.v1NotFound(w, err, "Bucket")
		return
	}
	httpx.JSON(w, http.StatusOK, v1FolderRow(f))
}

func (h *Handler) v1RenameFolder(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if !httpx.Decode(w, r, &in, maxBody) {
		return
	}
	if in.Name == "" {
		httpx.Error(w, http.StatusBadRequest, "Name is required")
		return
	}
	f, err := h.svc.UpdateFolder(r.Context(), h.actor(r), r.PathValue("id"), FolderPatch{Name: &in.Name})
	if err != nil {
		h.v1NotFound(w, err, "Folder")
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"id": f.ID, "name": f.Name, "updatedAt": f.UpdatedAt})
}

func (h *Handler) v1DeleteFolder(w http.ResponseWriter, r *http.Request) {
	res, err := h.svc.DeleteFolder(r.Context(), h.actor(r), r.PathValue("id"), false)
	if err != nil {
		h.v1NotFound(w, err, "Folder")
		return
	}
	if len(res.Failed) > 0 {
		httpx.Error(w, http.StatusInternalServerError, "Failed to delete folder")
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]string{"message": "Folder deleted successfully"})
}

const maxSinglePut = 5 << 30

// CompleteUploadByFile completes the user's pending upload for a file id
// (v1 clients only know the file id).
func (s *Service) CompleteUploadByFile(ctx context.Context, act Actor, fileID string) (File, error) {
	ss, err := s.store.GetSessionByFile(ctx, fileID)
	if err != nil || ss.UserID != act.UserID {
		return File{}, ErrNotFound
	}
	return s.CompleteUpload(ctx, act, ss.ID)
}
