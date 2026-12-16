-- Pairing codes and device tokens are stored as SHA-256 hashes only.
CREATE TABLE IF NOT EXISTS fb_devices (
    id text PRIMARY KEY,
    user_id text NOT NULL REFERENCES "User"(id) ON DELETE CASCADE ON UPDATE CASCADE,
    name text NOT NULL,
    platform text NOT NULL,
    token_hash text NOT NULL UNIQUE,
    scope jsonb,
    created_at timestamptz NOT NULL DEFAULT now(),
    last_seen_at timestamptz,
    revoked_at timestamptz
);
CREATE INDEX IF NOT EXISTS fb_devices_user ON fb_devices(user_id);
CREATE TABLE IF NOT EXISTS fb_device_pairings (
    code_hash text PRIMARY KEY,
    user_id text NOT NULL REFERENCES "User"(id) ON DELETE CASCADE ON UPDATE CASCADE,
    expires_at timestamptz NOT NULL
);
-- No row means unrestricted within the user's existing bucket permissions.
-- An empty array denies all device writes to this bucket.
CREATE TABLE IF NOT EXISTS fb_device_bucket_policies (
    bucket_id text PRIMARY KEY REFERENCES "S3Credential"(id) ON DELETE CASCADE ON UPDATE CASCADE,
    prefixes text[] NOT NULL
);
CREATE TABLE IF NOT EXISTS fb_device_uploads (
    upload_id text PRIMARY KEY REFERENCES fb_upload_sessions(id) ON DELETE CASCADE,
    device_id text NOT NULL REFERENCES fb_devices(id) ON DELETE CASCADE
);
ALTER TYPE "AuditAction" ADD VALUE IF NOT EXISTS 'DEVICE_PAIRED';
ALTER TYPE "AuditAction" ADD VALUE IF NOT EXISTS 'DEVICE_REVOKED';
ALTER TYPE "AuditAction" ADD VALUE IF NOT EXISTS 'DEVICE_POLICY_UPDATE';
