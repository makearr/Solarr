import { useInfiniteQuery } from "@tanstack/react-query";
import { useLocation, useNavigate, useSearch } from "@tanstack/react-router";
import { Inbox } from "lucide-react";

import { api, ok } from "@/api/client";
import { t } from "@/lib/i18n";
import type { components } from "@/api/schema";
import { useLibraries, useLibraryTree } from "@/lib/resources";
import { useLibraryLabel } from "@/lib/libraryLabel";
import { usePreference } from "@/lib/usePreference";
import { useMediaTypes } from "@/lib/useMediaTypes";
import { EmptyState } from "@/ui/EmptyState";
import { ReadFailed } from "@/ui/Failed";
import { PageHeader } from "@/ui/PageHeader";
import { chipStyle } from "@/ui/ChipLinks";

import { DEFAULT_POSTER_OPTIONS, PosterWall, workEntry, type PosterOptions } from "../IndexViews";
import { LibraryChips } from "../LibraryChips";
import { IncompleteDiscographies } from "./IncompleteDiscographies";
import { NearMisses } from "./NearMisses";
import { PartWanted } from "./PartWanted";
import { WorkWanted } from "./WorkWanted";

type Grain = "work" | "part";

const RECENT_PAGE = 60;

type Library = components["schemas"]["Library"];

type Tab = "all" | "missing" | "cutoff" | "incomplete";

/** Wanted across every library the caller can see: the per-library lists over more than one library, the tab in the
 *  path, the library and grain in the address. */
export function GlobalWanted() {
  const search = useSearch({ strict: false }) as { library?: string; grain?: Grain };
  const navigate = useNavigate();
  const pathname = useLocation({ select: (location) => location.pathname });
  const tab: Tab = pathname.endsWith("/missing") ? "missing" : pathname.endsWith("/upgrades") ? "cutoff" : pathname.endsWith("/incomplete") ? "incomplete" : "all";
  const tree = useLibraryTree();
  const mediaTypes = useMediaTypes();
  const membersOf = (library: Library) => [library, ...(library.members ?? [])];
  // Only a music library has discographies to be incomplete.
  const listed = (tree.data ?? []).filter((library) => tab !== "incomplete" || membersOf(library).some((member) => member.media_type === "music"));
  // A number in a typed address arrives as a number.
  const chosen = listed.find((library) => String(library.id) === String(search.library));
  const scope = chosen ? membersOf(chosen) : listed.flatMap(membersOf);
  const grainOf = (mediaType: string): Grain => (mediaTypes.find((info) => info.key === mediaType)?.wanted_grain === "part" ? "part" : "work");
  const holds = (grain: Grain) => scope.some((member) => grainOf(member.media_type) === grain);
  const grain: Grain = search.grain === "part" && holds("part") ? "part" : holds("work") ? "work" : "part";
  const set = (next: Partial<{ library: string | undefined; grain: Grain }>) =>
    void navigate({ to: ".", search: (held: Record<string, unknown>) => ({ ...held, ...next }), replace: true });

  const info = chosen ? mediaTypes.find((entry) => entry.key === scope.find((member) => grainOf(member.media_type) === grain)?.media_type) : undefined;
  const libraryId = chosen ? String(chosen.id) : undefined;
  const mixed = (chosen?.members ?? []).length > 0;
  const list = (view: "missing" | "cutoff") => {
    const List = grain === "part" ? PartWanted : WorkWanted;
    return <List key={`${libraryId ?? "all"}.${grain}.${view}`} info={info} libraryId={libraryId} all={!chosen} whole={mixed} view={view} embedded titled={tab === "all"} />;
  };
  const incomplete = scope.filter((member) => member.media_type === "music");

  return (
    <div className="flex h-full flex-col">
      <div className="flex shrink-0 flex-col gap-2 border-b border-border-subtle px-6 py-2">
        <PageHeader title={t("nav.wanted")} subtitle={t("globalWanted.subtitle")} />
        <div className="flex flex-wrap items-center gap-x-6 gap-y-2">
          <LibraryChips libraries={listed} value={libraryId} onChange={(library) => set({ library })} />
          {tab !== "incomplete" && holds("work") && holds("part") && (
            <div className="flex gap-1.5" role="group">
              {(["work", "part"] as const).map((key) => (
                <button key={key} type="button" aria-pressed={grain === key} onClick={() => set({ grain: key })} className={chipStyle(grain === key)}>
                  {key === "work" ? t("globalWanted.byWork") : t("globalWanted.byPart")}
                </button>
              ))}
            </div>
          )}
        </div>
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto">
        {tab === "incomplete" ? (
          <div className="page-body flex flex-col gap-6">
            {incomplete.map((member) => (
              <div key={member.id} className="flex flex-col gap-2">
                {incomplete.length > 1 && <h2 className="text-base font-medium">{member.name}</h2>}
                <IncompleteDiscographies categoryId={member.id} />
              </div>
            ))}
          </div>
        ) : (
          <>
            {tab !== "cutoff" && list("missing")}
            {tab !== "missing" && list("cutoff")}
            {tab === "all" && (
              <section className="flex flex-col">
                <h2 className="px-4 pt-3 text-base font-medium">{t("nearMisses.title")}</h2>
                <NearMisses key={libraryId ?? "all"} categoryId={libraryId} whole={mixed} />
              </section>
            )}
          </>
        )}
      </div>
    </div>
  );
}

