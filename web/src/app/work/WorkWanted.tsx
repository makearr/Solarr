import { useState } from "react";

import { Link, useNavigate, useParams, useSearch } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowDown, ArrowUp, ListFilter, Search } from "lucide-react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { useLibrary } from "@/lib/useLibrary";
import { useCanAdd } from "@/lib/useLibraryPermission";
import type { MediaTypeInfo } from "@/lib/useMediaTypes";
import { vocabularyOf, t } from "@/lib/i18n";
import { useLibraries } from "@/lib/resources";

import { InteractiveSearch } from "../InteractiveSearch";
import { grabNote } from "./grabNote";
import { causeTotals, useWantedCauses, WantedCauses, type Cause } from "./WantedCauses";
import {
  IndexViewToggle, OverviewRows, PosterWall, workEntry, type IndexView,
} from "../IndexViews";
import { SectionHeader } from "./SectionHeader";
import { SearchingLink } from "./SearchingLink";
import { NearMisses } from "./NearMisses";
import { Button } from "@/ui/Button";
import { useListLook } from "@/list/useListLook";
import { ListCustomizeButton, ListCustomizePanel } from "../ListCustomize";
import { EmptyState } from "@/ui/EmptyState";
import { PageMessage } from "@/ui/Message";
import { Failed } from "@/ui/Failed";
import { CatalogueBadge } from "./CatalogueBadge";

type Work = components["schemas"]["Work"];
type Sort = "title" | "artist" | "year" | "searched";

const STATE_LABEL: Record<string, string> = {
  MISSING: t("workIndex.status.missing"),
  PARTIAL: t("workWanted.partial"),
  UPGRADABLE: t("workWanted.upgradable"),
  COMPLETE: t("peopleIndex.complete"),
};

const PAGE_SIZES = [25, 50, 100] as const;

// The table's sortable columns; the first is the type's lead (an album's artist), named as the type names it.
function columnsOf(info: MediaTypeInfo | undefined): { sort: Sort; label: string }[] {
  const lead = info?.roles.find((role) => role.lead);
  return [
    { sort: "artist", label: lead?.label ?? t("workWanted.lead") },
    { sort: "title", label: info?.work.one || t("watched.columnTitle") },
    { sort: "year", label: t("external.fact.released") },
    { sort: "searched", label: t("workWanted.lastSearched") },
  ];
}

// On a phone the cells wrap instead of keeping their columns.
const GRID = "flex flex-wrap items-center gap-3 px-3 md:grid md:grid-cols-[1fr_1.4fr_6rem_10rem_6rem_14rem]";

/** Lidarr's Wanted for a type wanted work by work: sortable by header, paged, searched one work, one page or the
 *  whole library at a time. Search sends the best release; the list icon lets a person choose it. */
