import { expect, test, type Page } from "@playwright/test";

async function openActions(page: Page, name: string) {
  await page.getByRole("button", { name: `Actions for ${name}` }).click();
}

test("buckets, uploads, file actions, preview, trash, search and public links", async ({ page, browser }, testInfo) => {
  test.setTimeout(120_000);
  const problems: string[] = [];
  page.on("console", (message) => {
    const text = message.text();
    // The signed-out session probe returns 401 before sign-in, as in the foundation suite.
    if (/status of 401/.test(text)) return;
    if (message.type() === "error" || /content security policy/i.test(text)) problems.push(text);
  });
  page.on("pageerror", (error) => problems.push(String(error)));

  await page.goto("/signin");
  await page.getByLabel("Email").fill("ada@example.com");
  await page.getByLabel("Password").fill("correct horse battery");
  await page.getByRole("button", { name: "Sign in" }).click();
  await page.getByRole("button", { name: "Connect a bucket" }).click();
  const connect = page.getByRole("dialog");
  await connect.getByLabel("Bucket", { exact: true }).fill("e2e");
  await connect.getByLabel("Endpoint").fill("http://localhost:58333");
  await connect.getByLabel("Region (optional)").fill("us-east-1");
  await connect.getByLabel("Access key").fill("testadmin");
  await connect.getByLabel("Secret key").fill("testsecret");
  await connect.getByRole("button", { name: "Connect", exact: true }).click();
  await expect(page).toHaveURL(/\/b\/[^/]+$/);
  if (await connect.isVisible()) {
    const allow = connect.getByRole("button", { name: "Allow uploads" });
    if (await allow.isVisible()) await allow.click();
    const done = connect.getByRole("button", { name: "Done" });
    if (await done.isVisible()) await done.click();
  }
  await expect(page.getByText("in e2e")).toBeVisible();
  await page.getByRole("button", { name: "New folder" }).click();
  await page.getByLabel("Folder name").fill("Trips");
  await page.getByRole("button", { name: "Create folder" }).click();
  await page.getByRole("link", { name: /Trips/ }).click();
  await page.getByTestId("pick-files").setInputFiles([
    { name: "hello.txt", mimeType: "text/plain", buffer: Buffer.from("hello world!") },
    { name: "large.bin", mimeType: "application/octet-stream", buffer: Buffer.alloc(40 * 1024 * 1024, 1) },
  ]);
  const hello = page.getByRole("link", { name: "hello.txt" });
  const allowUploads = page.getByRole("button", { name: "Allow uploads" });
  await expect(hello.or(allowUploads)).toBeVisible({ timeout: 60_000 });
  if (await allowUploads.isVisible()) {
    await allowUploads.click();
    // A CORS rejection is expected for this SeaweedFS configuration on some versions.
    problems.splice(0, problems.length, ...problems.filter((p) => !/cors|cross.origin|net::ERR_FAILED/i.test(p)));
  }
  await expect(hello).toBeVisible({ timeout: 90_000 });
  await expect(page.getByRole("link", { name: "large.bin" })).toBeVisible({ timeout: 90_000 });
  await expect(page.getByRole("row", { name: /hello\.txt/ })).toContainText("12 B");
  await expect(page.getByRole("row", { name: /large\.bin/ })).toContainText("40.0 MB");
  if (process.env.FB_VISUAL_CHECK === "1") {
    const toggle = page.getByRole("button", { name: /Switch to (dark|light) theme/ });
    if (await page.locator("html").getAttribute("data-theme") !== "paper") await toggle.click();
    await page.screenshot({ path: testInfo.outputPath("paper.png"), animations: "disabled" });
    await toggle.click();
    await page.screenshot({ path: testInfo.outputPath("studio.png"), animations: "disabled" });
    await toggle.click();
  }
  await page.reload();
  await expect(hello).toBeVisible();
  await expect(page.getByRole("link", { name: "large.bin" })).toBeVisible();

  await openActions(page, "hello.txt");
  await page.getByRole("menuitem", { name: "Rename" }).click();
  const rename = page.getByRole("textbox", { name: "Name", exact: true });
  await expect(rename).toBeFocused();
  await rename.click();
  await rename.fill("hi.txt");
  await page.getByRole("button", { name: "Rename" }).click();
  await expect(page.getByRole("link", { name: "hi.txt" })).toBeVisible();
  await openActions(page, "hi.txt");
  await page.getByRole("menuitem", { name: "Move to…" }).click();
  const move = page.getByRole("dialog");
  await move.getByRole("button", { name: "e2e" }).click();
  await move.getByRole("button", { name: "Move here" }).click();
  await expect(move).not.toBeVisible();
  await page.getByRole("navigation", { name: "Breadcrumb" }).getByRole("link", { name: "e2e" }).click();
  await page.getByRole("link", { name: "hi.txt" }).click();
  const preview = page.getByRole("dialog");
  await expect(preview.getByText("hello world!")).toBeVisible();
  const href = await preview.getByRole("link", { name: "Download" }).getAttribute("href");
  expect(href).toMatch(/^\/api\/v2\/files\/[^/]+\/download\?redirect=1$/);
  const download = await page.request.get(href!, { maxRedirects: 0 });
  expect(download.status()).toBe(302);
  expect(download.headers().location).toContain("localhost:58333");
  await page.keyboard.press("Escape");
  await expect(preview).not.toBeVisible();

  await openActions(page, "hi.txt");
  await page.getByRole("menuitem", { name: "Move to trash" }).click();
  await page.getByRole("button", { name: "Undo" }).click();
  await expect(page.getByRole("link", { name: "hi.txt" })).toBeVisible();
  await openActions(page, "hi.txt");
  await page.getByRole("menuitem", { name: "Move to trash" }).click();
  await page.getByRole("navigation", { name: "Main" }).getByRole("link", { name: "Trash" }).click();
  await expect(page.getByText("hi.txt", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Restore hi.txt" }).click();
  await expect(page.getByText("Trash is empty")).toBeVisible();
  const search = page.getByRole("searchbox", { name: "Search" });
  await search.fill("hi");
  await search.press("Enter");
  await expect(page.getByRole("heading", { name: "Results for “hi”" })).toBeVisible();
  await expect(page.getByRole("link", { name: "hi.txt" })).toBeVisible();
  await page.getByRole("link", { name: "e2e" }).first().click();
  await page.getByRole("link", { name: /Trips/ }).click();
  await expect(page.getByRole("heading", { name: "Trips" })).toBeVisible();
  // Model the browser's directory entries, including the asynchronous reader batches.
  await page.evaluate(() => {
    const file = (name: string) => ({
      name, isFile: true, isDirectory: false,
      file: (ok: (file: File) => void) => ok(new File(["test"], name, { type: "text/plain" })),
    });
    const dir = (name: string, entries: unknown[]) => ({
      name, isFile: false, isDirectory: true,
      createReader: () => {
        let read = false;
        return { readEntries: (ok: (entries: unknown[]) => void) => { const batch = read ? [] : entries; read = true; ok(batch); } };
      },
    });
    const tree = dir("a", [dir("b", [file("c.txt")]), file("d.txt")]);
    const transfer = { types: ["Files"], items: {
      0: { kind: "file", webkitGetAsEntry: () => tree, getAsFile: () => null },
      1: { kind: "file", webkitGetAsEntry: () => null, getAsFile: () => new File(["test"], "top.txt", { type: "text/plain" }) },
      length: 2,
    } };
    const target = document.querySelector("main h1")!;
    for (const type of ["dragenter", "drop"]) {
      const event = new Event(type, { bubbles: true, cancelable: true });
      Object.defineProperty(event, "dataTransfer", { value: transfer });
      target.dispatchEvent(event);
    }
  });
  await expect(page.getByRole("link", { name: "top.txt" })).toBeVisible();
  await page.getByRole("link", { name: /^a \d+ items?$/ }).click();
  await expect(page.getByRole("link", { name: "d.txt" })).toBeVisible();
  await page.getByRole("link", { name: /b 1 item/ }).click();
  await expect(page.getByRole("link", { name: "c.txt" })).toBeVisible();
  await openActions(page, "c.txt");
  await page.getByRole("menuitem", { name: "Share" }).click();
  const share = page.getByRole("dialog");
  await share.getByRole("button", { name: "Create link" }).click();
  const shareUrl = await share.getByLabel("Share link").inputValue();
  await page.keyboard.press("Escape");
  const guest = await browser.newContext();
  try {
    const publicPage = await guest.newPage();
    await publicPage.goto(shareUrl);
    await expect(publicPage.getByRole("heading", { name: "c.txt" })).toBeVisible();
    const downloadUrl = await publicPage.getByRole("link", { name: "Download file" }).getAttribute("href");
    const downloaded = await guest.request.get(new URL(downloadUrl!, shareUrl).href);
    expect(await downloaded.text()).toBe("test");
    await page.getByRole("navigation", { name: "Main" }).getByRole("link", { name: "Upload links" }).click();
    await page.getByRole("button", { name: "Create link" }).click();
    const uploadUrl = await page.getByRole("link", { name: /\/u\// }).getAttribute("href");
    await publicPage.goto(uploadUrl!);
    await publicPage.getByLabel("Choose files").setInputFiles({ name: "guest.txt", mimeType: "text/plain", buffer: Buffer.from("guest upload") });
    await expect(publicPage.getByText("1 file uploaded")).toBeVisible({ timeout: 60_000 });
    await expect(publicPage.getByText("guest.txt")).toBeVisible();
    await expect(publicPage.getByText("Uploaded", { exact: true })).toBeVisible();
  } finally {
    await guest.close();
  }
  const mainNav = page.getByRole("navigation", { name: "Main" });
  await mainNav.getByRole("link", { name: "Teams" }).click();
  await page.getByLabel("Team name").fill("Engineering");
  await page.getByRole("button", { name: "Create team" }).click();
  await page.getByRole("link", { name: "Open team" }).click();
  await expect(page.getByRole("heading", { name: "Engineering" })).toBeVisible();
  await page.getByRole("button", { name: "Generate invite code" }).click();
  await expect(page.getByRole("link", { name: "Invite link" })).toBeVisible();
  await page.getByRole("link", { name: "Settings" }).click();
  await page.getByRole("navigation", { name: "Settings" }).getByRole("link", { name: "api keys" }).click();
  await page.getByLabel("Key name").fill("E2E key");
  await page.getByRole("button", { name: "Create key" }).click();
  await expect(page.getByText("Copy this secret now. It will only be shown once.")).toBeVisible();
  await page.getByRole("button", { name: "Done" }).click();
  await expect(page.getByRole("heading", { name: "E2E key" })).toBeVisible();
  const keyPanel = page.getByRole("heading", { name: "E2E key" }).locator("..");
  await keyPanel.getByRole("button", { name: "Edit" }).click();
  await keyPanel.getByLabel("Key name").fill("Renamed key");
  await keyPanel.getByRole("button", { name: "Save" }).click();
  await expect(page.getByRole("heading", { name: "Renamed key" })).toBeVisible();
  const settingsNav = page.getByRole("navigation", { name: "Settings" });
  await settingsNav.getByRole("link", { name: "devices" }).click();
  await page.getByRole("button", { name: "Generate pairing code" }).click();
  const pairingPanel = page.getByRole("heading", { name: "Pair a desktop" }).locator("..");
  const code = await pairingPanel.getByRole("status").textContent();
  const paired = await page.request.post("/api/v2/device/pair", { data: { code, name: "Test laptop", platform: "windows" } });
  expect(paired.status()).toBe(201);
  const { token } = await paired.json();
  await page.reload();
  await expect(page.getByText(/Test laptop · windows/)).toBeVisible();
  await page.getByText("Device write scope").click();
  await page.getByLabel("Restrict to selected buckets").check();
  await page.getByRole("button", { name: "Save device scope" }).click();
  await expect.poll(async () => {
    const r = await page.request.get("/api/v2/device/buckets", { headers: { Authorization: `Bearer ${token}` } });
    return (await r.json()).buckets.length;
  }).toBe(0);
  page.once("dialog", (dialog) => void dialog.accept());
  await page.getByRole("button", { name: "Revoke" }).click();
  await expect(page.getByText(/Test laptop · windows · Revoked/)).toBeVisible();
  expect((await page.request.get("/api/v2/device/buckets", { headers: { Authorization: `Bearer ${token}` } })).status()).toBe(401);
  await settingsNav.getByRole("link", { name: "webhooks" }).click();
  await expect(page.getByLabel("FILE_UPLOAD", { exact: true })).toBeVisible();
  await settingsNav.getByRole("link", { name: "instance" }).click();
  await expect(page.getByRole("heading", { name: "Domain" })).toBeVisible();
  await settingsNav.getByRole("link", { name: "email" }).click();
  await expect(page.getByLabel("SMTP host")).toBeVisible();
  await settingsNav.getByRole("link", { name: "backups" }).click();
  await expect(page.getByRole("button", { name: "Export backup" })).toBeVisible();
  await settingsNav.getByRole("link", { name: "health" }).click();
  await expect(page.getByRole("heading", { name: "Health" })).toBeVisible();
  await mainNav.getByRole("link", { name: "Activity" }).click();
  await expect(page.getByText(/\d+ events/)).toBeVisible();
  await mainNav.getByRole("link", { name: "Storage" }).click();
  await expect(page.getByRole("heading", { name: "Your storage" })).toBeVisible();
  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole("button", { name: "Open menu" }).click();
  await expect(page.getByRole("dialog", { name: "Menu" }).getByRole("link", { name: "Teams" })).toBeVisible();
  if (process.env.FB_VISUAL_CHECK === "1") await page.screenshot({ path: testInfo.outputPath("mobile.png") });
  await page.getByRole("button", { name: "Close menu" }).click();
  await page.getByRole("button", { name: /Switch to (dark|light) theme/ }).click();
  await expect(page.locator("html")).toHaveAttribute("data-theme", /paper|studio/);
  expect(problems).toEqual([]);
});
