import { defineConfig, devices } from "@playwright/test";

// The server is started by hand (see README); there is deliberately no webServer here.
export default defineConfig({
  testDir: "./e2e",
  fullyParallel: false,
  workers: 1,
  reporter: "list",
  use: { baseURL: "http://localhost:58080", trace: "retain-on-failure" },
  projects: [
    { name: "foundation", testMatch: "foundation.spec.ts", use: { ...devices["Desktop Chrome"] } },
    { name: "files", testMatch: "files.spec.ts", dependencies: ["foundation"], use: { ...devices["Desktop Chrome"] } },
  ],
});
