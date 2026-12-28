import { test, expect, type Page } from "@playwright/test";

/** The credentials make-e2e's own harness expects; nothing else knows them. */
const USERNAME = "admin";
const PASSWORD = "TestPass123!TestPass";

/** Mounted read-only into the instance by the harness. */
const LIBRARY_ROOT = "/library";
/** The user's test library, mounted read-only by the harness. */
const MOUNTED_MUSIC = "/media/music";
// A real release folder, named in Makefile.local (E2E_IMPORT_FOLDER) so no library name is in git.
const DOWNLOAD_FIXTURE = process.env.E2E_IMPORT_FIXTURE ?? "";

/** The suite runs in order against one instance: step 2 needs step 1's account,
 *  and the import needs the library. Playwright's default is parallel files,
 *  which would race on the same server. */
test.describe.configure({ mode: "serial" });

test("a fresh install can be set up, and lands on the dashboard", async ({ page }) => {
  await page.goto("/");

  await expect(page.getByRole("heading", { name: "Set up Solarr" })).toBeVisible();
  await page.getByLabel("Username").fill(USERNAME);
  await page.getByLabel("Password", { exact: true }).fill(PASSWORD);
  await page.getByLabel("Repeat password").fill(PASSWORD);
  await page.getByRole("button", { name: /create/i }).click();

  // The assistant's fresh start: keep the default languages, make one Music library on the writable root, skip the rest.
  await page.getByText("Fresh start").click();
  await expect(page.getByRole("heading", { name: "Which languages do you want?" })).toBeVisible();
  await page.getByRole("button", { name: "Next", exact: true }).click();

  await expect(page.getByRole("heading", { name: "Where is your media?" })).toBeVisible();
  await page.getByRole("button", { name: "Add a library" }).click();
  await page.getByLabel("Library folder").fill(LIBRARY_ROOT);
  await page.keyboard.press("Escape");
  for (const heading of ["How good should your files be?", "Find and download", "Optional features"]) {
    await page.getByRole("button", { name: "Next", exact: true }).click();
    await expect(page.getByRole("heading", { name: heading })).toBeVisible();
  }
  await page.getByRole("button", { name: "Next", exact: true }).click();
  await page.getByRole("button", { name: "Finish setup" }).click();
  await expect(page.getByRole("heading", { name: "All set up" })).toBeVisible();
  await page.getByRole("button", { name: "Go to the library" }).click();

  await expect(page.getByRole("heading", { name: "Set up Solarr" })).toBeHidden();
});

// The 2026-09-19 finding: a default install could add a root folder and then had
// no way at all to create a library, because AddLibrary was gated to the advanced
// tier. M1 acceptance 1 and 8 both require this at the normal tier.
test("a library can be created at the default tier", async ({ page }) => {
  await signIn(page);
  await page.goto("/settings/libraries");

  await expect(page.getByRole("heading", { name: "Libraries", level: 1 })).toBeVisible();
  await page.getByRole("button", { name: "Add library" }).last().click();
  const dialog = page.getByRole("dialog");

  // TV, not Music: the wizard has already made a Music library, so adding
  // one here would be refused as a duplicate and a Music assertion would
  // pass on the wizard's own library whatever this page did. The name is
  // left blank on purpose -- a library with no name of its own is named
  // after its media type (2026-09-19).
  await dialog.getByRole("combobox", { name: "Media type" }).selectOption("tv");
  await dialog.getByRole("button", { name: "Add library" }).click();
  await expect(dialog).toBeHidden();

  // The tree is the dashboard's sidebar; Settings has its own.
  await page.goto("/");
  await expect(page.getByRole("navigation").getByText("TV", { exact: true })).toBeVisible();
});

