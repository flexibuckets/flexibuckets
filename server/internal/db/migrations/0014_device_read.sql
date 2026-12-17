-- Reading a bucket from a paired device is opt-in per device, and off for existing devices.
ALTER TABLE fb_devices ADD COLUMN IF NOT EXISTS can_read boolean NOT NULL DEFAULT false;
ALTER TYPE "AuditAction" ADD VALUE IF NOT EXISTS 'DEVICE_READ_GRANT';
ALTER TYPE "AuditAction" ADD VALUE IF NOT EXISTS 'DEVICE_READ_REVOKE';
