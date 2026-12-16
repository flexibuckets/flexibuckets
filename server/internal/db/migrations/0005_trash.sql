-- Trash: deleting a file or folder hides it instead of deleting its objects.
-- Every row of a trashed subtree is marked, so live queries only need
-- "trashedAt" IS NULL. "trashRootId" is the item the user deleted; restoring
-- or purging it acts on the rows that share it. Objects are deleted when the
-- item is purged (by hand, or after TRASH_RETENTION).
--
-- v1 does not know these columns: if you go back to v1, trashed items show
-- up again as ordinary files and folders.
ALTER TABLE "File"
    ADD COLUMN IF NOT EXISTS "trashedAt" TIMESTAMP(3),
    ADD COLUMN IF NOT EXISTS "trashedById" TEXT,
    ADD COLUMN IF NOT EXISTS "trashRootId" TEXT;
ALTER TABLE "Folder"
    ADD COLUMN IF NOT EXISTS "trashedAt" TIMESTAMP(3),
    ADD COLUMN IF NOT EXISTS "trashedById" TEXT,
    ADD COLUMN IF NOT EXISTS "trashRootId" TEXT;

CREATE INDEX IF NOT EXISTS "File_trashRootId_idx" ON "File"("trashRootId") WHERE "trashRootId" IS NOT NULL;
CREATE INDEX IF NOT EXISTS "Folder_trashRootId_idx" ON "Folder"("trashRootId") WHERE "trashRootId" IS NOT NULL;
-- The trash listing and the purge sweep: only the deleted items themselves.
CREATE INDEX IF NOT EXISTS "File_trash_roots_idx" ON "File"("s3CredentialId", "trashedAt") WHERE "trashRootId" = "id";
CREATE INDEX IF NOT EXISTS "Folder_trash_roots_idx" ON "Folder"("s3CredentialId", "trashedAt") WHERE "trashRootId" = "id";

ALTER TYPE "AuditAction" ADD VALUE IF NOT EXISTS 'FILE_TRASH';
ALTER TYPE "AuditAction" ADD VALUE IF NOT EXISTS 'FILE_RESTORE';
ALTER TYPE "AuditAction" ADD VALUE IF NOT EXISTS 'FOLDER_TRASH';
ALTER TYPE "AuditAction" ADD VALUE IF NOT EXISTS 'FOLDER_RESTORE';
