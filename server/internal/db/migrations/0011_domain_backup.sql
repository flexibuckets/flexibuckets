-- Domain: v1 kept only the host name; v2 also keeps whether it is served
-- over HTTPS, for homelabs on plain http.
ALTER TABLE "settings" ADD COLUMN IF NOT EXISTS "domainHttps" boolean NOT NULL DEFAULT true;
-- When the domain changes, every bucket's CORS rule gets the new origin.
-- corsSyncedUrl is the URL last applied to all buckets without errors (a
-- start-up with a different URL syncs again); corsSync is the last run's
-- per-bucket result.
ALTER TABLE "settings" ADD COLUMN IF NOT EXISTS "corsSyncedUrl" text;
ALTER TABLE "settings" ADD COLUMN IF NOT EXISTS "corsSync" jsonb;

-- Backup import may move a user to the id it had in the backup (an admin
-- who registered on a fresh instance, then restores). v1's foreign keys
-- already follow id changes (Prisma's ON UPDATE CASCADE); make v2's do too.
ALTER TABLE auth_sessions DROP CONSTRAINT IF EXISTS auth_sessions_user_id_fkey,
    ADD CONSTRAINT auth_sessions_user_id_fkey FOREIGN KEY (user_id) REFERENCES "User"("id") ON DELETE CASCADE ON UPDATE CASCADE;
ALTER TABLE fb_upload_sessions DROP CONSTRAINT IF EXISTS fb_upload_sessions_user_id_fkey,
    ADD CONSTRAINT fb_upload_sessions_user_id_fkey FOREIGN KEY (user_id) REFERENCES "User"("id") ON DELETE CASCADE ON UPDATE CASCADE;
ALTER TABLE fb_password_resets DROP CONSTRAINT IF EXISTS fb_password_resets_user_id_fkey,
    ADD CONSTRAINT fb_password_resets_user_id_fkey FOREIGN KEY (user_id) REFERENCES "User"("id") ON DELETE CASCADE ON UPDATE CASCADE;

ALTER TYPE "AuditAction" ADD VALUE IF NOT EXISTS 'BACKUP_EXPORT';
ALTER TYPE "AuditAction" ADD VALUE IF NOT EXISTS 'BACKUP_IMPORT';
