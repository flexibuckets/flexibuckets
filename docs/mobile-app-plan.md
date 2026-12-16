# FlexiBuckets mobile apps

## Recommendation

Build one React Native app with Expo development builds, using TypeScript for the interface and focused Swift/Kotlin modules for background transfers and media access. Start with a short native feasibility study before committing to automatic camera backup. Keep the existing Go server as the control plane and transfer file bytes directly to S3 using presigned URLs.

This follows the Expo direction in [the v2 roadmap](v2-plan.md). The desktop Go sync engine supplies useful behavior and test cases, but its filesystem watcher, SQLite integration and Go runtime cannot be imported into React Native. Plan for a mobile implementation with shared API contracts and test fixtures.

## Options

| Approach | Benefits | Costs and risks | Fit |
| --- | --- | --- | --- |
| Native Swift and Kotlin | Direct access to PhotoKit, URLSession, Android storage and scheduling APIs. Independent platform releases and straightforward native debugging. | Two interfaces and transfer implementations to maintain. More platform expertise and duplicated feature work. | Best if deep platform integration dominates or the team already has strong native capacity. |
| React Native with Expo, JavaScript only | One TypeScript interface and fast iteration for pairing, browsing and settings. Fits the existing React experience. | JavaScript execution is suspended or interrupted in the background. Expo background tasks are deferrable and cannot promise continuous transfers. | Good for a foreground-first prototype. Insufficient alone for dependable automatic backup. |
| React Native with Expo and native modules | Shared interface and API types, with native access to OS scheduling, secure storage and file transfers. | Requires Swift and Kotlin work, native build tooling and device testing. Bridges and native state add complexity. | Recommended for a small team, subject to the background feasibility study. |

React Native does not reuse the web DOM or web components directly. Share data types, validation and design tokens where practical. Use native controls and accessibility conventions for each platform. Expo Go cannot run the custom native modules; use development builds from the first native milestone.

## Product scope

The first release should support:

- Pairing with a self-hosted server using a short-lived code. Add QR scanning when the web UI can generate a QR code containing the server address and one-time code.
- One-way backup of selected photos and videos, plus user-selected folders where the OS and file provider grant access.
- Wi-Fi and charging preferences, pause/resume, a visible queue, last successful backup and actionable errors.
- Read-only bucket and folder browsing with user-initiated downloads to the app or the system share sheet.
- Explicitly scoped device access, revocation and clear indicators when background work is delayed.

Local deletes and renames never delete remote files. A rename may create a second copy. Do not promise continuous background execution, access to every device folder or backup after a user force-quits the app.

## Platform behavior

### iOS

- Use PhotoKit authorization and asset identifiers. Support limited-library access for selected assets. Explain why full access is needed before requesting it for automatic library backup.
- Use document pickers and security-scoped URLs for selected folders. Persist and resolve bookmarks where supported, coordinate provider access and handle revoked or unavailable files.
- Use background URLSession uploads from files for staged transfers. Persist session and task IDs so the app can reconcile completion after system relaunch. System scheduling can delay transfers and user force-quit cancels them.
- Evaluate the PhotoKit background resource upload extension on supported versions. Apple documents availability from iOS 26.1 and an updated protocol on iOS 27. It requires full photo-library access and physical-device testing. Validate the `BackgroundUploadURLBase` configuration, destination restrictions, request headers, presigned URL expiry and completion against self-hosted S3 endpoints.
- Use BGTaskScheduler for opportunistic discovery and reconciliation. On unsupported versions or denied permissions, offer foreground backup and explain the limitation. PhotoKit extension support is a separate release gate.

### Android

- Use MediaStore for authorized media and the Storage Access Framework for user-selected folders. Persist URI grants where supported and handle permission changes. Review Google Play photo-access policy before requesting broad library access.
- Use WorkManager for deferrable work with network and charging constraints. Evaluate user-initiated data transfer jobs for explicit large transfers on supported versions.
- Account for foreground service types, notifications, timeouts, quotas and manufacturer battery restrictions. Android 16 also applies job quotas to long-running WorkManager workers. Record interruption and resume from checkpoints.
- Distinguish an unmetered connection from Wi-Fi when enforcing a Wi-Fi-only preference. Check conditions again when work starts and when connectivity changes.

## Architecture

```text
mobile/
  app/                 Expo Router screens and navigation
  src/api/             typed requests and response validation
  src/features/        pairing, backup queue, browse and settings
  src/domain/          paths, policies and presentation state
  modules/             Swift and Kotlin Expo modules
  tests/               fixtures and shared behavior tests
```

The native modules own media discovery, permission handles, the durable transfer queue and OS scheduling. Expose narrow operations to the UI for pairing, listing status, starting or pausing work and changing preferences. Use a transactional local database for checkpoints and a single owner or lease per job to avoid duplicate transfers. Keep tokens in Keychain or Android Keystore-backed storage. Avoid storing tokens, signed URLs or file contents in logs.

Reuse the existing device pairing and upload protocol in `server/internal/devices/` and `server/internal/sync/client/`. The current device API supports pairing, writable buckets, upload start, status, signing and completion. It does not grant general browse access. Add narrowly scoped read-only device endpoints for bucket listing, paginated folder listing and signed downloads. Enforce the user's current bucket permissions, explicit read grants and revocation on every request. Keep existing desktop tokens write-only unless separately granted read access.

Transfers should follow the existing start, sign, direct-to-S3 upload and complete sequence. Save upload IDs and completed parts locally. Reconcile with server status after interruptions, refresh expired signatures and retry transient failures with backoff. Treat revoked credentials and permission errors as actionable stops.