// What the 2026-09-13 correction was about: the tree a default install actually
// shows. Import and Unidentified were advanced until 2026-09-19, so a normal user
// could reach neither.
test("the default tier shows the whole library tree", async ({ page }) => {
  await signIn(page);
  await page.goto("/");

  const nav = page.getByRole("navigation").first();
  await nav.getByText("Music", { exact: true }).first().click();

  // The sidebar lists a library's levels; its other pages are the tabs above every level (2026-12).
  for (const entry of ["Artists", "Albums", "Tracks", "Labels"]) {
    // A level shows its count beside its name once the library has been counted.
    await expect(nav.getByRole("link", { name: new RegExp(`^${entry}( [\\d,]+)?$`) })).toBeVisible();
  }
  await nav.getByRole("link", { name: /^Albums( [\d,]+)?$/ }).click();
  for (const tab of ["Browse", "Wanted", "Insights", "Files"]) {
    await expect(page.getByRole("link", { name: new RegExp(`^${tab}( [\\d,]+)?$`) }).last()).toBeVisible();
  }

  // Unidentified is what a library's Files opens on; Packs is expert only.
  await page.getByRole("link", { name: /^Files( [\d,]+)?$/ }).last().click();
  await expect(page.getByRole("link", { name: /^Unidentified/ }).first()).toBeVisible();
  await expect(page.getByRole("link", { name: "Packs", exact: true })).toBeHidden();
});

// The whole import path end to end, without placing anything until asked:
// preview holds the unit, the bulk commit places it, the revert undoes it.
test("a folder previews, commits and reverts", async ({ page }) => {
  await signIn(page);
  await page.goto("/library/1/import");

  await page.getByLabel("Source path").fill(DOWNLOAD_FIXTURE);
  // The path picker's list covers the options below it until it is closed.
  await page.keyboard.press("Escape");
  // Preview is folded under Options since 2026-12.
  await page.getByText("Options", { exact: true }).click();
  await page.getByRole("switch", { name: "Preview first" }).click();
  await page.locator("button", { hasText: /^Import$/ }).last().click();

  // The session's units show once it is picked in the list.
  await expect(page.getByText(DOWNLOAD_FIXTURE).first()).toBeVisible({ timeout: 90_000 });
  await page.getByText(DOWNLOAD_FIXTURE).first().click();
  const held = page.getByRole("button", { name: /place all identified \([1-9]\d*\)/i });
  await expect(held).toBeVisible({ timeout: 90_000 });

  page.once("dialog", (dialog) => dialog.accept());
  await held.click();
  await expect(page.getByText(/[1-9]\d* committed/)).toBeVisible({ timeout: 60_000 });

  await expect(page.getByTitle("Revert this session")).toBeVisible();
  await page.getByTitle("Revert this session").click();
  await page.getByRole("dialog").getByRole("button", { name: "Revert", exact: true }).click();
  await expect(page.getByText("REVERTED").first()).toBeVisible({ timeout: 60_000 });
});

// The path picker and dismissal, both from the 2026-09-19 review: a folder is
// reached by browsing rather than remembering, and a finished session can be
// put away again.
test("a source path can be browsed, and a finished session dismissed", async ({ page }) => {
  await signIn(page);
  await page.goto("/library/1/import");

  const field = page.getByLabel("Source path");
  await field.fill("/media/down");
  await expect(page.getByRole("button", { name: "download", exact: true })).toBeVisible();
  await page.getByRole("button", { name: "download", exact: true }).click();
  await expect(field).toHaveValue("/media/download/");

  const dismiss = page.getByTitle(/Dismiss this session/);
  const before = await dismiss.count();
  expect(before).toBeGreaterThan(0);
  await dismiss.first().click();
  await expect(dismiss).toHaveCount(before - 1);
});

/** Images in the page that have really loaded, not merely been requested. The page is reloaded first: a picture
 *  that was missing when the wall rendered stays a placeholder until the next visit. */
async function loadedImages(page: Page): Promise<number> {
  await page.reload();
  await page.waitForTimeout(3_000);
  return page
    .locator("main img")
    .evaluateAll((images) => images.filter((image) => (image as HTMLImageElement).complete && (image as HTMLImageElement).naturalWidth > 0).length);
}

