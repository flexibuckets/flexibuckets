-- Files and folders for v2.

-- v1 made File.s3Key unique across every bucket, so the same key in two
-- buckets (e.g. "photo.jpg") could not both be recorded. Keys only need to be
-- unique within one bucket. Existing rows are unique globally, so they are
-- unique per bucket too and this cannot fail on v1 data.
DROP INDEX IF EXISTS "File_s3Key_key";
CREATE UNIQUE INDEX IF NOT EXISTS "File_s3CredentialId_s3Key_key" ON "File"("s3CredentialId", "s3Key");

-- Listings are per bucket and folder, not per user.
CREATE INDEX IF NOT EXISTS "File_s3CredentialId_folderId_name_idx" ON "File"("s3CredentialId", "folderId", "name");
CREATE INDEX IF NOT EXISTS "Folder_s3CredentialId_parentId_name_idx" ON "Folder"("s3CredentialId", "parentId", "name");
-- Walking a folder's contents and subtree.
CREATE INDEX IF NOT EXISTS "File_folderId_idx" ON "File"("folderId");
CREATE INDEX IF NOT EXISTS "Folder_parentId_idx" ON "Folder"("parentId");

ALTER TYPE "AuditAction" ADD VALUE IF NOT EXISTS 'FOLDER_MOVE';

-- An upload in progress. The client sends bytes straight to S3 with presigned
-- URLs; the File row is only written once the object is confirmed there.
CREATE TABLE IF NOT EXISTS fb_upload_sessions (
    id            text PRIMARY KEY,
    user_id       text NOT NULL REFERENCES "User"("id") ON DELETE CASCADE,
    credential_id text NOT NULL REFERENCES "S3Credential"("id") ON DELETE CASCADE,
    folder_id     text REFERENCES "Folder"("id") ON DELETE CASCADE,
    file_id       text NOT NULL,           -- id the File row will get, or the file being replaced
    replace       boolean NOT NULL DEFAULT false,
    name          text NOT NULL,
    content_type  text NOT NULL,
    size          bigint NOT NULL,
    s3_key        text NOT NULL,
    multipart_id  text,                    -- S3 UploadId; null for a single PUT
    part_size     bigint NOT NULL DEFAULT 0,
    created_at    timestamptz NOT NULL DEFAULT now(),
    expires_at    timestamptz NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS fb_upload_sessions_key ON fb_upload_sessions (credential_id, s3_key);
CREATE INDEX IF NOT EXISTS fb_upload_sessions_folder_name ON fb_upload_sessions (credential_id, folder_id, name);
CREATE INDEX IF NOT EXISTS fb_upload_sessions_expires ON fb_upload_sessions (expires_at);
