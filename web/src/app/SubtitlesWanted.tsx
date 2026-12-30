import { ItemPath } from "./ItemPath";
import { useInfiniteQuery } from "@tanstack/react-query";
import { Link, useNavigate, useSearch } from "@tanstack/react-router";
import { useVirtualizer } from "@tanstack/react-virtual";
import { Captions } from "lucide-react";
import { useEffect, useRef } from "react";

import { api, ok } from "@/api/client";
import { t } from "@/lib/i18n";
import { useLibraryTree } from "@/lib/resources";
import { chipStyle } from "@/ui/ChipLinks";
import { EmptyState } from "@/ui/EmptyState";
import { ReadFailed } from "@/ui/Failed";
import { PageHeader } from "@/ui/PageHeader";

import { LibraryChips } from "./LibraryChips";

const ROW_HEIGHT = 52;

/** A wanted subtitle as the counters and the address name it: "en" or "en.forced". */
const keyOf = (want: { language: string; forced: boolean }) => (want.forced ? `${want.language}.forced` : want.language);

/** The videos lacking a wanted subtitle, across libraries, narrowed by language and library in the address. */
export function SubtitlesWanted() {
  const raw = useSearch({ strict: false }) as { library?: string | number; language?: string };
  // A number in a typed address arrives as a number.
  const search = { ...raw, library: raw.library === undefined ? undefined : String(raw.library) };
  const navigate = useNavigate();
  const libraries = (useLibraryTree().data ?? []).map((library) => ({ ...library, missing: [library, ...(library.members ?? [])].flatMap((member) => member.subtitles_missing ?? []) }));
  const set = (next: { library?: string | undefined; language?: string | undefined }) =>
    void navigate({ to: ".", search: (held: Record<string, unknown>) => ({ ...held, ...next }), replace: true });
  const lacking = libraries.filter((library) => library.missing.length > 0);
  const languages = new Map<string, { label: string; count: number }>();
  for (const library of lacking) {
    if (search.library && String(library.id) !== search.library) continue;
    for (const row of library.missing) {
      const key = keyOf(row);
      const label = row.forced ? t("subtitleSettings.forcedWord", { language: row.language }) : row.language;
      languages.set(key, { label, count: (languages.get(key)?.count ?? 0) + row.count });
    }
  }

  const pages = useInfiniteQuery({
    queryKey: ["subtitles-missing", "all", search.library ?? "", search.language ?? ""],
    initialPageParam: "",
    queryFn: ({ pageParam }) => ok(api.GET("/subtitles/missing", {
      params: { query: { category_id: search.library ? Number(search.library) : undefined, language: search.language, cursor: pageParam || undefined, limit: 100 } },
    })),
    getNextPageParam: (last) => last.next_cursor || undefined,
  });
  const rows = (pages.data?.pages ?? []).flatMap((page) => page.items);
  const scrollRef = useRef<HTMLDivElement>(null);
  const virtualizer = useVirtualizer({ count: rows.length, getScrollElement: () => scrollRef.current, estimateSize: () => ROW_HEIGHT, overscan: 8 });
  const virtual = virtualizer.getVirtualItems();
  const lastShown = virtual[virtual.length - 1]?.index ?? -1;
  // The next page is asked for near the end, and at once after a page that held nothing: the server reads a bounded stretch per request.
  const wantsMore = pages.hasNextPage && !pages.isFetching && !pages.isError && lastShown >= rows.length - 10;
  const { fetchNextPage } = pages;
  useEffect(() => {
    if (wantsMore) void fetchNextPage();
  }, [wantsMore, fetchNextPage]);

  return (
    <div className="flex h-full flex-col">
      <div className="flex shrink-0 flex-col gap-2 border-b border-border-subtle px-6 py-2">
        <PageHeader title={t("nav.wanted")} subtitle={t("subtitlesWanted.subtitle")} />
        {languages.size > 0 && (
          <div role="group" aria-label={t("subtitlesWanted.language")} className="flex gap-1.5 overflow-x-auto py-0.5 [scrollbar-width:none]">
            <button type="button" aria-pressed={!search.language} onClick={() => set({ language: undefined })} className={chipStyle(!search.language)}>
              {t("providerDefs.filter.all")}
            </button>
            {[...languages].sort(([a], [b]) => a.localeCompare(b)).map(([key, { label, count }]) => (
              <button key={key} type="button" aria-pressed={search.language === key} onClick={() => set({ language: key })} className={chipStyle(search.language === key)}>
                {label} <span className="tabular-nums opacity-70">{count.toLocaleString()}</span>
              </button>
            ))}
          </div>
        )}
        {lacking.length > 1 && <LibraryChips libraries={lacking} value={search.library} onChange={(library) => set({ library })} />}
      </div>
      <div ref={scrollRef} className="min-h-0 flex-1 overflow-y-auto">
        {pages.isError && <div className="page-body"><ReadFailed error={pages.error} /></div>}
        {pages.isSuccess && !pages.hasNextPage && rows.length === 0 && (
          <div className="p-6">
            <EmptyState
              icon={<Captions aria-hidden className="size-6" />}
              title={t("subtitleSettings.nothingMissing")}
              action={<Link to="/settings/subtitles" className="text-xs text-accent hover:underline">{t("subtitlesWanted.settings")}</Link>}
            />
          </div>
        )}
        <ul style={{ height: virtualizer.getTotalSize(), position: "relative" }}>
          {virtual.map((row) => {
            const item = rows[row.index];
            if (!item) return null;
            return (
              <li key={item.media_object_id} className="absolute inset-x-0 flex items-center gap-3 border-b border-border-subtle/60 px-6 text-sm" style={{ height: row.size, transform: `translateY(${row.start}px)` }}>
                <span className="min-w-0 flex-1">
                  <Link to="/works/$id" params={{ id: String(item.work_id) }} className="block truncate font-medium hover:text-accent">{item.title}</Link>
                  <ItemPath workId={item.work_id} path={item.path} className="block truncate text-xs text-ink-muted" />
                </span>
                <span className="flex shrink-0 gap-1">
                  {item.missing.map((want) => (
                    <span key={keyOf(want)} className="rounded-full border border-warn/50 px-2 py-0.5 text-xs text-ink-muted">
                      {want.forced ? t("subtitleSettings.forcedWord", { language: want.language }) : want.language}
                    </span>
                  ))}
                </span>
              </li>
            );
          })}
        </ul>
      </div>
    </div>
  );
}
