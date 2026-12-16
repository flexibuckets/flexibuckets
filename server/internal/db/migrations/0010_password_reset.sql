-- Password reset by email (new in v2; v1 had none). Only a hash of each
-- link's token is stored.
CREATE TABLE IF NOT EXISTS fb_password_resets (
    id         text PRIMARY KEY, -- sha256 hex of the token
    user_id    text NOT NULL REFERENCES "User"("id") ON DELETE CASCADE,
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS fb_password_resets_user ON fb_password_resets (user_id);

ALTER TYPE "AuditAction" ADD VALUE IF NOT EXISTS 'USER_PASSWORD_RESET';
ALTER TYPE "AuditAction" ADD VALUE IF NOT EXISTS 'USER_PASSWORD_CHANGE';
ALTER TYPE "AuditAction" ADD VALUE IF NOT EXISTS 'SETTINGS_UPDATE';
