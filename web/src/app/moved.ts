/** The addresses of the last release that lead somewhere else now. One entry is one step: no target is itself listed
 *  here, so nothing is redirected twice. */

type Search = Readonly<Record<string, unknown>>;

export interface Target {
  readonly to: string;
  readonly params?: Readonly<Record<string, string>>;
  readonly search: Search;
}

/** What a redirect may need to ask the server; only the rules that need it do. */
export interface MovedContext {
  readonly administrator: () => Promise<boolean>;
}

type Rule = (search: Search, params: Readonly<Record<string, string>>, context: MovedContext) => Target | undefined | Promise<Target>;

const without = (search: Search, ...keys: string[]): Search => Object.fromEntries(Object.entries(search).filter(([key]) => !keys.includes(key)));
const to = (path: string): Rule => (search) => ({ to: path, search });

const FILES_PAGES: Readonly<Record<string, string>> = {
  import: "/files",
  "tag-changes": "/files/tag-changes",
  "recycle-bin": "/files/recycle-bin",
  unidentified: "/review/unidentified",
  duplicates: "/review/duplicates",
  defective: "/review/defective",
  "belongs-elsewhere": "/review/wrong-library",
  findings: "/review/problems",
};

const TRANSCODE_PAGES: Readonly<Record<string, string>> = {
  overview: "/transcoding",
  queue: "/transcoding/queue",
  files: "/transcoding/files",
  history: "/transcoding/history",
  settings: "/settings/transcoding",
};

/** Keyed by the router's path; a path that is also a page answers undefined to stay on it. */
export const MOVED: Readonly<Record<string, Rule>> = {
  "/activity": to("/downloads"),
  "/activity/queue": to("/downloads"),
  "/activity/history": to("/history"),
  "/activity/notifications": to("/history/notifications"),
  "/activity/jobs": to("/history/jobs"),
  "/activity/requests": async (search, _params, context) => ({ to: (await context.administrator()) ? "/review/requests" : "/discover/requests", search }),
  "/wanted": (search) => (search.tab === "recent" ? { to: "/history/added", search: without(search, "tab") } : undefined),
  "/files": (search) => (search.page === undefined ? undefined : { to: FILES_PAGES[String(search.page)] ?? "/files", search: without(search, "page") }),
  "/import": (search) => ({ to: "/files", search: without(search, "page") }),
  "/storage/import": (search) => ({ to: "/files", search: without(search, "page") }),
  "/storage/recycle-bin": (search) => ({ to: "/files/recycle-bin", search: without(search, "page") }),
  "/library/findings": to("/review/problems"),
  "/unidentified": (search) =>
    search.category_id === undefined
      ? { to: "/review/unidentified", search }
      : { to: "/library/$categoryId/unidentified", params: { categoryId: String(search.category_id) }, search: without(search, "category_id") },
  "/unidentified/$mediaObjectId": (search, params) => ({ to: "/review/unidentified/$mediaObjectId", params, search }),
  "/storage/duplicates": to("/review/duplicates"),
  "/storage/belongs-elsewhere": to("/review/wrong-library"),
  "/storage/rename": to("/files/rename"),
  "/storage/folders": to("/storage"),
  "/storage/roots": to("/storage"),
  "/storage/downloads": to("/storage"),
  "/storage/moves": to("/files/moves"),
  "/moves": to("/files/moves"),
  "/transcode": (search) => ({ to: TRANSCODE_PAGES[String(search.page ?? "overview")] ?? "/transcoding", search: without(search, "page") }),
  "/settings/transcode": to("/settings/transcoding"),
  "/settings/transcode/files": (search) => ({ to: "/transcoding/files", search: without(search, "page") }),
  "/connections/import-lists": to("/settings/import-lists"),
  "/connections/rules": to("/settings/rules"),
  "/quality-profiles": to("/settings/quality"),
  "/library/$categoryId/config/language": to("/settings/quality"),
  "/settings/nodes": to("/nodes"),
  "/settings/scheduler": to("/status/schedule"),
  "/settings/logs": to("/status/logs"),
  "/settings/backups": to("/status/backups"),
  "/settings/about": to("/status/about"),
  "/users": to("/settings/users"),
  "/settings/webui": to("/settings/appearance"),
  "/library/health": to("/status"),
  "/libraries": async (search, _params, context) => ({ to: (await context.administrator()) ? "/settings/libraries" : "/", search }),
  "/settings/blocklist": to("/settings/blocklists"),
  "/settings/arr": to("/connections/arr"),
};
