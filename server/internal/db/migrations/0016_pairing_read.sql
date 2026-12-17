-- The owner chooses full app access when generating a code; the device gets it when it pairs.
ALTER TABLE fb_device_pairings ADD COLUMN IF NOT EXISTS can_read boolean NOT NULL DEFAULT false;
