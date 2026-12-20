// eslint-disable-next-line @typescript-eslint/no-require-imports
const { versionCode } = require("../plugins/app-version");
// eslint-disable-next-line @typescript-eslint/no-require-imports
const { addReleaseSigning } = require("../plugins/release-signing");

describe("Android version code from version.txt", () => {
  it("grows with every release, and a final release beats its prereleases", () => {
    const order = ["2.0.0", "2.0.01", "2.0.2", "2.1.0-rc.1", "2.1.0-rc.2", "2.1.0", "2.10.0", "3.0.0"];
    const codes: number[] = order.map(versionCode);
    expect([...codes].sort((a, b) => a - b)).toEqual(codes);
    expect(new Set(codes).size).toBe(codes.length);
  });

  it("treats 2.0.01 and 2.0.1 as the same version, like the server updater", () => {
    expect(versionCode("2.0.01")).toBe(versionCode("2.0.1"));
  });

  it("stays below Android's limit", () => {
    expect(versionCode("99.99.99")).toBeLessThan(2_100_000_000);
  });

  it("refuses versions it can't number", () => {
    for (const bad of ["", "2.0", "2.100.0", "2.0.100", "100.0.0", "v2.0.0"]) {
      expect(() => versionCode(bad)).toThrow();
    }
  });
});

describe("release signing", () => {
  const gradle = `    signingConfigs {
        debug {
            storeFile file('debug.keystore')
        }
    }
    buildTypes {
        debug {
            signingConfig signingConfigs.debug
        }
        release {
            // Caution! In production, you need to generate your own keystore file.
            signingConfig signingConfigs.debug
            shrinkResources false
        }
    }`;

  it("signs release builds with the key from the environment, and debug builds as before", () => {
    const out = addReleaseSigning(gradle);
    expect(out).toContain('System.getenv("FB_ANDROID_KEYSTORE")');
    expect(out).toMatch(/release \{\s+\/\/ Caution[^\n]*\n\s+signingConfig System\.getenv\("FB_ANDROID_KEYSTORE"\) \? signingConfigs\.release : signingConfigs\.debug/);
    expect(out).toMatch(/debug \{\s+signingConfig signingConfigs\.debug\s+\}/);
  });

  it("is applied only once", () => {
    expect(addReleaseSigning(addReleaseSigning(gradle))).toBe(addReleaseSigning(gradle));
  });

  it("fails loudly when Expo's template changes", () => {
    expect(() => addReleaseSigning("android { }")).toThrow();
  });
});
