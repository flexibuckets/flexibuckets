// Release APKs are signed with the FlexiBuckets key when its location and
// passwords are in the environment (see docs/releases.md), and with the debug
// key otherwise, so pull request builds need no secrets. Every published APK
// must use the same key, or Android refuses to install it as an update.
const { withAppBuildGradle } = require("expo/config-plugins");

const MARK = 'System.getenv("FB_ANDROID_KEYSTORE")';

const RELEASE_CONFIG = `
        release {
            if (${MARK}) {
                storeFile file(${MARK})
                storePassword System.getenv("FB_ANDROID_KEYSTORE_PASSWORD")
                keyAlias System.getenv("FB_ANDROID_KEY_ALIAS")
                keyPassword System.getenv("FB_ANDROID_KEY_PASSWORD")
            }
        }`;

function addReleaseSigning(gradle) {
  if (gradle.includes(MARK)) return gradle;
  const configs = /(signingConfigs \{\n\s+debug \{[^}]*\})/;
  const release = /(buildTypes \{[\s\S]*?release \{[^}]*?)signingConfig signingConfigs\.debug/;
  if (!configs.test(gradle) || !release.test(gradle)) {
    throw new Error("release-signing: build.gradle no longer matches Expo's template. Update plugins/release-signing.js.");
  }
  return gradle
    .replace(configs, `$1${RELEASE_CONFIG}`)
    .replace(release, `$1signingConfig ${MARK} ? signingConfigs.release : signingConfigs.debug`);
}

const withReleaseSigning = (config) =>
  withAppBuildGradle(config, (c) => {
    c.modResults.contents = addReleaseSigning(c.modResults.contents);
    return c;
  });

module.exports = withReleaseSigning;
module.exports.addReleaseSigning = addReleaseSigning;
