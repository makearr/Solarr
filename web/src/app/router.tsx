import { BASE } from "@/lib/base";
import { RouteError } from "./ErrorBoundary";
import {
  createRootRoute,
  createRoute,
  createRouter,
  lazyRouteComponent,
  Outlet,
  useParams,
  redirect,
} from "@tanstack/react-router";

import { api } from "@/api/client";
import { t } from "@/lib/i18n";
import { EmptyState } from "@/ui/EmptyState";

import { Activity } from "./Activity";
import { History } from "./History";
import { Queue } from "./Queue";
import { Dashboard } from "./Dashboard";
import { Import } from "./Import";
import { Folders } from "./Folders";
import { FranchiseIndex } from "./Franchises";
import { LibraryLevelList } from "./LibraryLevelList";
import { useLibrary } from "@/lib/useLibrary";
import { Packs } from "./Packs";
import { OrganisationIndex } from "./OrganisationIndex";
import { PeopleIndex } from "./PeopleIndex";
import { MOVED, type MovedContext } from "./moved";
import { Shell } from "./Shell";
import { defaultLevelKey } from "./Sidebar";
import { WorkIndex } from "./work/WorkIndex";

const moved: MovedContext = {
  administrator: async () => (await api.GET("/me")).data?.role === "admin",
};

/** Leaves an address of the last release for where its content is now, in one step. */
async function leave(path: string, search: unknown, params: unknown) {
  const target = await MOVED[path]!(search as Record<string, unknown>, params as Record<string, string>, moved);
  if (target) throw redirect({ to: target.to as never, params: target.params as never, search: target.search as never });
}

/** A redirect to one library's own default level. Not every media type
 *  declares Artists or Albums, so the level is read from the library itself. */
async function redirectToLibrary(categoryId: string) {
  const { data } = await api.GET("/libraries");
  const library = data?.find((entry) => String(entry.id) === categoryId);
  const level = library && defaultLevelKey(library);
  if (level) return redirect({ to: "/library/$categoryId/$level", params: { categoryId, level } });
  return redirect({ to: (await moved.administrator()) ? "/settings/libraries" : "/" });
}

/** A library's level by the entity it lists, one screen per entity for every media type (R1.6). */
function LevelForLibrary() {
  const { categoryId, level } = useParams({ strict: false }) as { categoryId: string; level: string };
  const library = useLibrary(categoryId);
  // Nothing until the library is known: a guess would ask the server for a list this level does not have.
  if (!library) return null;
  if (level === "all" && library.members?.length) return <WorkIndex wholeLibrary />;
  const entity = library.levels.find((entry) => entry.key === level)?.entity;
  if (entity === "person") return <PeopleIndex />;
  if (entity === "organisation") return <OrganisationIndex />;
  if (entity === "work") return <WorkIndex />;
  if (entity === "work_part") return <LibraryLevelList />;
  if (entity === "collection") return <FranchiseIndex crossoversFirst />;
  if (entity === "franchise") return <FranchiseIndex />;
  return <EmptyState title={t("level.notFound")} />;
}

const rootRoute = createRootRoute({
  component: () => (
    <Shell>
      <Outlet />
    </Shell>
  ),
});

