# Web interface

> **Level: 🔴 Expert.** For contributors: the frontend's structure.

Vite, React, TanStack Query and Tailwind, served from `embed.FS` (ADR-19, ADR-31).

## Where the bundle lives

`make web` writes it to `internal/api/webui/dist`, not `web/dist`: an embed pattern cannot climb
out of its own package directory.

Nothing in it is committed, but the directory must exist or `go:embed` has no pattern to match
and a clean checkout fails to build before anyone has run `make web`. Hence a kept `.gitkeep`,
the `all:` embed prefix so a dotfile still matches, and `emptyOutDir: false` so the build does
not delete it. The result is that building the interface leaves the tree clean, which
`make image` requires.

## Routing order

The interface handler answers everything it is given, because it cannot tell a client-side
route from a typo. It is registered **after** the API subtree, so chi leaves that subtree with
the NotFound handler in force when `Route` was called and a mistyped `/api/v1` path still
answers problem+json.

Move the registration above `Route` and every wrong API path returns the application shell with
status 200. `TestTheWebUINeverSwallowsAnAPIPath` holds that line.

## Caching

Fingerprinted assets are immutable; `index.html` is `no-cache`. The document names the current
hashed bundle, so a cached copy points at assets that no longer exist and the page loads blank.

## Theme

Applied by an inline script in `index.html` before first paint. Deciding it in React shows a
light flash on every load for anyone who chose dark.

This is the one thing kept in browser storage, because it is needed before any request can be
made. View state stays server-side per architecture section 21.2.

Two settings (2026-09-30): the mode (System, Light, Dark) and the colour scheme. A scheme in
`SCHEMES` (`src/lib/theme.ts`) names its light and dark token set; one with a single set (Nord) keeps it whatever the mode, and the mode picker is disabled for it. Stored as
`solarr.mode` and `solarr.scheme`. With nothing stored, the scheme is Solarr (`DEFAULT_SCHEME`).

The mode including System and the colour scheme are in the user menu and under Settings -> Appearance; both read and
write one shared choice (`src/lib/useTheme.ts`). A scheme with a single token set disables the mode.

A token set is a block of values in `src/index.css`, an entry in `THEMES`, and its place in
`SCHEMES` and in `index.html`'s pre-paint copy of it. The Lidarr, Sonarr and Radarr schemes
(2026-09-29) come light and dark; the light ones colour the sidebar and header differently from
the page. Those two elements carry `data-region="sidebar"` / `"header"`, and a scheme redefines
the same tokens inside that scope (plus `--color-header`, the header bar's ground, which is the
page's own everywhere else). No component names a scheme.

## Status bar

Left: the latest event (downloads, imports). Beside it, what is running now, from
`GET /system/activity`, polled every 3 s: the executor lists each job while it runs
(`jobs.Running`), and a handler reports through `job.Progress` (`Set`, `Add`, `SetTotal`). The
rate is measured over the last one to five minutes and the estimate is the rest at that rate;
without a total (a first scan, the cover sweep) the count is shown alone. Only job types with a
`Definition.Name` appear, so a one-second housekeeping job does not flicker in the bar; a
library's job is shown only to those who can see that library.

Each item (events, work running, download queue, public IP, server time, version) is switched on and placed by the
user in Settings -> Appearance (`ui.footer_items`, `src/lib/interfacePreferences.ts`); IP and time start off so a
screenshot shows neither. The gap opens after the last shown events or work item. The queue item polls `/queue`
every 15 s, and only while shown, since that asks the download clients.

## Remembered list views

A list's filters and sort are stored per user and list route (`list.view.<route with dots>`, `useRouteView`); a list
reached with a bare URL, from the sidebar or a typed address, gets its last view back, as the *Arrs do. A URL that
carries a view wins and becomes the remembered one. The title search is not kept. A list with a fixed opening order
(Customize) gets its filters back but not the order.

## Customize

`src/ui/Customize.tsx` is the one Customize button: a draft shows at once, Done saves it, Cancel and Escape drop it,
Reset goes back to the built-in arrangement. The dashboard and every library list use it. A list's look (`src/list/look.ts`:
poster size and what a poster shows, view and order it opens in, density, table columns, what a click does) is kept per
user in `list.look.<kind of list>`, one value for every library and single libraries' own, holding only what differs.
A click opens the title; "shows its overview at the side" is a choice on title lists. Where the opening view or order is
fixed, switching in the toolbar holds for the visit only.