// The 2026-09-13 finding, kept from happening again: artist images and album covers were declared done while
// none had ever been fetched. This scans the mounted library (read-only, ~1,100 files) with the real
// metadata providers and waits for the walls to show real pictures.
test("a scan fills the artist wall with photos and the album wall with covers", async ({ page }) => {
  test.setTimeout(14 * 60_000);
  await signIn(page);

  await page.goto("/storage/roots");
  // The page holds the download folders' form too, with a Path of its own.
  const form = page.locator("form").filter({ has: page.getByRole("button", { name: /add root folder/i }) });
  await form.getByLabel("Path").fill(MOUNTED_MUSIC);
  // Named explicitly: the form's default is the first library listed, which is not always Music.
  await form.getByRole("combobox").selectOption({ label: "Music (Music)" });
  await form.getByRole("button", { name: /add root folder/i }).click();
  await expect(page.getByText(MOUNTED_MUSIC).first()).toBeVisible();

  // The scan starts on attach; the Albums count says what it found once the recount runs, up to five minutes after the last one.
  await expect.poll(async () => albumCount(page), { timeout: 8 * 60_000, intervals: [5_000] }).toBeGreaterThan(0);
  await page.goto("/library/1/artists");

  // Photos come from the providers in the background, a few a minute at MusicBrainz's pace.
  await expect.poll(async () => loadedImages(page), { timeout: 6 * 60_000, intervals: [5_000] }).toBeGreaterThan(2);
  await page.screenshot({ path: "/e2e-out/artists-wall.png" });

  // One person page for every library: the artist's own section lists the discography by release type.
  await page.locator('a[href^="/library/1/people/"]').first().click();
  await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
  await expect(page.getByText(/^(Albums|EPs|Singles|Not yet classified) \(\d+\)$/).first()).toBeVisible();
  await page.screenshot({ path: "/e2e-out/artist-page.png", fullPage: true });

  // The global People list holds the same people, from every library the viewer may read.
  await page.goto("/people");
  await expect.poll(async () => loadedImages(page), { timeout: 60_000, intervals: [3_000] }).toBeGreaterThan(2);
  await page.screenshot({ path: "/e2e-out/people.png" });

  await page.goto("/library/1/albums");
  await expect.poll(async () => loadedImages(page), { timeout: 6 * 60_000, intervals: [5_000] }).toBeGreaterThan(2);
  await page.screenshot({ path: "/e2e-out/albums-wall.png" });

  // One work page for every type (R1.6): an album opens inside its library as Lidarr's, its tracklist on Overview.
  await page.locator('main a[href^="/library/1/works/"]').first().click();
  // A click shows the album beside the wall; the panel leads to its page.
  await page.getByRole("link", { name: "Open page" }).click();
  await expect(page).toHaveURL(/\/library\/1\/works\/\d+$/);
  await expect(page.getByRole("heading", { name: "Tracks" })).toBeVisible();
  await page.screenshot({ path: "/e2e-out/album-page.png", fullPage: true });
  for (const tab of ["Files", "History", "Search"]) {
    await page.getByRole("link", { name: tab, exact: true }).last().click();
    await expect(page).toHaveURL(new RegExp(`/works/\\d+/${tab.toLowerCase()}$`));
  }
  await page.getByRole("button", { name: "Edit", exact: true }).click();
  await expect(page.getByRole("dialog")).toBeVisible();
  await page.screenshot({ path: "/e2e-out/album-edit.png" });
});

