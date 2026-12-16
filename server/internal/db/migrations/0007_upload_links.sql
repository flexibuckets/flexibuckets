-- Public upload links (v1's PublicUploadLink) now upload straight to S3
-- through the same upload sessions as signed-in users. A session started
-- through a link remembers it, to count files against the link's limit.
ALTER TABLE fb_upload_sessions ADD COLUMN IF NOT EXISTS public_link_id text
    REFERENCES "PublicUploadLink"("id") ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS fb_upload_sessions_link ON fb_upload_sessions (public_link_id) WHERE public_link_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS "PublicUploadLink_userId_idx" ON "PublicUploadLink"("userId");
