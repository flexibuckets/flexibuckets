# Android phone test

Use an Android phone to check that pairing, browsing, previews, uploads and backups work on a real device. Use a test server built from the branch under test, with a disposable bucket. Avoid personal or production files.

Released versions are published on GitHub releases (see the [mobile app guide](../content/docs/guides/mobile-app.mdx)). To test a branch, build the app from `mobile/` and install it over USB, or download the `flexibuckets-android` APK from the pull request's **Android app build** check. Both are signed with the debug key, so uninstall a release install first: Android refuses to replace an app signed with a different key.

## Build and install

You need [Bun](https://bun.sh), Node 22, a JDK 17 or newer, and the Android SDK command-line tools. Connect the phone over USB with **Developer options → USB debugging** on, and allow the computer when the phone asks.

1. Install the SDK packages. Set `ANDROID_HOME` to the SDK folder first. Recent `sdkmanager` versions name packages with `/` instead of `;`.

   ~~~powershell
   sdkmanager --sdk_root=$env:ANDROID_HOME "platform-tools" "platforms/android-37.0" "build-tools/37.0.0" "ndk/27.1.12297006" "cmake/3.31.6"
   ~~~

   The versions come from `node_modules/react-native/gradle/libs.versions.toml`. Check them again after an Expo upgrade.

2. Build and install from `mobile/`:

   ~~~powershell
   bun install
   bunx expo prebuild -p android
   bunx expo run:android
   ~~~

   This installs a debug build. It loads its JavaScript from the Expo server on your computer, so keep that running and keep the phone on USB. Run `adb reverse tcp:8081 tcp:8081` if the app cannot reach it.

### Windows

The native build creates very long file paths. On Windows:

- Turn on long paths, in PowerShell as administrator. Restart if the build still fails on a long path.

  ~~~powershell
  Set-ItemProperty -Path "HKLM:\SYSTEM\CurrentControlSet\Control\FileSystem" -Name LongPathsEnabled -Value 1
  ~~~

- Use CMake 3.31.6 or newer, whose `ninja` supports long paths. CMake 3.22.1 fails with `Filename longer than 260 characters`. After `prebuild`, make sure `mobile/android/local.properties` (not committed) has both lines. A fresh `prebuild` can leave the file missing, and then Gradle also reports `SDK location not found`:

  ~~~
  sdk.dir=C\:\\path\\to\\Sdk
  cmake.dir=C\:\\path\\to\\Sdk\\cmake\\3.31.6
  ~~~

- Build from a short path. A checkout deep inside another folder can still exceed the limit. A separate worktree works, for example `git worktree add --detach E:\fb HEAD`, then build from `E:\fb\mobile`.

## Run a test server

The phone must reach the server, and also the S3 endpoint, because downloads go straight to storage. If the phone cannot reach your computer over Wi-Fi (a firewall or VPN can block it), forward both ports over USB and use `http://localhost:<port>` everywhere:

~~~powershell
adb reverse tcp:8080 tcp:8080
adb reverse tcp:58334 tcp:58334
~~~

Run Postgres and an S3 service, such as SeaweedFS from `scripts/test/e2e.compose.yml`, then the server binary built from the branch with `PORT`, `DATABASE_URL`, `ENCRYPTION_KEY` and `PUBLIC_URL` set. In the web app, create the admin account, add a test bucket whose endpoint the phone can reach, and upload a few files, including one inside a folder.

A server built from an older release has no phone browsing. The app then says the server needs updating.

## Run the manual checks

1. Open **Settings → Devices** in the web app and scan the pairing QR code with the app's **Scan QR code** button. Check that the server address is shown for confirmation, and that pairing lands on the bucket list.
2. Close the app fully, then open it again. It should go straight to the bucket list.
3. With **Allow browsing from this device** off on the web, the app should explain how to turn it on. Turn it on and tap **Retry**. The buckets should load.
4. Open a folder, then press the phone's Back button. It should go up one folder, not leave the bucket.
   Open a folder again and tap the bucket name in the path at the top. You should return to the same bucket screen, not a new copy, and Back from there should go to the bucket list.
5. In a folder with more than one page of files (over 500), scroll to the end. More files should load.
6. Download a file and open or share it. Progress should show during the download.
7. Turn on airplane mode during a large download. The app should say storage cannot be reached, and leave no partial file behind.
8. Turn browsing off on the web, then try a download. The app should show the browsing-off message.
9. Revoke the device on the web. The app should return to **Connect** with `This device was disconnected`.
10. Pair again, then use **Settings → Disconnect** in the app. Check that the device shows as revoked on the web.
11. Open a pairing link such as `flexibuckets://pair?server=…&code=…` from another app, with the app closed. It should open **Connect** with both fields filled.

## Report results

For each check, note pass or fail, the phone model and Android version, and the server commit. For a failure, include a screenshot and the output of `adb logcat -d | Select-String ReactNativeJS`.
