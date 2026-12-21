# Releasing FlexiBuckets v2

## Publish a version

1. Set [version.txt](../version.txt) to a new version such as `2.0.03` or `2.1.0-rc.1`. Omit the leading `v`. Use the exact patch digits for Docker and GitHub. The updater treats `2.0.01` and `2.0.1` as equal, so the workflow blocks publishing both spellings. Check the [upgrade guide](upgrade-v2.md) and record the desktop soak results before tagging a release.
2. Open a pull request to `main`. **PR Build Check** runs web and Go tests, PostgreSQL and S3 integration tests, the site build, Playwright, the Linux AMD64 image build and the v1 upgrade test. **Desktop backup builds** checks Windows, macOS and Linux. **Android app build** runs the mobile tests and builds a debug-signed APK when `mobile/` or `version.txt` changes. All three workflows can also run manually.
3. Merge when checks pass. **Build and Push Docker Image** reruns the checks and desktop builds on the merged commit, and, for a version that has no release yet, builds the Android app signed with the release key: on EAS Build, or with Gradle on GitHub Actions when EAS can't build it. It loads the tested image, verifies its embedded version and publishes only if that commit is still the tip of `main`.
4. Check the image tags on Docker Hub, the generated GitHub release notes and the attached `flexibuckets-android-<version>.apk`. The server update checker reads the latest stable GitHub release, and the updater container installs it when an admin asks or automatic upgrades are on. [Obtainium](https://obtainium.imranr.dev) reads the same releases to update the Android app. The three desktop builds remain downloadable Actions artifacts. The macOS bundle is unsigned and unnotarized.

| Push to `main` | Docker Hub tags on `flexibuckets/flexibuckets` | GitHub |
| --- | --- | --- |
| New stable version | First six SHA characters, version and `latest` | Create `v<version>` at the tested SHA with the signed APK and mark it latest |
| New prerelease | First six SHA characters and version | Create a prerelease with the signed APK and keep the previous stable release latest |
| Version tag already exists | First six SHA characters, plus `latest` for stable builds | Preserve the existing tag, versioned image and release |

Pin `APP_VERSION` to the numbered image for reproducible installs. A stable push without a version bump can move `latest` ahead of that image. Bump the version for changes that should reach pinned installations. Let the workflow create the Git tag.

## Other workflows

| Workflow | Trigger and result |
| --- | --- |
| Deploy Docs | Changes to `site/`, `content/docs/` or its workflow on `main`, or manual dispatch. Builds Astro and uploads `site/dist`. Vercel handles the live site through the [site configuration](../site/vercel.json). |
| Deploy to CDN | Changes to `install.sh` or its workflow on `main`, or manual dispatch on `main`. Checks shell syntax and uploads the current installer to the R2 object `install.sh`. |
| Update configured v2 instance | Manual dispatch on `main` only. With a `version`, backs up the database to `backups/`, fast-forwards `/opt/flexibuckets` to that release tag and sets `APP_VERSION`. Then pulls the app image, starts any new services such as the updater and waits for them. PostgreSQL, Traefik and volumes stay in place. |

Before the SSH update, back up the encryption key. Run it with a `version` to move the host to a release, or set `APP_VERSION` on the host yourself and run it without one. Use the [migration procedure](upgrade-v2.md) for a v1 server.

## Android app version and signing

The app's version is `version.txt`, so the APK on release `v2.0.04` reports version `2.0.04`. [app.config.js](../mobile/app.config.js) also derives Android's version code from it: major, minor and patch each get two digits, then `999` for a final release or the prerelease number. `2.1.0-rc.2` becomes `20100002`, which is lower than `2.1.0`'s `20100999`. Android installs an update only when the version code goes up, so the minor and patch numbers must stay below 100.

### Building the release APK on EAS

Release APKs are built by [android-release.yml](../.github/workflows/android-release.yml), which **Build and Push Docker Image** calls on `main`. Its first job checks whether `v<version>` is already tagged. If it is, the publish job keeps that release unchanged, so no APK is built and no EAS build is used. Only a push that bumps `version.txt` builds one.

The APK is built on [Expo EAS Build](https://docs.expo.dev/build/introduction/) first. It uses the `release-apk` profile in [eas.json](../mobile/eas.json): a release APK, not an AAB. `appVersionSource` is `local`, so EAS takes the version and version code from `app.config.js` and never bumps them itself. The job runs the mobile tests, starts the build with `eas build --platform android --profile release-apk --non-interactive --wait`, downloads the APK and checks two things. The certificate must match [release-cert-sha256.txt](../mobile/release-cert-sha256.txt), and the version name and code must match `version.txt`. Then it uploads the APK as `flexibuckets-android-<version>.apk` for the publish job. If any check fails, nothing is published.

#### Gradle fallback

If EAS can't build the APK, the same job builds it with Gradle on the GitHub runner, as releases were built before EAS. That covers a month whose free builds are used up, a build still waiting after two hours, an EAS outage and a missing `EXPO_TOKEN` or project ID. The Gradle build signs with the same keystore through [plugins/release-signing.js](../mobile/plugins/release-signing.js) and goes through the same signature, version and ARM checks, so phones can't tell the two apart. It takes about 16 minutes. The job log shows a warning, and the run summary names the builder. A Gradle failure still stops the release.

Both builds compile native code for ARM only (`armeabi-v7a` and `arm64-v8a`), set with `ORG_GRADLE_PROJECT_reactNativeArchitectures` in the `release-apk` profile and in `android.yml`. That roughly halves the native compile and the APK size. [check-apk-abis.sh](../scripts/release/check-apk-abis.sh) fails the build if any other ABI shows up. The app no longer installs on x86 or x86_64 Android emulators or x86 Chromebooks. Test on an ARM device, an ARM emulator image (for example on Apple silicon), or a local build: `bunx expo run:android` builds for the connected device's ABI.

Pull requests still build a debug-signed APK with Gradle on GitHub Actions ([android.yml](../.github/workflows/android.yml)). They need no secrets, so pull requests from forks work. They also don't use up the monthly EAS builds, and nobody waits for them before a release.

EAS setup, done once by a maintainer:

1. Create an Expo account or organization to own the project, then run `bunx eas-cli@28 init` in `mobile/`. It creates the project on expo.dev. Because the config is `app.config.js`, copy the `owner` and `extra.eas.projectId` it prints into [app.json](../mobile/app.json) and commit them. The release job stops if the project ID is missing.
2. Create an access token under **Account settings → Access tokens** on expo.dev (a robot user's token for an organization) and save it as the `EXPO_TOKEN` repository secret.
3. Don't upload or generate a keystore on expo.dev. The profile uses `credentialsSource: local`.

Signing: for each run, the job decodes `ANDROID_KEYSTORE_BASE64` into the runner's temporary folder and writes `mobile/credentials.json` from the four Android secrets. That file is git-ignored, so it is left out of the source archive EAS uploads. The EAS CLI sends the keystore with that one build, and EAS signs the APK with it through its own `eas-build.gradle`. Both files are deleted when the step ends. EAS keeps no Android credentials for the project, so it can't sign with a different key. If someone uploads or generates a keystore on expo.dev anyway, the local profile ignores it, and the certificate check still stops a wrong key.

Free plan limits: the free plan includes 15 Android builds a month, with no new builds after that until the 1st of the next month. Builds wait in a low-priority queue that can take more than 90 minutes at busy times, and each build is cancelled after 45 minutes. The EAS step allows 2 hours before the job falls back to Gradle. Every new version, and every rerun of a failed Android job for one, uses one build. Pushes that keep the version use none. A paid plan gets the priority queue for faster releases. Check [expo.dev/pricing](https://expo.dev/pricing) for current limits.

### Signing key

Every release must use the same key. If the key is lost, phones can't update the app: each user would have to uninstall it, which removes the pairing, and install the new one. Keep the keystore and its password in a password manager or another offline backup, separate from GitHub and Expo. To change the key on purpose, update `release-cert-sha256.txt` and the fingerprint in the [mobile app guide](../content/docs/guides/mobile-app.mdx), and tell users to reinstall.

To sign a local Gradle build with the release key, set the variables read by [plugins/release-signing.js](../mobile/plugins/release-signing.js), then build. Builds without them use the debug key.

```bash
export FB_ANDROID_KEYSTORE=/path/to/flexibuckets-release.jks FB_ANDROID_KEYSTORE_PASSWORD=... FB_ANDROID_KEY_ALIAS=flexibuckets FB_ANDROID_KEY_PASSWORD=...
cd mobile && bunx expo prebuild --platform android --clean && cd android && ./gradlew assembleRelease
```

## Repository credentials and recovery

- Docker Hub uses `DOCKERHUB_USERNAME` and `DOCKERHUB_TOKEN` with push access to the image repository. The publishing job uses GitHub's built-in token with `contents: write` to create releases.
- R2 uses `CF_ACCOUNT_ID`, `CF_BUCKET_NAME`, `CF_ACCESS_KEY_ID` and `CF_SECRET_ACCESS_KEY`. Use a matching [R2 S3 credential pair](https://developers.cloudflare.com/r2/api/s3/tokens/) with object write permission on the installer bucket. After a credential change, rerun **Deploy to CDN** on `main`.
- SSH uses `SSH_HOST`, `SSH_USERNAME` and `SSH_KEY` on port 22. The remote account needs Docker Compose access.
- The Android release key uses `ANDROID_KEYSTORE_BASE64` (the keystore file, base64-encoded on one line), `ANDROID_KEYSTORE_PASSWORD`, `ANDROID_KEY_ALIAS` and `ANDROID_KEY_PASSWORD`. Without them the release job fails and nothing is published.
- EAS Build uses `EXPO_TOKEN`, an Expo access token that can build the project named in `mobile/app.json`. Without it the release APK is built with Gradle on GitHub Actions instead. If the token is revoked, create a new one and replace the secret.

If publication fails, inspect the Docker tags and GitHub release first. A new release is never created without its APK: if the Android build failed, fix it and rerun the failed jobs. For an EAS failure, open the build link in the job log, which shows the full Gradle log on expo.dev. Rerun the failed job for the current `main` tip. If the tested image artifact has expired after two days, rerun all jobs to rebuild and retest it. If a Git tag exists without a release, verify the tag and image before creating the missing release from that tag.

Run `bash scripts/test/release.sh` locally to exercise the release decisions with simulated Git, Docker and GitHub commands. It never publishes anything.
