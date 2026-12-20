// Everything else is in app.json. This adds the version from version.txt and
// release signing; see plugins/.
const { readVersion, versionCode } = require("./plugins/app-version");

module.exports = ({ config }) => {
  const version = readVersion();
  return {
    ...config,
    version,
    android: { ...config.android, versionCode: versionCode(version) },
    plugins: [...(config.plugins ?? []), "./plugins/release-signing"],
  };
};