export function WorkWanted({ info, libraryId, all = false, view: fixed, embedded = false, titled = false, whole = false }: {
  info: MediaTypeInfo | undefined;
  libraryId?: string;
  all?: boolean;
  /** The list this is, where the page around it decides; without it the reader switches. */
  view?: "missing" | "cutoff";
  /** The section names itself, where the page shows more than one. */
  titled?: boolean;
  /** The library named holds several media types and all of them are listed. */
  whole?: boolean;
  /** A section of a longer page: its own heading, and the page scrolls. */
  embedded?: boolean;
}) {
  const routed = (useParams({ strict: false }) as { categoryId?: string }).categoryId;
  // The global Wanted page names its library, or lists every library at once.
  const categoryId = all ? undefined : libraryId ?? routed;
  const kind = useLibrary(categoryId)?.kind;
  const words = vocabularyOf(info, kind);
  const COLUMNS = columnsOf(info);
  const search = useSearch({ strict: false }) as {
    sort?: Sort;
    dir?: "asc" | "desc";
    size?: number;
    view?: "missing" | "cutoff" | "near";
    layout?: IndexView;
    cause?: Cause;
  };
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const sort: Sort = search.sort ?? "artist";
  const dir = search.dir ?? "asc";
  const size = PAGE_SIZES.find((candidate) => candidate === Number(search.size)) ?? 50;
  // Lidarr's two Wanted lists: albums missing tracks, and albums below the library's cutoff (M1d).
  const view = fixed ?? (search.view === "cutoff" ? "cutoff" : "missing");
  const near = fixed === undefined && search.view === "near";
  // Radarr's three views here too (asked 2026-09-30); the table stays the default, as Lidarr's Wanted.
  const layout: IndexView = search.layout === "poster" || search.layout === "overview" ? search.layout : "list";
  const cause = view === "missing" ? search.cause : undefined;
  const causes = useWantedCauses(categoryId);
  const looking = useListLook({ kind: "wanted", id: categoryId ?? "all" });

  // Cursor paging (never OFFSET): the cursor that opened each page seen so far.
  // Kept per view, so the first fetch after a sort or view change already starts over rather than sending the old cursor.
  const pagingKey = [categoryId, whole, sort, dir, size, view, cause].join("|");
  const [paging, setPaging] = useState<{ key: string; cursors: (string | undefined)[] }>({ key: pagingKey, cursors: [undefined] });
  const cursors = paging.key === pagingKey ? paging.cursors : [undefined];
  const setCursors = (next: (held: (string | undefined)[]) => (string | undefined)[]) =>
    setPaging({ key: pagingKey, cursors: next(cursors) });
  const page = cursors.length - 1;

  const works = useQuery({
    queryKey: ["wanted", categoryId, whole, view, sort, dir, size, cause, cursors[page]],
    queryFn: () => ok(api.GET("/works", {
      params: {
        query: {
          cursor: cursors[page], limit: size, sort, dir,
          wanted: view === "missing", cutoff_unmet: view === "cutoff", cause,
          category_id: categoryId ? Number(categoryId) : undefined,
          whole_library: whole || undefined,
        },
      },
    })),
  });

  // The total comes from the library's counter, as every count does (section 21.12).
  const libraries = useLibraries();
  const total = cause
    ? causeTotals(causes.data?.items ?? []).find((entry) => entry.cause === cause)?.works
    : view === "missing" && !whole ? libraries.data?.find((library) => String(library.id) === categoryId)?.wanted : undefined;
  const pages = total === undefined ? undefined : Math.max(1, Math.ceil(total / size));

  const canAdd = useCanAdd((library) => all || String(library.id) === categoryId);
  const searchable = canAdd;
  // A search of the page or of everything is one library's; across libraries each row searches itself.
  const searchesLibrary = searchable && !all && !whole;
  // A work of a mixed library opens on its own page, not under the first member.
  const linked = whole ? undefined : categoryId;

  const setView = (next: {
    sort?: Sort; dir?: "asc" | "desc"; size?: number; view?: "missing" | "cutoff" | "near"; layout?: IndexView; cause?: Cause;
  }) => void navigate({ to: ".", search: (held: Record<string, unknown>) => ({ ...held, sort, dir, size, view, layout, ...next }), replace: true });

  const [rowResult, setRowResult] = useState<Record<number, string>>({});
  const grab = useMutation({
    mutationFn: (workId: number) => ok(api.POST("/works/{id}/grab", { params: { path: { id: workId } } })),
    onMutate: (workId) => setRowResult((held) => ({ ...held, [workId]: t("identifyAs.searching") })),
    onSuccess: (data, workId) => {
      const message = grabNote(data);
      setRowResult((held) => ({ ...held, [workId]: message }));
      void queryClient.invalidateQueries({ queryKey: ["wanted"] });
    },
    onError: (_, workId) =>
      setRowResult((held) => ({ ...held, [workId]: t("workWanted.searchFailedIsAnIndexer") })),
  });

  const searchLibrary = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (workIds?: number[]) => {
      if (!categoryId) return undefined;
      return ok(api.POST("/categories/{id}/search", {
        params: { path: { id: Number(categoryId) } },
        body: workIds ? { work_ids: workIds } : view === "cutoff" ? { cutoff_unmet: true } : undefined,
      }));
    },
  });

  const [interactive, setInteractive] = useState<Work | null>(null);
  const items = works.data?.items ?? [];
  const nextCursor = works.data?.next_cursor;

  if (near) {
    return (
      <section className="flex h-full flex-col">
        <div className="flex shrink-0 items-center gap-2 border-b border-border-subtle px-4 py-2">
          <Button onClick={() => setView({ view: "missing" })}>{t("nearMisses.back")}</Button>
          <h2 className="text-sm font-medium">{t("nearMisses.title")}</h2>
        </div>
        <NearMisses categoryId={categoryId} whole={whole} />
      </section>
    );
  }

  return (
    <section className={embedded ? "flex flex-col border-b border-border-subtle" : "flex h-full flex-col"}>
      <div className="shrink-0 border-b border-border-subtle px-4 py-2">
      <SectionHeader
        embedded={embedded}
        title={embedded ? (titled ? (view === "missing" ? t("nav.missing") : t("nav.upgrades")) : undefined) : t("workIndex.status.wanted")}
        subtitle={view === "missing"
            ? t("workWanted.monitoredAndNotYetComplete")
            : t("workWanted.completeButAFile")}
        facts={fixed === undefined && (
        <div className="flex gap-1" role="group" aria-label={t("workWanted.whichWanted", { works: words.works ?? "" })}>
          {(["missing", "cutoff"] as const).map((option) => (
            <button
              key={option}
              type="button"
              aria-pressed={!near && view === option}
              onClick={() => setView({ view: option })}
              className={viewButton(!near && view === option)}
            >
              {option === "missing" ? t("workIndex.status.missing") : t("workWanted.cutoffUnmet")}
            </button>
          ))}
          <button type="button" aria-pressed={near} onClick={() => setView({ view: "near" })} className={viewButton(near)}>
            {t("nearMisses.title")}
          </button>
        </div>
        )}
        actions={
        <span className="flex flex-wrap items-center gap-2 text-xs text-ink-muted">
          <SearchingLink />
          <IndexViewToggle view={layout} onChange={(next) => setView({ layout: next })} />
          {layout === "poster" && <ListCustomizeButton looking={looking} />}
          {searchLibrary.isSuccess &&
            (searchLibrary.data?.duplicate ? t("workWanted.thatSearchIsAlreadyRunning") : t("personPage.searchingInTheBackground"))}
          {searchLibrary.isError && <Failed error={searchLibrary.error} inline className="text-danger">{t("workWanted.theSearchCouldNot")}</Failed>}
          {!canAdd && <span>{t("workSearchTab.searchingNeedsAddAccess")}</span>}
          {searchesLibrary && (
          <>
          <button
            type="button"
            disabled={searchLibrary.isPending || items.length === 0}
            onClick={() => searchLibrary.mutate(items.map((work) => work.id))}
            className={toolbarButton}
          >
            <Search aria-hidden className="size-3.5" />
            {t("workWanted.searchThisPage")}
          </button>
          <button
            type="button"
            disabled={searchLibrary.isPending || items.length === 0}
            onClick={() => searchLibrary.mutate(undefined)}
            className={toolbarButton}
          >
            <Search aria-hidden className="size-3.5" />
            {t("workWanted.searchAll")}
          </button>
          </>
          )}
        </span>
        }
      />
      </div>

      <ListCustomizePanel looking={looking} offered={{ poster: ["size", "showTitle", "showMonitored", "showAvailability", "showSearch"] }} />

      {view === "missing" && !whole && <WantedCauses categoryId={categoryId} selected={cause} onSelect={(next) => setView({ cause: next })} />}

      {layout !== "list" && (
        <div className={embedded ? undefined : "min-h-0 flex-1 overflow-y-auto"}>
          {works.isLoading && <PageMessage>{t("mediaServers.loading")}</PageMessage>}
          {works.isError && <PageMessage>{t("workWanted.wantedItemsCouldNot")}</PageMessage>}
          {works.isSuccess && items.length === 0 && page === 0 && (
            <EmptyState icon={<Search aria-hidden className="size-6" />} title={t("workWanted.nothingWanted", { work: words.work ?? "" })} />
          )}
          {layout === "poster" ? (
            <PosterWall entries={items.map((work) => workEntry(work, linked, info, kind))} options={looking.look} />
          ) : (
            <OverviewRows entries={items.map((work) => workEntry(work, linked, info, kind))} />
          )}
        </div>
      )}

      {layout === "list" && (
      <div className={embedded ? undefined : "min-h-0 flex-1 overflow-y-auto"}>
        <div role="row" className={`${GRID} sticky top-0 border-b border-border-subtle bg-surface py-2 text-xs font-medium text-ink-muted`}>
          {COLUMNS.map((column) => (
            <button
              key={column.sort}
              type="button"
              onClick={() => setView({ sort: column.sort, dir: sort === column.sort && dir === "asc" ? "desc" : "asc" })}
              className="flex items-center gap-1 text-left hover:text-ink"
            >
              {column.label}
              {sort === column.sort &&
                (dir === "asc" ? <ArrowUp aria-hidden className="size-3" /> : <ArrowDown aria-hidden className="size-3" />)}
            </button>
          ))}
          <span />
          <span />
        </div>

        {works.isLoading && <PageMessage>{t("mediaServers.loading")}</PageMessage>}
        {works.isError && <PageMessage>{t("workWanted.wantedItemsCouldNot")}</PageMessage>}
        {works.isSuccess && items.length === 0 && page === 0 && (
          <EmptyState icon={<Search aria-hidden className="size-6" />} title={t("workWanted.nothingWanted", { work: words.work ?? "" })} />
        )}
        {items.map((work) => (
          <div key={work.id} role="row" className={`${GRID} border-b border-border-subtle py-1.5 text-sm`}>
            <span className="truncate max-md:basis-full max-md:text-xs max-md:text-ink-muted">{work.artist ?? ""}</span>
            <Link {...workEntry(work, linked, info, kind).link} className="truncate hover:underline max-md:min-w-0 max-md:flex-1">
              {work.title}
              {work.catalogue_only && <span className="ml-2"><CatalogueBadge /></span>}
            </Link>
            <span className="text-ink-muted max-md:hidden">{work.year ?? ""}</span>
            <span className="text-xs text-ink-muted max-md:hidden">
              {work.last_searched_at ? new Date(work.last_searched_at).toLocaleString(undefined, { hour12: false }) : t("transcode.setup.vf.deinterlaceOff")}
            </span>
            <StateBadge state={work.wanted_state} />
            <span className="flex items-center justify-end gap-2 text-xs text-ink-muted">
              <span className="truncate">{rowResult[work.id]}</span>
              {canAdd && (
              <>
              {searchable && (
              <button
                type="button"
                title={t("workWanted.searchSendTheBest")}
                aria-label={t("workWanted.searchFor", { title: work.title })}
                disabled={grab.isPending && grab.variables === work.id}
                onClick={() => grab.mutate(work.id)}
                className="rounded-md border border-border-subtle p-1 hover:text-ink disabled:opacity-50"
              >
                <Search aria-hidden className="size-3.5" />
              </button>
              )}
              <button
                type="button"
                title={t("workWanted.interactiveSearchChooseTheRelease")}
                aria-label={t("workWanted.interactiveSearchFor", { title: work.title })}
                onClick={() => setInteractive(work)}
                className="rounded-md border border-border-subtle p-1 hover:text-ink"
              >
                <ListFilter aria-hidden className="size-3.5" />
              </button>
              </>
              )}
            </span>
          </div>
        ))}
      </div>
      )}

      <div className="flex shrink-0 items-center gap-3 border-t border-border-subtle px-4 py-2 text-xs text-ink-muted">
        <button
          type="button"
          disabled={page === 0}
          onClick={() => setCursors((held) => held.slice(0, -1))}
          className={toolbarButton}
        >
          {t("player.previous")}
        </button>
        <span>
          {t("workWanted.page", { page: page + 1 })}
          {pages !== undefined && t("workWanted.of", { pages })}
          {total !== undefined && ` · ${total.toLocaleString()} ${total === 1 ? words.work : words.works}`}
        </span>
        <button
          type="button"
          disabled={!nextCursor}
          onClick={() => setCursors((held) => [...held, nextCursor])}
          className={toolbarButton}
        >
          {t("player.next")}
        </button>
        <label className="ml-auto flex items-center gap-1.5">
          {t("workWanted.perPage")}
          <select
            value={size}
            onChange={(event) => setView({ size: Number(event.target.value) })}
            className="rounded-md border border-border-subtle bg-canvas px-1.5 py-0.5"
          >
            {PAGE_SIZES.map((option) => (
              <option key={option} value={option}>
                {option}
              </option>
            ))}
          </select>
        </label>
      </div>

      {interactive && (
        <InteractiveSearch workId={interactive.id} title={interactive.title} onClose={() => setInteractive(null)} />
      )}
    </section>
  );
}

function StateBadge({ state }: { state?: string }) {
  if (!state) return <span />;
  return (
    <span
      className={`w-fit rounded-full border px-1.5 py-px text-[0.6875rem] ${
        state === "MISSING" ? "border-danger text-danger" : "border-warn text-warn"
      }`}
    >
      {STATE_LABEL[state] ?? state}
    </span>
  );
}

const viewButton = (pressed: boolean) =>
  `rounded-md border px-2 py-1 text-xs ${pressed ? "border-accent bg-active text-active-ink" : "border-border-subtle text-ink-muted hover:text-ink"}`;

const toolbarButton =
  "flex items-center gap-1 rounded-md border border-border-subtle px-2 py-1 hover:text-ink disabled:opacity-50";