function LibraryChoice({ value, onChange }: { value: string | undefined; onChange: (library: string | undefined) => void }) {
  const libraries = useLibraries();
  const libraryLabel = useLibraryLabel();
  return (
    <label className="flex items-center gap-1.5 text-xs text-ink-muted">
      {t("globalWanted.library")}
      <select value={value ?? ""} onChange={(event) => onChange(event.target.value || undefined)} className="rounded-md border border-border-subtle bg-surface px-2 py-1">
        <option value="">{t("globalWanted.allLibraries")}</option>
        {(libraries.data ?? []).map((library) => (
          <option key={library.id} value={library.id}>{libraryLabel(library)}</option>
        ))}
      </select>
    </label>
  );
}

/** The newest imports first, across libraries or in one. */
export function RecentlyAddedPage() {
  const search = useSearch({ strict: false }) as { library?: string };
  const navigate = useNavigate();
  const libraries = useLibraries();
  const chosen = libraries.data?.find((library) => String(library.id) === String(search.library));
  return (
    <div className="flex h-full flex-col">
      <div className="shrink-0 border-b border-border-subtle px-6 py-3">
        <PageHeader
          title={t("globalWanted.tabRecent")}
          actions={<LibraryChoice value={search.library} onChange={(library) => void navigate({ to: ".", search: (held: Record<string, unknown>) => ({ ...held, library }), replace: true })} />}
        />
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto">
        <RecentlyAdded libraryId={chosen ? String(chosen.id) : undefined} />
      </div>
    </div>
  );
}

function RecentlyAdded({ libraryId }: { libraryId?: string }) {
  const [stored] = usePreference<PosterOptions>("posters.options", DEFAULT_POSTER_OPTIONS);
  const options = { ...DEFAULT_POSTER_OPTIONS, ...stored };
  const pages = useInfiniteQuery({
    queryKey: ["works", "recent", libraryId ?? "all"],
    initialPageParam: "",
    queryFn: ({ pageParam }) => ok(api.GET("/works", {
      params: { query: { sort: "imported", dir: "desc", limit: RECENT_PAGE, category_id: libraryId ? Number(libraryId) : undefined, ...(pageParam ? { cursor: pageParam } : {}) } },
    })),
    getNextPageParam: (last) => last.next_cursor || undefined,
  });
  const items = (pages.data?.pages ?? []).flatMap((page) => page.items);
  if (pages.isSuccess && items.length === 0) {
    return <EmptyState icon={<Inbox aria-hidden className="size-6" />} title={t("globalWanted.recentEmpty")} />;
  }
  return (
    <>
      {pages.isError && <div className="p-4"><ReadFailed error={pages.error} /></div>}
      <PosterWall entries={items.map((work) => workEntry(work, libraryId))} options={options} />
      {pages.hasNextPage && (
        <div className="p-4 text-center">
          <button type="button" disabled={pages.isFetchingNextPage} onClick={() => void pages.fetchNextPage()}
            className="rounded-md border border-border-subtle px-3 py-1 text-xs text-ink-muted hover:text-ink">
            {t("globalWanted.more")}
          </button>
        </div>
      )}
    </>
  );
}
