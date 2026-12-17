# Mobile app: pairing and browsing (M1 + M2)

Status: draft for approval · 2026-12-17

## Why

FlexiBuckets is a self-hosted Drive/OneDrive replacement on the user's own S3 buckets. Phase 5 adds phone apps (see [the mobile plan](../../mobile-app-plan.md)). This first slice gives an Android phone a safe connection to the user's server and lets it browse and download files. Backup from the phone comes next (M3), on top of this connection.

## Decisions already made

- Start with pairing (M1) and read-only browsing (M2). The phone feasibility spikes (M0) wait until a phone is connected to this PC.
- Android only for now. iOS later.
- Builds use a local Android SDK on this PC and install over USB.

## Goals

1. Pair a phone with a FlexiBuckets server by scanning a QR code on the web Devices page, or by typing the server address and code.
2. Keep the device token in Android Keystore-backed storage. Detect revocation and send the user back to pairing.
3. Browse buckets and folders the user can read, with paging, empty and error states.
4. Download a file and open it or pass it to the Android share sheet. Bytes come straight from S3 through a short-lived signed URL.
5. Reading is off by default for every device. The owner turns it on per device on the web Devices page.

## Non-goals

- Uploads and backup from the phone (M3). Background work (M4).
- iOS builds.
- Changing files from the phone: no rename, move, delete or share links.
- Offline copies or caching beyond the file being opened.

## Anti-goals

- A desktop backup token must never gain read access silently. Existing devices stay write-only until their owner turns reading on.
- The token, signed URLs and file contents never appear in logs.

## Server changes (Go)

- **Migration 0014:** `fb_devices.can_read boolean NOT NULL DEFAULT false`.
- **Read grant:** `PATCH /api/v2/devices/{id}/read` with `{"canRead": bool}`. Session auth. Only the device's owner can change it, because it exposes only the owner's own files. Audited as `DEVICE_READ_GRANT` / `DEVICE_READ_REVOKE`. `GET /api/v2/devices` includes `canRead`.
- **Device endpoints** (Bearer `fbdev_…`):
  - `GET /api/v2/device/me`: id, name, platform, `canRead` and the owner's email. The app calls it on start to check the token is still valid.
  - `DELETE /api/v2/device/me`: the app's Disconnect revokes its own token. Audited `DEVICE_REVOKED`.
  - `GET /api/v2/device/browse/buckets`: buckets the owner can read, with id, name and permission.
  - `GET /api/v2/device/browse/buckets/{id}?folder=&cursor=&limit=`: one folder's listing, from the same `files.Service.List` the web uses. `folder` is a folder ID, empty for the bucket root. The response is the web's `Listing` unchanged: bucket, folder, `path` crumbs (with IDs), folders, one page of files and `next` cursor.
  - `POST /api/v2/device/browse/files/{id}/download`: signed GET URL from `files.Service.DownloadURL`. Audited `FILE_DOWNLOAD` with the device as actor.
- "Can read" means READ_ONLY or higher, as `buckets.List` and `buckets.Conn` already resolve it. That includes team buckets and is the same for admins as for anyone else. The `device()` middleware also loads `can_read`.
- The audit actor for device requests changes from "FlexiBuckets Desktop device {id}" to "FlexiBuckets {platform} device {id}", so mobile downloads are labelled as coming from Android.
- Pairing is unchanged: codes last 10 minutes and the pairing rate limit stays as it is. `GET /api/v2/health` isn't rate limited.
- Every browse request needs `can_read`, a non-revoked token and the owner's **current** bucket permission, checked on every call. Without `can_read` it gets 403 "Reading is turned off for this device".
- *My call:* the existing write scope (bucket + folder prefixes) limits only uploads. Reading follows the owner's bucket permissions. Reason: the scope was built to stop a backup client writing elsewhere, and reusing it for reads would hide files the owner can see on the web with no way to explain why.

## Web changes

- Devices page: each of your own devices gets a "Allow browsing from this device" switch, off by default.
- The pairing panel shows a QR code next to the text code. It encodes `flexibuckets://pair?server=<origin>&code=<code>`, where `<origin>` is the address the web app is open at. The address is printed under the QR code so the user can see what the phone will connect to. *My call:* the page's origin, not `PUBLIC_URL`, because it's the address the user has just reached the server at, and the app shows and confirms it before pairing anyway.

## Mobile app (`mobile/`)

- Expo (latest SDK at build time) with Expo Router and TypeScript. It's built as a development build with `expo run:android`, so the native modules needed later (M3, M4) drop in without changing the setup.
- Libraries: `expo-secure-store` (token), `expo-camera` (QR), `expo-file-system` + `expo-sharing` (download, open, share), TanStack Query (requests and paging).
- Screens:
  1. **Connect.** Scan QR, or type the server address and code. The app calls `GET /api/v2/health`, shows "FlexiBuckets {version} at {host}" and asks the user to confirm before pairing.
  2. **Buckets.** Lists readable buckets. If reading is off, the app says how to turn it on from the web Devices page.
  3. **Folder.** Folders, then files by name, loading more on scroll. Pull to refresh. Tapping a file downloads it with a progress bar, then offers Open and Share.
  4. **Settings.** Server, device name, account email, Disconnect.
- Server address: HTTPS is required. *My call:* plain HTTP is allowed only for private-network addresses (10.x, 172.16–31.x, 192.168.x, `.local`, localhost), behind a warning, because homelab servers are a core use. Android's cleartext setting allows exactly that.
- Device name defaults to the phone model, for example "Pixel 8", and can be edited before pairing. Platform is `android`.
- *My call:* downloads go straight from the phone to S3, the same as on the web, so the bucket's S3 endpoint must be reachable from the phone. There is no fallback that passes the file through the server. If the download can't connect, the app says "Can't reach this bucket's storage from this phone" and shows the storage host. The app allows cleartext HTTP in its network settings, because Android can't list IP ranges there. The private-network HTTP rule is enforced in app code for the server address only; signed S3 URLs are used as the server gives them.
- Downloads go to the app's cache folder. The app deletes a file when the next download starts and when the app starts, so at most one downloaded file is kept. No size limit; free space is checked against the file size first.
- Only a 401 whose message is "Device token is invalid or revoked" clears the token. Any other 401 is shown as an error with Retry. A 403 because reading was turned off returns to the Buckets screen, which explains how to turn it back on.
- After the token is cleared, the app returns to Connect with "This device was disconnected".
- Theme: Paper (light) and Studio (dark) colours from the web app, following the phone's light or dark setting.

## Testing

- **Go:** device read endpoints against Postgres: read off, read on, revoked token, another user's bucket or file id, a READ_ONLY team bucket, a bucket the owner has lost access to, paging cursor, and that a desktop device with no grant gets 403.
- **Web:** Vitest for the switch and the QR value.
- **Mobile:** Jest (`jest-expo`) for the API client, address validation (HTTPS, private-network HTTP), QR link parsing and 401 handling.
- **By hand on your Android phone:**
  - scan a QR code and pair;
  - restart the app;
  - browse with reading off, then on;
  - download and share a file;
  - revoke on the web, and see the app return to Connect.

## Left to the builder

Screen layout details, icons, list row design and loading states, using the web app's tokens.
