import { describe, expect, test } from "vitest";

import { MOVED, type MovedContext, type Target } from "./moved";
import { router } from "./router";

const administrator: MovedContext = { administrator: async () => true };

/** The route the router would take for an address, by its declared path. */
function routeOf(path: string): string | undefined {
  return router.getMatchedRoutes(path)[2]?.fullPath;
}

const fill = (target: Target) => Object.entries(target.params ?? {}).reduce((path, [key, value]) => path.replace(`$${key}`, value), target.to);

/** One step: the rule of the route an address matches. */
async function step(address: string, context = administrator): Promise<Target | undefined> {
  const url = new URL(address, "http://x");
  const [, params, route] = router.getMatchedRoutes(url.pathname);
  const rule = route && MOVED[route.fullPath];
  return rule?.(Object.fromEntries(url.searchParams), params, context);
}

describe("addresses that moved", () => {
  test.each([
    ["/activity", "/downloads"], ["/activity/queue", "/downloads"], ["/activity/history", "/history"],
    ["/activity/notifications", "/history/notifications"], ["/activity/jobs", "/history/jobs"],
    ["/activity/requests", "/review/requests"], ["/wanted?tab=recent&library=3", "/history/added?library=3"],
    ["/files?page=import", "/import"], ["/files", "/files/tag-changes"], ["/storage/import", "/import"],
    ["/files?page=tag-changes", "/files/tag-changes"], ["/files?page=recycle-bin", "/files/recycle-bin"], ["/storage/recycle-bin", "/files/recycle-bin"],
    ["/files?page=unidentified", "/review/unidentified"], ["/files?page=duplicates", "/review/duplicates"], ["/files?page=defective", "/review/defective"],
    ["/files?page=belongs-elsewhere", "/review/wrong-library"], ["/files?page=findings", "/review/problems"], ["/library/findings", "/review/problems"],
    ["/files?page=duplicates&kind=same", "/review/duplicates?kind=same"],
    ["/unidentified", "/review/unidentified"], ["/unidentified?category_id=3", "/library/3/unidentified"], ["/unidentified/9", "/review/unidentified/9"],
    ["/storage/duplicates", "/review/duplicates"], ["/storage/belongs-elsewhere", "/review/wrong-library"], ["/storage/rename", "/files/rename"],
    ["/storage/folders", "/storage"], ["/storage/roots", "/storage"], ["/storage/downloads", "/storage"],
    ["/storage/moves", "/files/moves"], ["/moves", "/files/moves"],
    ["/transcode", "/transcoding"], ["/transcode?page=overview", "/transcoding"], ["/transcode?page=queue", "/transcoding/queue"],
    ["/transcode?page=files", "/transcoding/files"], ["/transcode?page=history", "/transcoding/history"],
    ["/transcode?page=settings", "/settings/transcoding"], ["/settings/transcode", "/settings/transcoding"], ["/settings/transcode/files", "/transcoding/files"],
    ["/connections/import-lists", "/settings/import-lists"], ["/connections/rules", "/settings/rules"],
    ["/quality-profiles", "/settings/quality"], ["/library/3/config/language", "/settings/quality"],
    ["/settings/nodes", "/nodes"], ["/settings/scheduler", "/status/schedule"], ["/settings/logs", "/status/logs"],
    ["/settings/backups", "/status/backups"], ["/settings/about", "/status/about"],
    ["/users", "/settings/users"], ["/settings/webui", "/settings/appearance"], ["/library/health", "/status"],
    ["/libraries", "/settings/libraries"], ["/settings/blocklist", "/settings/blocklists"], ["/settings/arr", "/connections/arr"],
  ])("%s goes to %s in one step", async (from, want) => {
    const target = await step(from);
    expect(target).toBeDefined();
    const url = new URL(want, "http://x");
    expect(fill(target!)).toBe(url.pathname);
    expect(target!.search).toEqual(Object.fromEntries(url.searchParams));
    expect(routeOf(url.pathname)).toBeDefined();
    expect(await step(want)).toBeUndefined();
  });

  test("a user who is no administrator goes to their own pages", async () => {
    const user: MovedContext = { administrator: async () => false };
    expect((await step("/activity/requests", user))?.to).toBe("/discover/requests");
    expect((await step("/libraries", user))?.to).toBe("/");
  });
});

// Every path router.tsx declared at v2026.12.3.2268: a bookmark of the last release still opens something.
const RELEASED = [
  "/", "/activity", "/activity/history", "/activity/jobs", "/activity/notifications", "/activity/queue", "/activity/requests", "/add", "/calendar",
  "/connections", "/connections/arr", "/connections/downloaders", "/connections/import-lists", "/connections/indexers", "/connections/indexers/add",
  "/connections/indexers/add/setup", "/connections/instances", "/connections/media-servers", "/connections/rules", "/connections/webhooks",
  "/crossovers/$id", "/discover", "/files", "/import", "/libraries", "/library", "/library/$categoryId", "/library/$categoryId/$level",
  "/library/$categoryId/activity", "/library/$categoryId/add", "/library/$categoryId/check", "/library/$categoryId/collections/$franchiseId",
  "/library/$categoryId/config/$section", "/library/$categoryId/config/file-management", "/library/$categoryId/config/import-lists",
  "/library/$categoryId/config/language", "/library/$categoryId/config/metadata", "/library/$categoryId/config/naming",
  "/library/$categoryId/config/quality", "/library/$categoryId/config/rules", "/library/$categoryId/defects", "/library/$categoryId/discover",
  "/library/$categoryId/duplicates", "/library/$categoryId/external/$provider/$externalId", "/library/$categoryId/import",
  "/library/$categoryId/networks/$networkId", "/library/$categoryId/organisations/$organisationId", "/library/$categoryId/overview",
  "/library/$categoryId/packs", "/library/$categoryId/people/$personId", "/library/$categoryId/seasonpass", "/library/$categoryId/series/$seriesId",
  "/library/$categoryId/statistics", "/library/$categoryId/wanted", "/library/$categoryId/watched", "/library/$categoryId/works/$workId",
  "/library/$categoryId/works/$workId/$tab", "/library/findings", "/library/health", "/moves", "/organisations/$id", "/people", "/people/$id",
  "/quality-profiles", "/read/$mediaObjectId", "/settings", "/settings/about", "/settings/arr", "/settings/backups", "/settings/blocklist",
  "/settings/blocklists", "/settings/cache", "/settings/database", "/settings/discover", "/settings/disk", "/settings/general",
  "/settings/libraries", "/settings/logs", "/settings/metadata", "/settings/network", "/settings/nodes", "/settings/player", "/settings/providers",
  "/settings/scheduler", "/settings/searching", "/settings/subtitles", "/settings/tags", "/settings/transcode", "/settings/transcode/files",
  "/settings/user", "/settings/webui", "/statistics", "/storage/belongs-elsewhere", "/storage/downloads", "/storage/duplicates", "/storage/folders",
  "/storage/import", "/storage/moves", "/storage/packs", "/storage/recycle-bin", "/storage/rename", "/storage/roots", "/transcode", "/unidentified",
  "/unidentified/$mediaObjectId", "/users", "/wanted", "/works/$id", "/works/$id/$tab",
];

test.each(RELEASED)("%s still resolves to a page", (path) => {
  expect(routeOf(path.replace(/\$\w+/g, "1"))).toBeDefined();
});
