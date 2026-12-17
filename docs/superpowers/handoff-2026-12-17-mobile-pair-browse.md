# Handoff: Android phone app, pairing and browsing

Branch: `feat/mobile-pair-browse`, 26 commits ahead of `origin/main`, not pushed. Updated 2026-12-17.

## What this branch does

Phase 5, first step: an Android app that pairs with a FlexiBuckets server and lets you browse your buckets and download files. Backing up from the phone comes later.

- Spec: `docs/superpowers/specs/2026-12-17-mobile-pair-browse-design.md`.
- Plan: `docs/superpowers/plans/2026-12-17-mobile-pair-browse.md`.
- Phone test checklist: `mobile/TESTING_ANDROID.md`.

| Part | Where | Status |
|---|---|---|
| Server: browsing is off per device until the owner turns it on; `GET`/`DELETE /api/v2/device/me` | `server/internal/devices`, migration `0014_device_read.sql` | done, reviewed |
| Server: read-only browse and download for devices | `server/internal/devices/browse.go` | done, reviewed |
| Web: Devices page shows a pairing QR code and "Allow browsing from this device" | `web/src/features/manage/devices.tsx` | done, reviewed |
| Web: Settings sections shown as tabs | `web/src/features/manage/settings.tsx` | done (`e8ba047`) |
| App: connect, QR scan, pair, bucket list, folders, download, open or share, Settings, disconnect | `mobile/` (Expo SDK 58) | done, reviewed |
| App icon: the cube mark from the restored logo | `mobile/assets/` | done (`6d4be68`) |
| Logo and EC2/HTTPS docs from `upgrade/docs-install-logo` | merge `9760caa` | merged |

Every task went through implement, review, fix and re-review. A final whole-branch review found no critical issues, and its fixes were re-reviewed.

## Latest commits

- `ae1399d`: a failed download now says whether storage refused it (for example an expired link), the file is missing, or storage can't be reached. Only the HTTP status is kept, never the signed URL.
- `f469a00`: opening a subfolder pushes a screen; tapping a parent in the breadcrumb goes back that many levels (`router.dismiss(levels)`) instead of stacking a copy.
- The handover commit adds `mobile/TESTING_ANDROID.md` (build guide for Windows and the 11 phone checks) and this handover.

The other uncommitted changes in that working tree (bucket sync in `server/`, `web/`, two docs pages, and `web/src/features/buckets/sync-dialog.tsx`) are separate work. Keep them out of this branch. Never commit `public/`.

## Checks

- Mobile: `cd mobile; bunx tsc --noEmit; bunx jest` gives 10 suites, 38 tests passing.
- Web: `cd web; bunx vitest run` gives 220 tests passing; `bunx tsc -b` is clean.
- Server: `bash scripts/test/integration.sh` passed for every package after the final fix wave. It wipes the database it points at, so only run it as is, or with `FB_TEST_DATABASE_URL` set to `localhost:55432`.

Verified on a real phone (vivo/iQOO, model I2212) against a test server:

1. Pairing by QR, and the app reopening straight to the bucket list.
2. Browsing off shows how to turn it on; after turning it on, buckets load.
3. A server without phone browsing (current `main`) shows "This server needs updating…".
4. Download of a 992,938-byte file arrives complete, and Open or share opens Android's share sheet.
5. Back from a folder goes up one level; the breadcrumb returns to the same bucket screen and Back then leaves the bucket.

Still to check on the phone: more than 500 files in a folder (paging), airplane mode during a download, browsing turned off during a download, revoke on the web, Disconnect from Settings, and opening a `flexibuckets://pair?...` link with the app closed. See `mobile/TESTING_ANDROID.md`, checks 5 and 7 to 11.

## How the phone build is set up on this PC

- Android SDK: `E:\Android\Sdk`. User `ANDROID_HOME` points there. Packages: platform-tools, platforms/android-37.0, build-tools/37.0.0, ndk/27.1.12297006, cmake/3.22.1 and 3.31.6. The new `sdkmanager` names packages with `/`, not `;`.
- Windows long paths are on. The native build still needs CMake 3.31.6: after each `bunx expo prebuild`, make sure `mobile/android/local.properties` has `sdk.dir=E\:\\Android\\Sdk` and `cmake.dir=E\:\\Android\\Sdk\\cmake\\3.31.6`.
- The app is built from a second worktree at `E:\fb` (detached at `6d4be68`, plus copies of the later mobile files), because `F:\opensource\flexibuckets\mobile` gives paths too long for the C++ build. Copy changed files into it, or move it with `git -C E:/fb checkout --detach <commit>`.
- Build: `cd E:\fb\mobile; bunx expo prebuild -p android`, add the CMake line, then `cd android; .\gradlew.bat assembleDebug` and `adb install -r app\build\outputs\apk\debug\app-debug.apk`. A full build takes about 7 minutes.
- The debug build loads JavaScript from Metro: `cd E:\fb\mobile; bunx expo start --dev-client --port 8081`. JavaScript changes then need only a restart of the app, not a rebuild. Icons, `app.json` and native packages need a rebuild.
- Use `E:\Android\Sdk\platform-tools\adb.exe`. An older adb at `F:\pt\platform-tools` sometimes starts instead; it works, but if adb reports "daemon not running", run `adb start-server`.

### Test server

The phone could not reach this PC over Wi-Fi (Windows Firewall or the VPNs), so everything goes over USB:

~~~powershell
adb reverse tcp:8081 tcp:8081   # Metro
adb reverse tcp:8080 tcp:8080   # FlexiBuckets server
adb reverse tcp:58334 tcp:58334 # S3 storage
~~~

- Postgres and SeaweedFS run in Docker project `fb-phone-demo`, from `E:\fb-demo\compose.yml` (Postgres on `127.0.0.1:55433`, S3 on port 58334, keys `testadmin` / `testsecret`).
- The server is `E:\fb-demo\flexibuckets.exe`, built from `E:\fb`, run with `PORT=8080`, `PUBLIC_URL=http://localhost:8080`, `DATABASE_URL=postgres://postgres:demo@127.0.0.1:55433/postgres?sslmode=disable` and `ENCRYPTION_KEY` from `E:\fb-demo\key.txt`. Rebuild the web UI (`cd E:\fb\web; bun run build`) before `go build`, because the server embeds it. On this machine build with `GOARCH=amd64`.
- The test bucket is `flexibucket` with folder `wtest`. The admin account is the maintainer's.
- To tear down: `docker compose -p fb-phone-demo down -v`, then delete `E:\fb-demo`.

## Decisions made

- The app always reports its platform as `android`. Change one line in `mobile/src/api/client.ts` when iOS comes.
- One "Open or share" action using `expo-sharing`, rather than separate Open and Share buttons.
- Browse errors have their own wording ("File or folder not found", "You no longer have access to this bucket"), separate from upload errors.
- A 404 with exactly "Not found" means the server has no phone browsing, because that is the server's generic missing-route reply.

## Left for later

- Download progress updates are not throttled.
- `*.localhost` addresses count as home network, so HTTP is allowed for them.
- A server that cannot be reached during setup gets a generic error.
- Jest cannot run a two-step folder navigation through Expo Router (the second navigation never commits in the test renderer), so folder navigation is tested through `folderNav` and on the phone.
- Your real server runs `main`, so it has no phone browsing until this branch is merged and deployed. A phone paired with it should be removed on its Devices page.

## Next

1. Finish the remaining phone checks.
2. Push the branch and open a pull request into `main`.
3. Then the next Phase 5 step: photo and folder backup from the phone (see `docs/v2-plan.md`, Phase 5).