Discover's rows are arranged with the same button (`src/app/discover/pageRows.ts`), one `discover.page.<all|library>`
value per page. `src/ui/Arrange.tsx` holds what dashboard widgets and Discover rows share: dragging, the corner menu and
the "add" drop-down.

## Navigation (ADR-54)

`src/app/sections.ts` is the one model of the navigation: groups (Overview, Libraries, Tasks, System), one sidebar entry
each, its pages as tabs, with the tier, role and condition (`discover`, `calendar`, `music`) that show them. A page never
knows it is a tab: `PageTabs.tsx` draws the title and the one tab row above whatever page the address names, and a page's
own `PageHeader` is portalled into that slot. A tab flagged `whole` (All, an overview) keeps the entry's name as title.
A tab the viewer may not open is absent. A library's tabs are Browse, Wanted, Files, Insights, Watched and Library
settings; its sidebar rows come from the types' `NavigationLevels`. Old addresses redirect in `src/app/moved.ts`
(`moved.test.ts` is the table), and `internal/archtest` keeps the addresses the server links to resolvable.

The top bar holds the search box (not on the Dashboard, Discover's suggestions or Settings, which have their own),
the notification bell and the user menu. Deep pages (a title, person, studio, collection) use `PageHeader` with an image
and breadcrumbs as their head.

## Dashboard

A grid of widgets (`src/app/dashboard/`: `widgets.tsx` declares each with its default size and whether it needs an
administrator, `DashboardGrid.tsx` places them). The layout is kept per person in `ui.dashboard_layout`; Customize
(see Customize below) moves, resizes, hides and adds widgets by pointer or by each widget's menu. An earlier `ui.dashboard_widgets` value is
still read.

The sidebar reads `GET /libraries`: each category the caller may see, with the entity levels
its media type declares (`NavigationLevels`, an ADR-23 extension point — core renders the
declaration and never learns what an album is) and each level's count from the `counter` table.

`/library/$categoryId/albums` is the existing `Library` screen (cover art, bulk actions,
configurable columns) unchanged in substance — only its category now comes from the route's own
path param rather than a `category_id` search param, which keeps the query cache key and "select
all matching" correctly scoped: both read `listQuery.filters`, so `category_id` is injected there
from the route rather than carried a second way.

`/library/$categoryId/$level` is `LibraryLevelList`, generic over `GET /libraries/{id}/{level}`'s
own generic row shape (`LibraryLevelItem`: id, title, subtitle, year). Only one media type exists
today, so there is no second real case yet to generalize a typed-per-level response from — a
level's own detail lives behind the existing typed detail endpoint a row links to
(`GET /works/{id}`, etc.), not in the list row itself. A level whose reader is not wired up yet
answers 503 with a real detail message, rendered as the list's own empty state, so "no data" and
"not built yet" are never confused for each other.

## The list core

`useLibraryList()` owns fetching, cursor pagination, sort and filter state, the selection model
and virtualisation. `ListTable` and `ListGrid` decide only what a row looks like — architecture
section 21.2's "built once, rendered twice".

**Selection is a query, not a set of rows** (section 21.7). "Select all matching" has to cover
items the virtualised list has never fetched, and deselecting three of 231 must not materialise
the other 228, so it is a mode plus a small exception set. The count is null until the server
reports a total: answering with the number of loaded rows would show "12 selected" to someone
who asked for all 231.

Changing a filter clears the selection. Keeping it would act on rows the user can no longer
see, and for "all matching" on an entirely different set.

Pages are fetched when the sentinel row enters the window rather than from a scroll handler,
which at 500k rows fires far more often than it needs to. Invalidation is SSE-driven: events are
lossy and for notification only (ADR-9).

The URL carries sort and filters, and **the router owns it**. `useLibraryList` takes its view
state rather than holding it: `useRouteView` reads the router's search parameters and writes
them back with `replace`, because changing a filter is not a navigation and making it one turns
Back into "undo one filter" thirty times.

Reading `window.location` instead leaves two owners of one URL, and the list loses. It held the
query in `useState`, initialised from the search string, so the initialiser ran once at mount: a
navigation to the same route with different filters re-rendered the component and changed
nothing — which is exactly what a dashboard figure linking into a filtered view does
(section 21.12). `useLibraryList.test.tsx` holds that line.

A list's source object is written inline at the call site, so **the hook must not depend on the
identity of anything in it**. `topics` is joined into a string before it reaches the effect
dependencies; depending on the array closed and reopened the event stream on every render.

## Discover

`Discover.tsx` is the poster wall of one library at a time (tabs, list/kind/genre/title filters in the search params, `?hidden=1` for what you hid). The wall is virtualised by rows of cards (the column count follows the width), Load more asks the next cursor page and, past the end of the pool, `POST /discover/more`. `DiscoverRow.tsx` is the dashboard row; `DiscoverSettings.tsx` the settings with `TermChips` for exclusions and the auto-add preview dialog.

## Transcode

Transcoding is a sidebar entry (`Transcode.tsx`: `/transcoding`, `/queue`, `/files`, `/history`; its settings are `/settings/transcoding`, and the old addresses redirect). `TranscodeSettings.tsx` holds, over the overview and settings tabs, the switch with its banners (setup warnings, backoff with Try now, folders short of space), the pipeline table whose numbers link into the file list, savings, libraries, a Target qualities card (each target's warning count, linking to its editor), lane limits, originals (bytes, count, first expiry) and the hardware table. `TranscodeSetupForm.tsx` (`/settings/transcode/targets/$targetId`) edits one target's setup; engines the machine lacks are greyed with the reason. `TranscodeFiles.tsx` (the files tab) is the virtualised file list with Retry, Retry with... (count first), Restore original (with the date the original is kept until) and the plan dialog. At the expert tier a work's file list shows "Converted by Solarr" with the same Restore (`TranscodedLine` in `work/FileExpert.tsx`, administrators only). All of it reads the `/transcode/*` API and refreshes on the `transcode:<id>` library event.

## Components

Radix primitives, added per component as one is needed, styled with the existing Tailwind. The
value is the behaviour that is tedious and easy to get wrong — focus traps, roving tabindex,
escape and dismissal — not the styling. shadcn/ui was considered and declined: it is Radix plus
a styling layer, copied in as owned source, and that is a second set of conventions to reconcile
and keep in step for a benefit this interface does not need.

`Zoomable` (`ui/Lightbox.tsx`) makes a hero cover, a person's photo or a collection cover open at full size in an overlay. It asks
`size=original` of `/images/remote`, `/works/{id}/artwork` or `/people/{id}/artwork`: the server streams the provider's picture
unresized and stores nothing, and a work or person with no provider address answers its largest stored size instead.

## Sealed secrets

Every request the API client sends with a `password`, `api_key`, `credentials` or `*_api_key` field has those values
sealed first (`src/api/seal.ts`, a middleware in `src/api/client.ts`): X25519 against the server's key from
`GET /auth/transport-key`, a fresh key and nonce per value, HKDF-SHA256, AES-256-GCM, sent as `encv1:...`. The server
opens every sealed string of a JSON body before any handler runs (`apiserver.openSealed`, `auth.Transport`), so
handlers never see the difference, and a plain value is still accepted (curl, scripts). It defeats a passive listener
on a plain-HTTP network, not an active one: TLS at a reverse proxy remains the real protection. The browser and server
are pinned to one test vector (`seal.test.ts`, `transport_test.go`).

## Testing

Two kinds. The pure logic — `query.ts`, `selection.ts`, the virtualisation window — is tested
without React. The hook's wiring needs a DOM, so vitest runs under jsdom with Testing Library,
and `useLibraryList.test.tsx` drives the hook inside a real memory router. That is what makes
the URL binding and the event stream assertable rather than reasoned about; both were wrong
until it existed, and both mutations are caught by it.

## Linting

`npm run build` runs eslint and vitest before compiling. The rules of hooks are invisible to
`tsc`: a hook called after an early return type-checks perfectly and fails at runtime with
"rendered fewer hooks than expected". That has already happened here once.

**Search words.** The global search (FTS5) and the list filters match every word in any order; the last word is a prefix unless the text ends in a space ("Kat " is not "Kate"). The box keeps a trailing space.

**Settings.** Settings takes over the sidebar (its pages listed under it, no tab row above the page). A long
page is split into sub pages with `SubTabs` (`?page=` in the address): Libraries (Libraries, Priority), Metadata (Providers,
Air times), Quality (Targets, Profiles, Languages), Schedule (Overview, Tasks). The Schedule overview is a heatmap of a
week: the runs per hour of every enabled task, worked out from the cadences (`schedulerLoad.ts`). Libraries have up/down
buttons; the order is the sidebar's and `POST /categories/order` ranks them ten apart (a library's further media types follow).
**General** holds the instance switches that belong to no page: hashing videos (`scan.video_phash`) and the automatic search of
old missing items (`search.hunt_gaps`; off, the hunt's gap share goes to new releases and upgrades).