// Code-based rather than file-based: a generated route tree is a fifth kind of
// generated artefact to keep in step, and the route count here does not earn it.
const routes = [
  createRoute({ getParentRoute: () => rootRoute, path: "/", component: Dashboard }),
  // The old flat /library?category_id=X (ADR-54 replaces it with a per-library
  // tree): redirected, never 404ing, to the same category's Albums level, or
  // (an aggregate dashboard tile has no single category) the first library
  // the caller can see -- there is no unfiltered browse view any more.
  createRoute({
    getParentRoute: () => rootRoute,
    path: "/library",
    beforeLoad: async ({ search }) => {
      const categoryId = (search as Record<string, unknown>).category_id;
      if (typeof categoryId === "string") {
        throw await redirectToLibrary(categoryId);
      }
      const { data } = await api.GET("/libraries");
      const first = data?.[0];
      const level = first && defaultLevelKey(first);
      throw redirect(
        first && level
          ? { to: "/library/$categoryId/$level", params: { categoryId: String(first.id), level } }
          : { to: "/" },
      );
    },
  }),
  createRoute({ getParentRoute: () => rootRoute, path: "/read/$mediaObjectId", component: lazyRouteComponent(() => import("./reader/Reader"), "Reader") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/discover", component: lazyRouteComponent(() => import("./Discover"), "Discover") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/calendar", component: lazyRouteComponent(() => import("./Calendar"), "Calendar") }),
  // Real screens (unlike naming below), so each gets its own static route
  // rather than falling through the generic $section catch-all. Quality and
  // language profiles are global, not per-library (todo 4.3, 2026-09-12) --
  // reached from here the same way Packs is, but the same list regardless
  // of which category's config page got you here.
  createRoute({
    getParentRoute: () => rootRoute,
    path: "/library/$categoryId/config/import-lists",
    component: lazyRouteComponent(() => import("./ImportLists"), "ImportLists"),
  }),
  createRoute({
    getParentRoute: () => rootRoute,
    path: "/library/$categoryId/config/quality",
    component: lazyRouteComponent(() => import("./QualityProfiles"), "QualityProfiles"),
  }),
  createRoute({
    getParentRoute: () => rootRoute,
    path: "/library/$categoryId/config/naming",
    component: lazyRouteComponent(() => import("./LibraryNaming"), "LibraryNaming"),
  }),
  createRoute({ getParentRoute: () => rootRoute, path: "/library/$categoryId/config/folders", component: lazyRouteComponent(() => import("./LibraryConfigFolders"), "LibraryConfigFolders") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/library/$categoryId/config/rules", component: lazyRouteComponent(() => import("./LibraryRules"), "LibraryRules") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/library/$categoryId/check", component: lazyRouteComponent(() => import("./LibraryCheck"), "LibraryCheck") }),
  createRoute({
    getParentRoute: () => rootRoute,
    path: "/library/$categoryId/config/metadata",
    component: lazyRouteComponent(() => import("./LibraryMetadata"), "LibraryMetadata"),
  }),
  createRoute({
    getParentRoute: () => rootRoute,
    path: "/library/$categoryId/config/file-management",
    component: lazyRouteComponent(() => import("./LibraryFileManagement"), "LibraryFileManagement"),
  }),
  createRoute({
    getParentRoute: () => rootRoute,
    path: "/library/$categoryId/config",
    beforeLoad: ({ params }) => {
      throw redirect({ to: "/library/$categoryId/config/folders", params, replace: true });
    },
  }),
  createRoute({
    getParentRoute: () => rootRoute,
    path: "/library/$categoryId/config/$section",
    component: lazyRouteComponent(() => import("./UnknownConfigSection"), "UnknownConfigSection"),
  }),
  // Registered ahead of the $level catch-all below, or these would each
  // resolve as an (invalid) level key instead of their own screen.
  createRoute({ getParentRoute: () => rootRoute, path: "/library/$categoryId/collections/$franchiseId", component: lazyRouteComponent(() => import("./Franchises"), "CollectionPage") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/add", component: lazyRouteComponent(() => import("./work/AddAnywhere"), "AddAnywhere") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/library/$categoryId/discover", component: lazyRouteComponent(() => import("./work/AddWork"), "AddWork") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/library/$categoryId/add", component: lazyRouteComponent(() => import("./work/AddWork"), "AddWork") }),
  // Overview removed 2026-09-13 (the user's own word: it showed nothing the
  // level views do not). Redirected rather than 404ing, the same courtesy the
  // old flat /library got.
  createRoute({
    getParentRoute: () => rootRoute,
    path: "/library/$categoryId/overview",
    beforeLoad: async ({ params }) => {
      throw await redirectToLibrary((params as { categoryId: string }).categoryId);
    },
  }),
  // Season pass gave way to the series list's Edit selected (R1.6); old links land on the library.
  createRoute({
    getParentRoute: () => rootRoute,
    path: "/library/$categoryId/seasonpass",
    beforeLoad: async ({ params }) => {
      throw await redirectToLibrary((params as { categoryId: string }).categoryId);
    },
  }),
  createRoute({ getParentRoute: () => rootRoute, path: "/wanted", beforeLoad: ({ search, params }) => leave("/wanted", search, params), component: lazyRouteComponent(() => import("./work/GlobalWanted"), "GlobalWanted") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/wanted/missing", component: lazyRouteComponent(() => import("./work/GlobalWanted"), "GlobalWanted") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/wanted/upgrades", component: lazyRouteComponent(() => import("./work/GlobalWanted"), "GlobalWanted") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/wanted/subtitles", component: lazyRouteComponent(() => import("./SubtitlesWanted"), "SubtitlesWanted") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/wanted/incomplete", component: lazyRouteComponent(() => import("./work/GlobalWanted"), "GlobalWanted") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/library/$categoryId/wanted", component: lazyRouteComponent(() => import("./work/WantedPage"), "WantedPage") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/library/$categoryId/watched", component: lazyRouteComponent(() => import("./work/WatchedPage"), "WatchedPage") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/library/$categoryId/statistics", component: lazyRouteComponent(() => import("./Statistics"), "Statistics") }),
  // Packs moved here from Storage 2026-09-11 (a pack is one library's own
  // provenance fact, ADR-50, not a storage concern) -- still the same
  // global /packs data underneath (no category_id on pack itself, only on
  // its own session, which can be null), so every library's Packs page
  // shows every pack today. Narrowing this is a real follow-up, not done here.
  createRoute({ getParentRoute: () => rootRoute, path: "/library/$categoryId/packs", component: Packs }),
  createRoute({ getParentRoute: () => rootRoute, path: "/library/$categoryId/duplicates", component: lazyRouteComponent(() => import("./Duplicates"), "Duplicates") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/library/$categoryId/external/$provider/$externalId", component: lazyRouteComponent(() => import("./ExternalItem"), "ExternalItem") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/library/$categoryId/defects", component: lazyRouteComponent(() => import("./Defects"), "Defects") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/library/$categoryId/import", component: Import }),
  createRoute({
    getParentRoute: () => rootRoute,
    path: "/library/$categoryId/activity",
    // Activity is a section of Insights, not a tab of its own.
    beforeLoad: ({ params }) => {
      throw redirect({ to: "/library/$categoryId/statistics", params });
    },
  }),
  createRoute({ getParentRoute: () => rootRoute, path: "/library/$categoryId/unidentified", component: lazyRouteComponent(() => import("./Unidentified"), "Unidentified") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/library/$categoryId/works/$workId", component: lazyRouteComponent(() => import("./work/WorkPage"), "WorkPage") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/library/$categoryId/works/$workId/$tab", component: lazyRouteComponent(() => import("./work/WorkPage"), "WorkPage") }),
  // A series had its own page until R1.6; old links land on the work page.
  createRoute({
    getParentRoute: () => rootRoute,
    path: "/library/$categoryId/series/$seriesId",
    beforeLoad: ({ params }) => {
      const { categoryId, seriesId } = params as { categoryId: string; seriesId: string };
      throw redirect({ to: "/library/$categoryId/works/$workId", params: { categoryId, workId: seriesId } });
    },
  }),
  createRoute({ getParentRoute: () => rootRoute, path: "/library/$categoryId/people/$personId", component: lazyRouteComponent(() => import("./PersonPage"), "PersonPage") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/library/$categoryId/organisations/$organisationId", component: lazyRouteComponent(() => import("./OrganisationIndex"), "OrganisationPage") }),
  // Networks had their own address until R1.4; old links land on the organisation page.
  createRoute({
    getParentRoute: () => rootRoute,
    path: "/library/$categoryId/networks/$networkId",
    beforeLoad: ({ params }) => {
      const { categoryId, networkId } = params as { categoryId: string; networkId: string };
      throw redirect({ to: "/library/$categoryId/organisations/$organisationId", params: { categoryId, organisationId: networkId } });
    },
  }),
  // An organisation linked without its library opens inside the first library that lists it.
  createRoute({
    getParentRoute: () => rootRoute,
    path: "/organisations/$id",
    beforeLoad: async ({ params }) => {
      const id = (params as { id: string }).id;
      const { data } = await api.GET("/organisations/{id}", { params: { path: { id: Number(id) } } });
      const library = data?.libraries[0]?.category_id;
      if (library !== undefined) {
        throw redirect({ to: "/library/$categoryId/organisations/$organisationId", params: { categoryId: String(library), organisationId: id } });
      }
    },
    component: lazyRouteComponent(() => import("./OrganisationIndex"), "OrganisationPage"),
  }),
  createRoute({
    getParentRoute: () => rootRoute,
    path: "/library/$categoryId",
    beforeLoad: async ({ params }) => {
      throw await redirectToLibrary(params.categoryId);
    },
  }),
  createRoute({ getParentRoute: () => rootRoute, path: "/library/$categoryId/$level", component: LevelForLibrary }),
  // A work linked without its library (queue, history, search) opens inside the first library that lists it.
  createRoute({
    getParentRoute: () => rootRoute,
    path: "/works/$id",
    beforeLoad: async ({ params }) => {
      const id = (params as { id: string }).id;
      const { data } = await api.GET("/works/{id}", { params: { path: { id: Number(id) } } });
      const library = data?.library_ids?.[0];
      if (library !== undefined) throw redirect({ to: "/library/$categoryId/works/$workId", params: { categoryId: String(library), workId: id } });
    },
    component: lazyRouteComponent(() => import("./work/WorkPage"), "WorkPage"),
  }),
  createRoute({
    getParentRoute: () => rootRoute,
    path: "/works/$id/$tab",
    beforeLoad: async ({ params, search }) => {
      const { id, tab } = params as { id: string; tab: string };
      const { data } = await api.GET("/works/{id}", { params: { path: { id: Number(id) } } });
      const library = data?.library_ids?.[0];
      if (library !== undefined) {
        throw redirect({ to: "/library/$categoryId/works/$workId/$tab", params: { categoryId: String(library), workId: id, tab }, search: search as never });
      }
    },
    component: lazyRouteComponent(() => import("./work/WorkPage"), "WorkPage"),
  }),
  createRoute({ getParentRoute: () => rootRoute, path: "/people", component: PeopleIndex }),
  createRoute({ getParentRoute: () => rootRoute, path: "/people/$id", component: lazyRouteComponent(() => import("./PersonPage"), "PersonPage") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/crossovers/$id", component: lazyRouteComponent(() => import("./Crossovers"), "CrossoverPage") }),
  // Downloads
  createRoute({ getParentRoute: () => rootRoute, path: "/downloads", component: Queue }),
  createRoute({ getParentRoute: () => rootRoute, path: "/downloads/waiting", component: lazyRouteComponent(() => import("./Queue"), "Waiting") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/downloads/blocklist", component: lazyRouteComponent(() => import("./Blocklist"), "BlocklistPage") }),
  // Review
  createRoute({ getParentRoute: () => rootRoute, path: "/review", component: lazyRouteComponent(() => import("./ReviewPages"), "ReviewAll") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/review/unidentified", component: lazyRouteComponent(() => import("./ReviewPages"), "ReviewUnidentified") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/review/unidentified/$mediaObjectId", component: lazyRouteComponent(() => import("./UnidentifiedReview"), "UnidentifiedReview") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/review/duplicates", component: lazyRouteComponent(() => import("./ReviewPages"), "ReviewDuplicates") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/review/wrong-library", component: lazyRouteComponent(() => import("./ReviewPages"), "ReviewWrongLibrary") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/review/defective", component: lazyRouteComponent(() => import("./ReviewPages"), "ReviewDefective") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/review/problems", component: lazyRouteComponent(() => import("./ReviewPages"), "ReviewProblems") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/review/requests", component: lazyRouteComponent(() => import("./Requests"), "Requests") }),
  // Transcoding
  createRoute({ getParentRoute: () => rootRoute, path: "/transcoding", component: lazyRouteComponent(() => import("./Transcode"), "TranscodingOverview") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/transcoding/queue", component: lazyRouteComponent(() => import("./Transcode"), "TranscodingQueue") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/transcoding/files", component: lazyRouteComponent(() => import("./Transcode"), "TranscodingFiles") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/transcoding/history", component: lazyRouteComponent(() => import("./Transcode"), "TranscodingHistory") }),
  // Files
  createRoute({ getParentRoute: () => rootRoute, path: "/files", beforeLoad: ({ search, params }) => leave("/files", search, params) }),
  createRoute({ getParentRoute: () => rootRoute, path: "/import", component: Import }),
  createRoute({ getParentRoute: () => rootRoute, path: "/files/rename", component: lazyRouteComponent(() => import("./RenameAll"), "RenameAll") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/files/duplicates", component: lazyRouteComponent(() => import("./ReviewPages"), "ReviewDuplicates") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/files/wrong-library", component: lazyRouteComponent(() => import("./ReviewPages"), "ReviewWrongLibrary") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/files/tag-changes", component: lazyRouteComponent(() => import("./TagChanges"), "TagChanges") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/files/moves", component: lazyRouteComponent(() => import("./Moves"), "MovesPage") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/files/recycle-bin", component: lazyRouteComponent(() => import("./RecycleBin"), "RecycleBin") }),
  // History
  createRoute({ getParentRoute: () => rootRoute, path: "/history", component: History }),
  createRoute({ getParentRoute: () => rootRoute, path: "/history/added", component: lazyRouteComponent(() => import("./work/GlobalWanted"), "RecentlyAddedPage") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/history/notifications", component: lazyRouteComponent(() => import("./Notifications"), "Notifications") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/history/jobs", component: Activity }),
  // Discover
  createRoute({ getParentRoute: () => rootRoute, path: "/discover/requests", component: lazyRouteComponent(() => import("./Requests"), "Requests") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/discover/hidden", component: lazyRouteComponent(() => import("./Discover"), "DiscoverHidden") }),
  // System
  createRoute({ getParentRoute: () => rootRoute, path: "/connections", component: lazyRouteComponent(() => import("./ConnectionsAll"), "ConnectionsAll") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/connections/indexers", component: lazyRouteComponent(() => import("./Indexers"), "Indexers") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/connections/indexers/add", component: lazyRouteComponent(() => import("./IndexerCatalog"), "IndexerCatalog") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/connections/indexers/add/setup", component: lazyRouteComponent(() => import("./IndexerCatalog"), "IndexerSetup") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/connections/downloaders", component: lazyRouteComponent(() => import("./Downloaders"), "Downloaders") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/connections/webhooks", component: lazyRouteComponent(() => import("./Webhooks"), "Webhooks") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/connections/media-servers", component: lazyRouteComponent(() => import("./MediaServers"), "MediaServers") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/connections/instances", component: lazyRouteComponent(() => import("./Instances"), "Instances") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/connections/arr", component: lazyRouteComponent(() => import("./ArrImport"), "ArrImport") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/storage", component: Folders }),
  createRoute({ getParentRoute: () => rootRoute, path: "/nodes", component: lazyRouteComponent(() => import("./Nodes"), "NodesSettings") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/statistics", component: lazyRouteComponent(() => import("./SystemStatistics"), "SystemStatistics") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/status", component: lazyRouteComponent(() => import("./LibraryHealth"), "LibraryHealth") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/status/schedule", component: lazyRouteComponent(() => import("./Scheduler"), "SchedulerPage") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/status/logs", component: lazyRouteComponent(() => import("./Logs"), "Logs") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/status/backups", component: lazyRouteComponent(() => import("./Backups"), "Backups") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/status/about", component: lazyRouteComponent(() => import("./About"), "AboutPage") }),
  // Settings
  createRoute({
    getParentRoute: () => rootRoute,
    path: "/settings",
    beforeLoad: () => {
      throw redirect({ to: "/settings/libraries" });
    },
  }),
  createRoute({ getParentRoute: () => rootRoute, path: "/settings/general", component: lazyRouteComponent(() => import("./Settings"), "GeneralSettings") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/settings/libraries", component: lazyRouteComponent(() => import("./Settings"), "LibrariesSettings") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/settings/blocklists", component: lazyRouteComponent(() => import("./Settings"), "BlocklistsSettings") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/settings/tags", component: lazyRouteComponent(() => import("./Settings"), "TagsSettings") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/settings/network", component: lazyRouteComponent(() => import("./Settings"), "NetworkSettings") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/settings/player", component: lazyRouteComponent(() => import("./Settings"), "PlayerSettings") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/settings/appearance", component: lazyRouteComponent(() => import("./Settings"), "WebUISettings") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/settings/searching", component: lazyRouteComponent(() => import("./Settings"), "SearchingSettingsPage") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/settings/discover", component: lazyRouteComponent(() => import("./Settings"), "DiscoverSettingsPage") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/settings/subtitles", component: lazyRouteComponent(() => import("./SubtitleSettings"), "SubtitleSettingsPage") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/settings/metadata", component: lazyRouteComponent(() => import("./Settings"), "MetadataSettingsPage") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/settings/learned", component: lazyRouteComponent(() => import("./Learned"), "Learned") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/settings/alias-lists", component: lazyRouteComponent(() => import("./NameLists"), "AliasLists") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/settings/block-lists", component: lazyRouteComponent(() => import("./NameLists"), "BlockLists") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/settings/providers", component: lazyRouteComponent(() => import("./ProviderDefinitions"), "ProviderDefinitionsPage") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/settings/quality", component: lazyRouteComponent(() => import("./QualityProfileEditor"), "QualityProfilesPage") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/settings/rules", component: lazyRouteComponent(() => import("./Rules"), "Rules") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/settings/import-lists", component: lazyRouteComponent(() => import("./ConnectionImportLists"), "ConnectionImportLists") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/settings/transcoding", component: lazyRouteComponent(() => import("./Transcode"), "TranscodingSettings") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/settings/users", component: lazyRouteComponent(() => import("./Users"), "UsersPage") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/settings/user", component: lazyRouteComponent(() => import("./Users"), "UserSettings") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/settings/database", component: lazyRouteComponent(() => import("./DatabaseSettings"), "DatabaseSettingsPage") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/settings/disk", component: lazyRouteComponent(() => import("./DiskSettings"), "DiskSettingsPage") }),
  createRoute({ getParentRoute: () => rootRoute, path: "/settings/cache", component: lazyRouteComponent(() => import("./CacheSettings"), "CacheSettingsPage") }),
  // What moved and is no page of its own any more.
  ...Object.keys(MOVED)
    .filter((path) => path !== "/wanted" && path !== "/files")
    .map((path) =>
      createRoute({
        getParentRoute: () => rootRoute,
        path,
        beforeLoad: ({ search, params }) => leave(path, search, params),
      }),
    ),
];

export const router = createRouter({
  routeTree: rootRoute.addChildren(routes),
  basepath: BASE || "/",
  defaultPreload: "intent",
  defaultErrorComponent: RouteError,
});

declare module "@tanstack/react-router" {
  interface Register {
    router: typeof router;
  }
}
