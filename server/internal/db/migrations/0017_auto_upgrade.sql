-- Admins can let the updater install new stable releases at a set hour (UTC).
ALTER TABLE "settings" ADD COLUMN IF NOT EXISTS "autoUpgrade" boolean NOT NULL DEFAULT false;
ALTER TABLE "settings" ADD COLUMN IF NOT EXISTS "autoUpgradeHour" smallint NOT NULL DEFAULT 3;
ALTER TYPE "AuditAction" ADD VALUE IF NOT EXISTS 'SYSTEM_UPGRADE';
