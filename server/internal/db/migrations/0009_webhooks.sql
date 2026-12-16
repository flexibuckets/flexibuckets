-- Webhooks in v2 deliver through a queue with retries and a delivery log.
-- v1's "Webhook" rows keep working as they are.

-- v2 sends events for more of what it audits. Each webhook subscribes to
-- the events it wants, so existing webhooks get none of these unasked.
ALTER TYPE "WebhookEvent" ADD VALUE IF NOT EXISTS 'FILE_TRASH';
ALTER TYPE "WebhookEvent" ADD VALUE IF NOT EXISTS 'FILE_RESTORE';
ALTER TYPE "WebhookEvent" ADD VALUE IF NOT EXISTS 'FILE_RENAME';
ALTER TYPE "WebhookEvent" ADD VALUE IF NOT EXISTS 'FILE_MOVE';
ALTER TYPE "WebhookEvent" ADD VALUE IF NOT EXISTS 'FOLDER_TRASH';
ALTER TYPE "WebhookEvent" ADD VALUE IF NOT EXISTS 'FOLDER_RESTORE';
ALTER TYPE "WebhookEvent" ADD VALUE IF NOT EXISTS 'FOLDER_RENAME';
ALTER TYPE "WebhookEvent" ADD VALUE IF NOT EXISTS 'FOLDER_MOVE';
ALTER TYPE "WebhookEvent" ADD VALUE IF NOT EXISTS 'FOLDER_UNSHARE';
ALTER TYPE "WebhookEvent" ADD VALUE IF NOT EXISTS 'BUCKET_UPDATE';
ALTER TYPE "WebhookEvent" ADD VALUE IF NOT EXISTS 'SHARE_DOWNLOAD';
ALTER TYPE "AuditAction" ADD VALUE IF NOT EXISTS 'WEBHOOK_UPDATED';

CREATE TABLE IF NOT EXISTS fb_webhook_deliveries (
    id              text PRIMARY KEY,
    webhook_id      text NOT NULL REFERENCES "Webhook"("id") ON DELETE CASCADE,
    event           text NOT NULL,
    data            jsonb NOT NULL,
    -- pending, delivered, failed (out of attempts) or cancelled (webhook
    -- turned off before it went out)
    status          text NOT NULL DEFAULT 'pending',
    attempts        integer NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NOT NULL,
    locked_until    timestamptz,
    last_status     integer,
    last_error      text,
    created_at      timestamptz NOT NULL,
    delivered_at    timestamptz
);
CREATE INDEX IF NOT EXISTS fb_webhook_deliveries_due ON fb_webhook_deliveries (next_attempt_at) WHERE status = 'pending';
CREATE INDEX IF NOT EXISTS fb_webhook_deliveries_hook ON fb_webhook_deliveries (webhook_id, created_at DESC);