// 2026-10-04: the bin shows what it holds and can be emptied by hand.
test("the recycle bin lists its contents and offers to empty it", async ({ page }) => {
  await signIn(page);
  await page.goto("/storage/recycle-bin");
  await expect(page.getByRole("heading", { name: "Recycle bin" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Empty recycle bin" })).toBeVisible();
  await page.screenshot({ path: "/e2e-out/recycle-bin.png" });
});

// 2026-10-04: target qualities are named and shared, and language profiles sit beneath them.
test("a target quality can be made under quality profiles, and language profiles are there too", async ({ page }) => {
  await signIn(page);
  await page.goto("/quality-profiles");
  await expect(page.getByRole("heading", { name: "Target qualities" })).toBeVisible();
  await page.getByRole("button", { name: "Languages", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Language profiles" })).toBeVisible();
  await page.getByRole("button", { name: "Target qualities", exact: true }).click();

  await page.getByRole("button", { name: "New target" }).click();
  await page.getByLabel("Name").first().fill("E2E 1080p");
  for (const group of ["Container", "Video", "Audio"]) {
    await expect(page.getByRole("group", { name: group, exact: true })).toBeVisible();
  }
  await page.screenshot({ path: "/e2e-out/target-form.png" });
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByText("E2E 1080p")).toBeVisible();
  await page.getByRole("button", { name: "Remove target E2E 1080p" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Remove", exact: true }).click();
  await expect(page.getByText("E2E 1080p")).toBeHidden();
});

// 2026-10-04: Sonarr's custom filter, on the music library's Albums level.
test("a custom filter can be built on the Albums level", async ({ page }) => {
  await signIn(page);
  await page.goto("/library/1/albums");
  // Exact: the tag dropdown beside it is "Filter by tags".
  await page.getByRole("button", { name: "Filter", exact: true }).click();
  await page.getByRole("menuitem", { name: "Custom filter…" }).click();
  await page.getByLabel("Field", { exact: true }).selectOption("year");
  await page.getByLabel("Condition", { exact: true }).selectOption("gt");
  await page.getByLabel("Value", { exact: true }).fill("1900");
  await page.getByRole("button", { name: "Apply" }).click();
  await expect(page).toHaveURL(/where=/);
  await expect(page.getByRole("button", { name: "Custom filter" })).toBeVisible();
  await page.screenshot({ path: "/e2e-out/albums-filter.png" });

  // Named, a filter is kept in the menu and applies again from there.
  await page.getByRole("button", { name: "Custom filter" }).click();
  await page.getByRole("menuitem", { name: "Save this filter…" }).click();
  await page.getByLabel("Name", { exact: true }).fill("Newer albums");
  await page.getByRole("button", { name: "Save and apply" }).click();
  await expect(page.getByRole("button", { name: "Newer albums" })).toBeVisible();
  await page.getByRole("button", { name: "Newer albums" }).click();
  await page.getByRole("menuitem", { name: "Everything" }).click();
  await expect(page).not.toHaveURL(/where=/);
  await page.getByRole("button", { name: "Filter", exact: true }).click();
  await page.getByRole("menuitem", { name: "Newer albums" }).click();
  await expect(page).toHaveURL(/where=/);
  await page.screenshot({ path: "/e2e-out/albums-saved-filter.png" });
});

/** The Albums count the tree shows, read from the API the tree reads: the page itself only refreshes it on navigation. */
async function albumCount(page: Page): Promise<number> {
  const response = await page.request.get("/api/v1/libraries");
  if (!response.ok()) return 0;
  const libraries = (await response.json()) as { id: number; levels: { key: string; count?: number }[] }[];
  return libraries.find((library) => library.id === 1)?.levels.find((level) => level.key === "albums")?.count ?? 0;
}

async function signIn(page: Page) {
  await page.goto("/");
  const username = page.getByLabel("Username");
  if (!(await username.isVisible().catch(() => false))) return; // already signed in
  await username.fill(USERNAME);
  await page.getByLabel("Password", { exact: true }).fill(PASSWORD);
  await page.getByRole("button", { name: /sign in|log in/i }).click();
  await expect(username).toBeHidden();
}

// 2026-11-21: screens that were built and never opened render without the error screen, and keep a screenshot to read.
const SCREENS = [
  "/settings/general", "/settings/scheduler", "/settings/database", "/settings/disk", "/settings/cache", "/settings/user",
  "/settings/backups", "/settings/network", "/settings/tags", "/settings/logs", "/settings/metadata", "/settings/libraries",
  "/storage/import", "/storage/rename", "/storage/duplicates", "/library/1/duplicates", "/library/health", "/unidentified",
  "/connections/indexers", "/connections/downloaders",
];
for (const route of SCREENS) {
  test(`${route} opens without the error screen`, async ({ page }) => {
    await signIn(page);
    await page.goto(route);
    await expect(page.locator("main, [role=main], #root").first()).toBeVisible();
    await page.waitForTimeout(800);
    await expect(page.getByRole("alert")).toHaveCount(0);
    await page.screenshot({ path: `/e2e-out/screen${route.replace(/\//g, "-")}.png` });
  });
}

test("General settings offers to read unreadable files again", async ({ page }) => {
  await signIn(page);
  await page.goto("/settings/general");
  await page.getByRole("button", { name: "Read unreadable files again" }).click();
  await expect(page.getByText(/files will be read again in the background/)).toBeVisible();
});
