-- API keys gain an optional expiry, a read-only flag, and a hint (the last
-- four characters) so a key can be recognised without storing it.
ALTER TABLE "ApiKey" ADD COLUMN IF NOT EXISTS "expiresAt" TIMESTAMP(3);
ALTER TABLE "ApiKey" ADD COLUMN IF NOT EXISTS "readOnly" BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE "ApiKey" ADD COLUMN IF NOT EXISTS "hint" TEXT;
ALTER TYPE "AuditAction" ADD VALUE IF NOT EXISTS 'API_KEY_UPDATE';
ALTER TYPE "AuditAction" ADD VALUE IF NOT EXISTS 'API_KEY_REGENERATE';
