# macOS desktop test

Use a Mac to verify FlexiBuckets Backup on a native system. The test covers pairing, Keychain, menu bar controls, backup and recovery, and login startup. Use a test server and a disposable bucket or folder prefix with write access. Avoid personal or production files.

## Get the app

Choose either method below. Ask the maintainer for the exact commit or build to test.

### Build on the Mac

1. Install [Go](https://go.dev/doc/install) 1.26.6 or a compatible newer version. Install Apple Command Line Tools if needed with `xcode-select --install` and wait for installation to finish.
2. Get the repository at the requested commit. The `desktop/` and `server/` directories must be adjacent. If you received a source archive, extract it and open Terminal in the repository root.
3. From the repository root, run the checks and build below.

   ~~~bash
   go version
   xcode-select -p
   go -C desktop test -count=1 ./...
   bash desktop/scripts/build-macos.sh
   open desktop/build/flexibuckets-backup-macos.zip
   ~~~

4. Move the extracted **FlexiBuckets Backup.app** to **Applications** in Finder, then open it.

### Use a CI build

If you have repository and Actions access, open the **Desktop backup builds** workflow run for the requested commit. Download the `flexibuckets-backup-macOS-…` artifact matching your Mac's architecture. Run `uname -m` in Terminal to check it. Extract the artifact and then `flexibuckets-backup-macos.zip`. Move **FlexiBuckets Backup.app** to **Applications** and open it. If no run exists, ask the maintainer to provide a build or trigger the workflow for the shared branch.

The app bundle is unsigned and unnotarized. Only open a build from a source you trust. If macOS blocks a trusted build, see [Apple's guidance](https://support.apple.com/en-us/102445) for the per-app **Privacy & Security → Open Anyway** option. Do not bypass a malware or damaged-app warning.

## Run the manual checks

1. Open the app. Check that the window and menu bar icon appear. Closing the window should hide it. Use the menu bar to reopen it.
2. In the test server's web app, open **Settings → Devices** and generate a pairing code. Enter the server's HTTPS URL, a device name and the code in the desktop app. Codes expire after ten minutes. Confirm the device appears in the web app and the desktop shows a connected status.
3. Create a sample folder in Terminal. Keep this Terminal window open for the later checksum check.

   ~~~bash
   TEST_DIR=$(mktemp -d "$HOME/FlexiBuckets-Mac-Test.XXXXXX")
   printf 'FlexiBuckets macOS test\n' > "$TEST_DIR/hello.txt"
   echo "$TEST_DIR"
   ~~~

4. In **Folder backups**, browse to that folder, choose the test bucket and enter a unique destination such as `mac-test/your-name`. Add the backup. Check that `hello.txt` appears in the web app. Edit it and add a nested file, then confirm both changes arrive.
5. Pause from the menu bar, add a file and confirm it does not upload while paused. Resume and check that it arrives. Delete or rename a sample local file and confirm the old remote copy remains. A rename should also upload the new path.
6. In **Preferences**, save an upload limit of `1` MiB/s. Create a large file outside the watched folder, then move it in to start the upload.

   ~~~bash
   dd if=/dev/urandom of="$TEST_DIR-large.tmp" bs=1m count=256
   mv "$TEST_DIR-large.tmp" "$TEST_DIR/large.bin"
   ~~~

7. While it uploads, disconnect the network for a minute, then reconnect. Check that the upload eventually completes. For a second test, copy the file outside the watched folder and move it in under a new name.

   ~~~bash
   cp "$TEST_DIR/large.bin" "$TEST_DIR-quit.tmp"
   mv "$TEST_DIR-quit.tmp" "$TEST_DIR/large-quit.bin"
   ~~~

   Quit from the menu bar during the second upload, then reopen the app. The saved pairing and folder mapping should remain. Record whether the transfer resumed or restarted. If your storage provider exposes multipart activity, check whether completed parts were reused. Allow up to a few minutes for the next scan after reconnecting.
8. Download `large.bin` from the web app and compare its checksum with the local file. Adjust the download path if needed. Both hashes should match.

   ~~~bash
   shasum -a 256 "$TEST_DIR/large.bin" "$HOME/Downloads/large.bin"
   ~~~

9. Confirm reopening the app restores the pairing through Keychain. Record any unexpected Keychain prompts or errors. Enable **Start on login** in **Preferences**, save, then log out and back in. Check the menu bar and add a file to confirm backup runs. Disable the setting afterward.
10. Check backup progress. Create 50 small files in the watched folder:

    ~~~bash
    mkdir -p "$TEST_DIR/many" && for i in $(seq 1 50); do head -c 200000 /dev/urandom > "$TEST_DIR/many/file-$i.bin"; done
    ~~~

    - **Recent activity:** each file appears **once**, changing from "Uploading" to "Backed up". Before this fix, each file showed twice and only about half fit in the list.
    - **Progress section:** the desktop app shows an overall bar (files and size done, speed and time left) and a bar for the current file. When the upload finishes, it shows "Up to date".
    - **Web app, Devices page** (Settings → Devices): the device shows the same progress, with the local folder → bucket line.
    - **Banner:** while the upload runs, a "Backing up from <device>" banner appears at the top of every page. It disappears within about 30 seconds of the upload finishing or the app quitting.
    - **Menu bar tooltip:** while uploading, it reads "Uploading · N% · … left".
11. Leave the app running for at least an hour. Add a few files and check recent activity and the web app for errors. Note any sleep/wake or network issues.

## Report and clean up

Send the maintainer the commit or artifact name, macOS version (`sw_vers`), architecture (`uname -m`), and pass/fail notes for each step. Include the steps to reproduce any failure and screenshots with secrets removed. Never share pairing codes, device tokens or bucket credentials.

~~~text
Commit or artifact
macOS version and architecture
Go test and build result, if built locally
Pairing and Keychain
Menu bar and pause/resume
Upload, rename and deletion behavior
Network interruption and quit/reopen
Downloaded checksum
Start on login and sleep/wake
Soak duration and errors
~~~

Turn off **Start on login** and disconnect the app if still paired. Disconnecting removes local mappings. Quit the app and revoke the test device in **Settings → Devices**. Remove the sample folder and remote test files only after confirming they are test data. The app keeps remote files when local files or mappings are removed.
