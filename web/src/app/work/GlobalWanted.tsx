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

type Grain = "work" | "part";

const RECENT_PAGE = 60;

/** Wanted across every library the caller can see, filtered by library: the per-library lists, unchanged, over more than
 *  one library. State lives in the address (library, grain). */
export function GlobalWanted() {
  const search = useSearch({ strict: false }) as { library?: string; grain?: Grain };
  const navigate = useNavigate();
  const libraries = useLibraries();
  const mediaTypes = useMediaTypes();
  const chosen = libraries.data?.find((library) => String(library.id) === search.library);
  const grainOf = (mediaType: string): Grain => (mediaTypes.find((info) => info.key === mediaType)?.wanted_grain === "part" ? "part" : "work");
  const holds = (grain: Grain) => (libraries.data ?? []).some((library) => grainOf(library.media_type) === grain);
  const grain: Grain = chosen ? grainOf(chosen.media_type) : search.grain === "part" && holds("part") ? "part" : holds("work") ? "work" : "part";
  const set = (next: Partial<{ library: string | undefined; grain: Grain }>) =>
    void navigate({ to: ".", search: (held: Record<string, unknown>) => ({ ...held, ...next }), replace: true });

  const info = chosen ? mediaTypes.find((entry) => entry.key === chosen.media_type) : undefined;
  const pill = (active: boolean) =>
    `rounded-md border px-2 py-1 text-xs ${active ? "border-accent bg-active text-active-ink" : "border-border-subtle text-ink-muted hover:text-ink"}`;

  return (
    <div className="flex h-full flex-col">
      <div className="shrink-0 border-b border-border-subtle px-4 py-2">
        <PageHeader
          title={t("globalWanted.title")}
          subtitle={t("globalWanted.subtitle")}
          facts={
            <div className="flex flex-wrap items-center gap-2">
              <LibraryChoice value={search.library} onChange={(library) => set({ library })} />
              {!chosen && holds("work") && holds("part") && (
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
        {grain === "part" ? (
          <PartWanted key={search.library ?? "all"} info={info} libraryId={chosen ? String(chosen.id) : undefined} all={!chosen} />
        ) : (
          <WorkWanted key={search.library ?? "all"} info={info} libraryId={chosen ? String(chosen.id) : undefined} all={!chosen} />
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
  const chosen = libraries.data?.find((library) => String(library.id) === search.library);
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
