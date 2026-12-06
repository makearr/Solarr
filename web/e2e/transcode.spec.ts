import { test, expect, type Page } from "@playwright/test";

const USERNAME = "admin";
const PASSWORD = "TestPass123!TestPass";

async function signIn(page: Page) {
  await page.goto("/");
  const username = page.getByLabel("Username");
  if (!(await username.isVisible().catch(() => false))) return;
  await username.fill(USERNAME);
  await page.getByLabel("Password", { exact: true }).fill(PASSWORD);
  await page.getByRole("button", { name: /sign in|log in/i }).click();
  await expect(username).toBeHidden();
}

test("Transcode opens with the master switch off, the hardware card and its file list", async ({ page }) => {
  await signIn(page);
  const summary = await page.request.get("/api/v1/transcode/summary");
  expect(summary.ok()).toBe(true);
  expect(((await summary.json()) as { enabled: boolean }).enabled).toBe(false);

  // Transcode is an advanced-tier page; the tier goes back at the end for the files after this one.
  expect((await page.request.patch("/api/v1/me/tier", { data: { tier: "advanced" } })).ok()).toBe(true);
  await page.goto("/transcode");
  await expect(page.getByText("Transcoding", { exact: true }).first()).toBeVisible();
  await page.goto("/transcode?page=settings");
  await expect(page.getByText("Hardware", { exact: true })).toBeVisible();
  await expect(page.getByText("Something went wrong")).toBeHidden();

  await page.goto("/transcode?page=files");
  // Empty on its own; after the smoke suite's scan it lists the judged files even with the switch off.
  await expect(page.getByText("No files match.").or(page.getByRole("columnheader", { name: "Why" }))).toBeVisible();
  expect((await page.request.patch("/api/v1/me/tier", { data: { tier: "normal" } })).ok()).toBe(true);
});
