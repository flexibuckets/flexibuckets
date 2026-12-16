import { expect, test } from "@playwright/test";

const name = "Ada Admin";
const email = "ada@example.com";
const password = "correct horse battery";

test("fresh instance: setup -> shell -> sign out -> sign in", async ({ page }) => {
  await page.goto("/");
  await expect(page).toHaveURL(/\/setup$/);

  await page.getByLabel("Name").fill(name);
  await page.getByLabel("Email").fill(email);
  await page.getByLabel("Password").fill(password);
  await page.getByRole("button", { name: "Create admin account" }).click();

  await expect(page.getByText("Connect your first bucket")).toBeVisible();
  await page.reload();
  await expect(page.getByText("Connect your first bucket")).toBeVisible(); // cookie session survives

  const html = page.locator("html");
  const before = await html.getAttribute("data-theme");
  await page.getByRole("button", { name: /Switch to (dark|light) theme/ }).click();
  const after = await html.getAttribute("data-theme");
  expect(after).not.toBe(before);
  await page.reload();
  await expect(html).toHaveAttribute("data-theme", after!);

  await page.getByRole("button", { name: "Account menu" }).click();
  await page.getByRole("menuitem", { name: "Sign out" }).click();
  await expect(page).toHaveURL(/\/signin/);

  await page.getByLabel("Email").fill(email);
  await page.getByLabel("Password").fill("not the password");
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("alert")).toContainText("Invalid email or password");

  await page.getByLabel("Password").fill(password);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByText("Connect your first bucket")).toBeVisible();
});

test("deep link and v1 redirect", async ({ page, request }) => {
  const r = await request.get("/dashboard/anything", { maxRedirects: 0 });
  expect(r.status()).toBe(301);
  expect(r.headers().location).toBe("/");

  const api = await request.get("/api/v2/nope");
  expect(api.status()).toBe(404);
  expect(await api.json()).toEqual({ error: "Not found" });

  await page.goto("/b/whatever?folder=1");
  await expect(page).toHaveURL(/\/signin\?next=/);
});

test("no console errors and no CSP violations on sign-in", async ({ page }) => {
  const problems: string[] = [];
  page.on("console", (m) => {
    const text = m.text();
    // The guard probes /auth/me while signed out; the browser logs that expected 401 itself.
    if (/status of 401/.test(text)) return;
    if (m.type() === "error" || /content security policy/i.test(text)) problems.push(text);
  });
  page.on("pageerror", (e) => problems.push(String(e)));
  page.on("requestfailed", (r) => problems.push(`failed: ${r.url()}`));
  await page.goto("/signin");
  await expect(page.getByRole("button", { name: "Sign in" })).toBeVisible();
  await page.evaluate(() => document.fonts.ready);
  expect(problems).toEqual([]);
});
