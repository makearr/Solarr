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

test("something new is found from the dashboard's search box and added", async ({ page }) => {
  await signIn(page);
  await page.goto("/");
  await page.getByRole("combobox", { name: "Find something new to add" }).first().fill("garden");
  const results = page.getByRole("listbox", { name: "Search results" });
  const addable = results.getByRole("option").filter({ hasText: "Add" }).first();
  await expect(addable).toBeVisible({ timeout: 90_000 });
  await addable.click();
  // A title with choices opens a dialog; a plain one is added at once.
  const dialog = page.getByRole("dialog");
  if (await dialog.isVisible().catch(() => false)) await dialog.getByRole("button", { name: /^Add/ }).last().click();
  await expect(page.getByText(/added/i).first()).toBeVisible({ timeout: 60_000 });
});

test("a library is taken out of the sidebar and put back", async ({ page }) => {
  await signIn(page);
  await page.goto("/settings/libraries");
  const pin = page.getByRole("switch", { name: "Keep TV in the sidebar" });
  await expect(pin).toBeChecked();
  await pin.click();
  await expect(pin).not.toBeChecked();
  await page.reload();
  await expect(pin).not.toBeChecked();
  await pin.click();
  await expect(pin).toBeChecked();
});

test("a dashboard widget is moved and the place is kept", async ({ page }) => {
  await signIn(page);
  await page.goto("/");
  const order = () => page.locator("main section[aria-label]").evaluateAll((sections) => sections.map((section) => section.getAttribute("aria-label")));
  await page.getByRole("button", { name: "Customize" }).click();
  const before = await order();
  await page.getByRole("button", { name: /^Move and resize:/ }).last().click();
  await page.getByRole("menuitem", { name: "Move earlier" }).click();
  // The menu stays open for further steps.
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "Done", exact: true }).click();
  await page.reload();
  await expect.poll(order).not.toEqual(before);
});

// The harness leaves one untagged tone in the library, which nothing can identify.
test("a Review item is resolved", async ({ page }) => {
  await signIn(page);
  const row = page.getByRole("link", { name: /e2e-unknown/ });
  await expect
    .poll(async () => {
      await page.goto("/review/unidentified");
      await page.waitForTimeout(2_000);
      return row.count();
    }, { timeout: 90_000 })
    .toBeGreaterThan(0);
  await row.first().click();
  await page.getByRole("button", { name: "This is not media" }).click();
  await page.getByRole("button", { name: "Not media", exact: true }).click();
  await page.goto("/review/unidentified");
  await expect(page.getByRole("heading", { name: "Unidentified", level: 1 })).toBeVisible();
  await expect(row).toHaveCount(0);
});
