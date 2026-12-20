// The app shares version.txt with the server, so a GitHub release such as
// v2.0.01 carries an APK whose version is 2.0.01. Obtainium compares the two.
const fs = require("node:fs");
const path = require("node:path");

/**
 * Android only installs an update with a higher versionCode. Lay the version out
 * as MM mm pp nnn: major, minor, patch, then 999 for a final release or the
 * prerelease number (rc.2 → 2), so 2.1.0-rc.2 < 2.1.0 < 2.1.1.
 */
function versionCode(version) {
  const m = /^(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?$/.exec(version);
  if (!m) throw new Error(`Can't read the version "${version}"`);
  const [major, minor, patch] = m.slice(1, 4).map(Number);
  if (major < 1 || major > 99 || minor > 99 || patch > 99) {
    throw new Error(`Version ${version} doesn't fit an Android version code`);
  }
  let pre = 999;
  if (m[4]) {
    const numbers = m[4].split(".").filter((p) => /^\d+$/.test(p));
    pre = numbers.length ? Number(numbers[numbers.length - 1]) : 0;
    if (pre > 998) throw new Error(`Prerelease number in ${version} is too big`);
  }
  return major * 10_000_000 + minor * 100_000 + patch * 1_000 + pre;
}

function readVersion() {
  return fs.readFileSync(path.join(__dirname, "..", "..", "version.txt"), "utf8").trim();
}

module.exports = { versionCode, readVersion };
