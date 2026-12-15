-- v2 lets owners edit a connected bucket's endpoint, region or keys.
-- (ADD VALUE is allowed inside a transaction on Postgres 12+.)
ALTER TYPE "AuditAction" ADD VALUE IF NOT EXISTS 'BUCKET_UPDATE';
