# Backup and upload progress: design

Date: 2026-12-16. Status: built (commits 8f73b43..c57935e).

## Why

A tester on macOS reported three problems:
- The desktop app's activity list shows every file twice.
- Only about half of the files appear to upload.
- There is no way to see how far a backup has got.

Public upload links also show only a bare "Uploading 42%".

The owner also wants to see, from the web app, which device is backing up, from which folder, and how long it will take.

## Root cause of the "twice / half" bug

The engine in `server/internal/sync/client/engine.go` reports two events per file. It sends `Uploading` before the transfer and `Backed up` after it. The desktop UI in `desktop/frontend/app.js` lists every event and shows only the newest 30.

So each file takes two rows, and the 30 rows cover only about 15 files. That looks like "half" are uploading.

Nothing is uploaded twice. The device upload uses `ConflictReplace`, so a repeated upload replaces the file instead of copying it. The bug is in the display, not in the data, and Windows behaves the same way.

## Goals

1. **Desktop app:**
   - Show one activity row per file, updated in place as it moves from Uploading to Backed up or Failed.
   - Show a progress bar for the current file.
   - Show an overall bar for the current run: files done of total, bytes done of total, speed and time left.
   - Show the same short status in the tray tooltip.
2. **Public upload link page:**
   - Show a row per chosen file with a progress bar, percentage, speed and time left.
   - Show an overall bar across all chosen files.
3. **Web app:**
   - On the Devices page, each device shows live backup progress:
     - the source: device name, local folder → bucket / destination folder;
     - the current file;
     - files and bytes left;
     - speed and time left;
     - when it last reported.
   - While any device is backing up, a small banner in the app shell says so and links to the Devices page.

## Non-goals

- Storing progress history.
- Showing progress to anyone but the device's owner.
- Changing what gets uploaded.

## Design

**Engine (`server/internal/sync/client`):**
- Add a `Progress` value:
  - run totals: files and bytes discovered as needing upload in this scan;
  - files and bytes done;
  - the current file: path, mapping id, bytes sent and size;
  - speed as a moving average over about 5 seconds, and an ETA.
- `Put` reports bytes through a counting reader.
- Before uploading, a scan first counts the files that need uploading, using the same size/mtime/state check as `syncFile`. That gives real totals.
- `Engine.Progress()` returns a snapshot. Events stay as they are for errors.

**Desktop (`desktop/`):**
- `Snapshot` gains `progress`.
- The activity list keeps one entry per path: the latest status wins, and the newest are shown first.
- `app.js` renders a file bar and an overall bar, refreshing every second while uploading.

**Server (`server/internal/devices`):**
- New route `PUT /api/v2/device/progress`, called with the device token. The body holds:
  - state: idle, scanning, uploading, paused or error;
  - the mapping's local path, bucket id and prefix;
  - the current file, files and bytes done and total, speed, and ETA.
- The device sends it at most every 3 seconds while active. It keeps only the newest pending report, so the final idle or paused report is never dropped, and it retries a 429 once.
- The server keeps it **in memory only**, keyed by device id. There is no migration, and it is lost on restart, which is acceptable.
- `GET /api/v2/devices` includes `progress` (or null) for the caller's devices. Data older than 30 seconds is reported as stale.
- The request size is limited, and it is rate-limited like the other device routes.

**Web (`web/`):**
- The Devices page shows the progress block per device, with a bar. It polls every 3 seconds while any device is active, and every 30 seconds otherwise.
- The app shell shows a banner, "Backing up from <device> · 42% · 3 min left", linking to Devices. It appears only while a fresh, active progress exists.

**Public upload page (`web/src/features/public/pages.tsx`):**
- Track per-file bytes from `putWithProgress`.
- Show a list of rows with bars, using the same speed and ETA formatting as the main upload card (`formatBytes`, `formatDuration`).

## Testing

- **Engine:** progress totals and done counts after a scan with fake remote; the counting reader; the ETA calculation with an injected clock.
- **Desktop:** the activity is deduplicated per path (a Go unit test on the snapshot builder).
- **Server:** progress PUT and GET round trip, stale after 30 seconds, owner-only visibility, oversized body rejected.
- **Web:** the Devices page renders progress and the banner from mocked data; the public upload page shows per-file bars.
- **Manual:** the macOS tester re-runs `desktop/TESTING_MACOS.md` with a folder of about 50 files.