For iOS background multipart transfers, stage individual parts as protected temporary files when required by URLSession. Bound disk usage and clean up after completion. A PhotoKit extension may need a different transfer path and shared app-group state. Prove compatibility with direct S3 upload before promising background camera backup. File bytes must stay on the client-to-S3 path.

The current device upload endpoint replaces files on name conflict. Before enabling mobile writes, add a safe create-only or conditional replacement path that protects unrelated and concurrently changed remote files. Verify the storage write itself cannot overwrite an unrelated object before a metadata check. Use stable per-device destinations and surface conflicts for user action.

## Delivery milestones

### M0 · Feasibility and decisions

1. Select supported OS versions and pin a compatible Expo SDK, React Native version and native toolchains.
2. Build a development app on physical iOS and Android devices. Verify Keychain/Keystore, media permissions and one direct S3 upload.
3. Spike iOS background URLSession with staged files and a presigned multipart upload. Separately test the PhotoKit extension where available, including self-hosted server origins, dynamic S3 hosts, signature expiry and metadata completion.
4. Spike Android scheduling under network changes, charging constraints and battery restrictions. Measure whether the worker can resume after process death.
5. Record results and choose the initial background promise. If PhotoKit cannot meet direct-upload requirements, ship foreground and opportunistic backup with explicit status, then revisit the extension. Reconsider fully native apps if the prototype shows the bridge adds unacceptable complexity.

**Exit** A reproducible device demo and documented limitations on both platforms.

### M1 · Pairing and app foundation

- Scaffold `mobile/` with Expo development builds, navigation, themes, CI and test fixtures.
- Pair with an HTTPS server using the existing one-time code. Validate and confirm the server address, store the token securely and show device status.
- Add QR generation and scanning as a follow-up to code pairing. Handle expired codes, revocation and disconnect.

**Exit** A device can pair, restart, reconnect and be revoked from the web UI without exposing its token.

### M2 · Read-only browsing

- Implement the scoped device read endpoints and authorization tests. Add a web control for explicit per-device read grants, disabled by default and limited by the user's current bucket access.
- Build bucket and folder navigation with pagination, empty and error states, and a download/share flow using signed S3 URLs.
- Test read-only users, revoked access, cross-user IDs, denied prefixes and expired URLs.

**Exit** A paired device can browse and download only explicitly permitted files.

### M3 · Foreground backup

- Implement safe conflict handling on the server and a durable mobile queue with stable asset-to-destination mappings. Define names for original photos, videos and paired Live Photo resources.
- Support selected photos, videos and folders, including empty files, large files and interrupted multipart uploads.
- Display progress, pause/resume, retry state, storage requirements and last success.

**Exit** Restarting the app resumes valid uploads, downloaded hashes match, and local deletion leaves remote files intact.

### M4 · Background scheduling

- Implement Android WorkManager jobs and the iOS URLSession lifecycle, with native state reconciliation.
- Apply network and charging preferences, including changes during transfers. Surface OS deferrals and user force-stop behavior.
- Evaluate PhotoKit automatic discovery and the extension behind an availability check. Keep foreground fallback available.

**Exit** Physical-device tests demonstrate interruption recovery and truthful status on each supported OS. Advertise automatic background backup only for configurations that pass.

### M5 · Release and soak

- Test real iOS and Android devices across supported OS versions, including low storage, permission changes, sleep, reboot, network loss and long videos.
- Test multiple S3-compatible providers, expired signatures, duplicate assets, Live Photo components, filename collisions and scope changes.
- Run extended battery and data-use tests. Add accessibility checks, privacy disclosures, permission rationale and store review preparation.
- Set up signed builds and TestFlight/internal Android testing. Record known limitations and support procedures.

**Exit** A release checklist, reproducible test results and documented recovery steps for both platforms.

## Verification

Use shared fixtures for path validation, upload state transitions, retries and conflicts. Add server integration tests for device permissions and signed URL lifecycle. Test native modules on physical devices with app suspension, process termination and network changes. Verify uploaded content by downloading and comparing checksums. Test each permission state, including denial and later revocation.

The [macOS test guide](../desktop/TESTING_MACOS.md) provides a useful reporting format for the mobile soak tests. Keep mobile test accounts and buckets isolated from production data.

## Platform references

- [Expo background tasks](https://docs.expo.dev/versions/latest/sdk/background-task/) and [custom native code](https://docs.expo.dev/workflow/customizing/)
- [Apple background URLSession transfers](https://developer.apple.com/documentation/foundation/downloading-files-in-the-background)
- [Apple PhotoKit background uploads](https://developer.apple.com/documentation/photokit/uploading-asset-resources-in-the-background)
- [Apple photo library permissions](https://developer.apple.com/documentation/photokit/delivering-an-enhanced-privacy-experience-in-your-photos-app)
- [Apple directory access](https://developer.apple.com/documentation/uikit/providing-access-to-directories)
- [Android background data transfer options](https://developer.android.com/develop/background-work/background-tasks/data-transfer-options)
- [Android long-running workers](https://developer.android.com/develop/background-work/background-tasks/persistent/how-to/long-running) and [work constraints](https://developer.android.com/develop/background-work/background-tasks/persistent/getting-started/define-work)
- [Android photo picker and persisted access](https://developer.android.com/training/data-storage/shared/photo-picker)
- [Android document access](https://developer.android.com/training/data-storage/shared/documents-files) and [Google Play sensitive permissions policy](https://support.google.com/googleplay/android-developer/answer/16558241?hl=en)
