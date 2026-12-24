import { useInfiniteQuery } from "@tanstack/react-query";
import { useNavigate, useSearch } from "@tanstack/react-router";
import { Inbox } from "lucide-react";

import { api, ok } from "@/api/client";
import { t } from "@/lib/i18n";
import { useLibraries } from "@/lib/resources";
import { useLibraryLabel } from "@/lib/libraryLabel";
import { usePreference } from "@/lib/usePreference";
import { useMediaTypes } from "@/lib/useMediaTypes";
import { EmptyState } from "@/ui/EmptyState";
import { ReadFailed } from "@/ui/Failed";
import { PageHeader } from "@/ui/PageHeader";

import { DEFAULT_POSTER_OPTIONS, PosterWall, workEntry, type PosterOptions } from "../IndexViews";
import { PartWanted } from "./PartWanted";
import { WorkWanted } from "./WorkWanted";

type Tab = "wanted" | "recent";
type Grain = "work" | "part";

const RECENT_PAGE = 60;

/** Wanted and Recently added across every library the caller can see, filtered by library: the per-library lists, unchanged,
 *  over more than one library. State lives in the address (tab, library, grain). */
export function GlobalWanted() {
  const search = useSearch({ strict: false }) as { tab?: Tab; library?: string; grain?: Grain };
  const navigate = useNavigate();
  const libraries = useLibraries();
  const libraryLabel = useLibraryLabel();
  const mediaTypes = useMediaTypes();
  const tab: Tab = search.tab === "recent" ? "recent" : "wanted";
  const chosen = libraries.data?.find((library) => String(library.id) === search.library);
  const grainOf = (mediaType: string): Grain => (mediaTypes.find((info) => info.key === mediaType)?.wanted_grain === "part" ? "part" : "work");
  const holds = (grain: Grain) => (libraries.data ?? []).some((library) => grainOf(library.media_type) === grain);
  const grain: Grain = chosen ? grainOf(chosen.media_type) : search.grain === "part" && holds("part") ? "part" : holds("work") ? "work" : "part";
  const set = (next: Partial<{ tab: Tab; library: string | undefined; grain: Grain }>) =>
    void navigate({ to: ".", search: (held: Record<string, unknown>) => ({ ...held, ...next }), replace: true });

  const info = chosen ? mediaTypes.find((entry) => entry.key === chosen.media_type) : undefined;
  const pill = (active: boolean) =>
    `rounded-md border px-2 py-1 text-xs ${active ? "border-accent bg-accent text-accent-ink" : "border-border-subtle text-ink-muted hover:text-ink"}`;

  return (
    <div className="flex h-full flex-col">
      <div className="shrink-0 border-b border-border-subtle px-4 py-2">
        <PageHeader
          title={t("globalWanted.title")}
          subtitle={t("globalWanted.subtitle")}
          facts={
            <div className="flex flex-wrap items-center gap-2">
              <div className="flex gap-1" role="group" aria-label={t("globalWanted.title")}>
                {(["wanted", "recent"] as const).map((key) => (
                  <button key={key} type="button" aria-pressed={tab === key} onClick={() => set({ tab: key })} className={pill(tab === key)}>
                    {key === "wanted" ? t("globalWanted.tabWanted") : t("globalWanted.tabRecent")}
                  </button>
                ))}
              </div>
              <label className="flex items-center gap-1.5 text-xs text-ink-muted">
                {t("globalWanted.library")}
                <select
                  value={search.library ?? ""}
                  onChange={(event) => set({ library: event.target.value || undefined })}
                  className="rounded-md border border-border-subtle bg-canvas px-1.5 py-0.5"
                >
                  <option value="">{t("globalWanted.allLibraries")}</option>
                  {(libraries.data ?? []).map((library) => (
                    <option key={library.id} value={library.id}>{libraryLabel(library)}</option>
                  ))}
                </select>
              </label>
              {tab === "wanted" && !chosen && holds("work") && holds("part") && (
                <div className="flex gap-1" role="group">
                  {(["work", "part"] as const).map((key) => (
                    <button key={key} type="button" aria-pressed={grain === key} onClick={() => set({ grain: key })} className={pill(grain === key)}>
                      {key === "work" ? t("globalWanted.byWork") : t("globalWanted.byPart")}
                    </button>
                  ))}
                </div>
              )}
            </div>
          }
        />
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto">
        {tab === "recent" ? (
          <RecentlyAdded libraryId={chosen ? String(chosen.id) : undefined} />
        ) : grain === "part" ? (
          <PartWanted key={search.library ?? "all"} info={info} libraryId={chosen ? String(chosen.id) : undefined} all={!chosen} />
        ) : (
          <WorkWanted key={search.library ?? "all"} info={info} libraryId={chosen ? String(chosen.id) : undefined} all={!chosen} />
        )}
      </div>
    </div>
  );
}

/** The newest imports first, across libraries or in one. */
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
