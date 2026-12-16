# FlexiBuckets Backup

The Wails desktop app copies selected local folders to buckets through the v2 server. Files go directly to S3 using short-lived presigned URLs. The app stores its device token in the operating system keychain and its backup checkpoints in SQLite under the user's configuration directory.

## Pair and back up

1. Sign in to the web app and open **Settings → Devices**.
2. Generate a pairing code. It can be used once and expires after ten minutes.
3. Open the desktop app, enter the server URL and code, and pair the device. Use HTTPS. Plain HTTP requires an explicit opt-in except on loopback.
4. Browse for a local folder, select a writable bucket, and enter an optional relative destination folder.
5. Use the tray menu to pause, resume, open the window, or quit. Preferences include an upload bandwidth limit and start on login.

An instance admin can restrict a device to selected buckets and folders. A personal bucket owner or a shared bucket's team owner or admin can set the bucket's approved folders. Both restrictions apply alongside the user's existing write access. Revoking a device blocks future API requests. Already issued presigned URLs can remain valid until they expire.

Backups are one-way. Local deletions and removed mappings leave remote files in place. Renaming a local file creates a backup at the new path and leaves the old copy. A changed file replaces the existing file at its destination when permissions allow. Pausing or quitting preserves checkpoints so multipart uploads can resume while the server's upload session remains valid. Expired sessions start again. Symbolic links and special files are skipped.

## Build

Use Go 1.26.6. The desktop module references the adjacent `server/` module and shares its sync engine.

```bash
cd desktop
mkdir -p build
go test ./...
go build -tags production -o build/flexibuckets-backup .
```

On Windows, use `GOARCH=amd64` or `GOARCH=arm64` and build with `-ldflags "-H=windowsgui"` and an `.exe` output name. The WebView2 runtime is required. On macOS, run `bash desktop/scripts/build-macos.sh` from the repository root to create a zipped application bundle under `desktop/build/`. The bundle is unsigned and unnotarized. Linux builds require GTK 4 and WebKitGTK 6 development packages and a working Secret Service for the keychain.

Regenerate the checked-in icons from `desktop/` with `go run ./tools/icon`. The desktop build workflow produces artifacts for Windows, macOS and Linux. Signing, notarization and installer distribution are separate release steps.

## Verification

Run `bash scripts/test/integration.sh` from the repository root for the disposable PostgreSQL and S3 integration suite. The engine tests cover interrupted uploads, restart, renames, deletions, empty files, file watching and a simulated file above 5 GiB. Before tagging a release, run a native soak on Windows and macOS and verify login startup, keychain access, tray behavior, network interruption and resume.

See the [macOS test guide](TESTING_MACOS.md) for build steps, a manual checklist and a report template to share with a Mac tester.
