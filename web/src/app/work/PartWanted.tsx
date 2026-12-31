import { tr } from "@/lib/i18nRich";
import { useEffect, useRef, useState } from "react";
import { Link, useParams } from "@tanstack/react-router";
import { useInfiniteQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { Search } from "lucide-react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";

import { vocabularyOf, t } from "@/lib/i18n";
import { useLibrary } from "@/lib/useLibrary";
import { useLibraries } from "@/lib/resources";
import { useLibraryLabel } from "@/lib/libraryLabel";
import type { MediaTypeInfo } from "@/lib/useMediaTypes";
import { Button } from "@/ui/Button";
import { Chip } from "@/ui/Chip";

import { InteractiveSearch } from "../InteractiveSearch";
import { grabNote } from "./grabNote";
import { fileTagChips } from "./workFormat";
import { SectionHeader } from "./SectionHeader";
import { SearchingLink } from "./SearchingLink";
import { NearMisses } from "./NearMisses";
import { useDebouncedValue } from "../useDebouncedValue";

type Part = components["schemas"]["WantedPart"];

type View = "missing" | "cutoff";

/** Sonarr's Wanted for a type wanted part by part: Missing (monitored, out, no file) and Cutoff unmet (files below the
 *  library's target or cutoff). A search covers the part's whole group, so a pack can fill several rows at once. */
export function PartWanted({ info, libraryId, all = false, view: fixed, embedded = false, titled = false, whole = false }: {
  info: MediaTypeInfo | undefined;
  libraryId?: string;
  all?: boolean;
  /** The list this is, where the page around it decides; without it the reader switches. */
  view?: View;
  /** The section names itself, where the page shows more than one. */
  titled?: boolean;
  /** The library named holds several media types and all of them are listed. */
  whole?: boolean;
  /** A section of a longer page: its own heading. */
  embedded?: boolean;
}) {
  const routed = (useParams({ strict: false }) as { categoryId?: string }).categoryId;
  // The global Wanted page names its library, or lists every part-wanted library at once.
  const categoryId = all ? undefined : libraryId ?? routed;
  const words = vocabularyOf(info, useLibrary(categoryId)?.kind);
  const libraries = useLibraries();
  const label = useLibraryLabel();
  const libraryName = (id: number) => { const found = libraries.data?.find((library) => library.id === id); return found ? label(found) : ""; };
  const [chosenView, setView] = useState<View>("missing");
  const view = fixed ?? chosenView;
  const [near, setNear] = useState(false);
  const [text, setText] = useState("");
  const filter = useDebouncedValue(text.trim(), 300);
  const [oldest, setOldest] = useState(false);
  const queryClient = useQueryClient();
  const [dialog, setDialog] = useState<Part | null>(null);
  const keyOf = (part: Part) => `${part.work_id}:${part.group_ref}`;
  const [notes, setNotes] = useState<Record<string, string>>({});

  const pages = useInfiniteQuery({
    queryKey: ["wanted", "parts", categoryId ?? "all", whole, view, filter, oldest],
    initialPageParam: "",
    queryFn: ({ pageParam }) => ok(api.GET("/wanted/parts", {
      params: { query: { category_id: categoryId ? Number(categoryId) : undefined, whole_library: whole || undefined, limit: 100, view, ...(filter ? { q: filter } : {}), ...(oldest ? { sort: "oldest" as const } : {}), ...(pageParam ? { cursor: pageParam } : {}) } },
    })),
    getNextPageParam: (last) => last.next_cursor || undefined,
  });
  const rows = (pages.data?.pages ?? []).flatMap((page) => page.items);
  const judged = pages.data?.pages[0]?.judged !== false;

  // While every listed group is searched the list is read again once, at the end, not after each.
  const sweeping = useRef(false);
  const grab = useMutation({
    mutationFn: async (part: Part) => {
      const { data, error } = await api.POST("/works/{id}/grab", { params: { path: { id: part.work_id }, query: { group: part.group_ref } } });
      if (error) throw error;
      return { part, data };
    },
    onSuccess: ({ part, data }) => {
      setNotes((current) => ({ ...current, [keyOf(part)]: grabNote(data) }));
      if (!sweeping.current) void queryClient.invalidateQueries({ queryKey: ["wanted", "parts"] });
    },
    onError: (_error, part) => setNotes((current) => ({ ...current, [keyOf(part)]: t("partWanted.searchFailedIsAnIndexer") })),
  });

  const [sweep, setSweep] = useState<{ done: number; total: number } | null>(null);
  const searchListed = async () => {
    const seasons = new Map<string, Part>();
    for (const episode of rows) seasons.set(keyOf(episode), episode);
    const queue = [...seasons.values()];
    sweeping.current = true;
    for (const [index, episode] of queue.entries()) {
      setSweep({ done: index, total: queue.length });
      try {
        await grab.mutateAsync(episode);
      } catch {
        // the row's own note says it failed; the sweep goes on
      }
    }
    sweeping.current = false;
    void queryClient.invalidateQueries({ queryKey: ["wanted", "parts"] });
    setSweep(null);
  };

  const sentinel = useRef<HTMLDivElement>(null);
  const { hasNextPage, isFetchingNextPage, isFetchNextPageError, fetchNextPage } = pages;
  useEffect(() => {
    const element = sentinel.current;
    // A failed page is not asked again from here: a visible sentinel would loop on it.
    if (!element || !hasNextPage || isFetchNextPageError) return;
    const observer = new IntersectionObserver((entries) => {
      if (entries[0]?.isIntersecting && !isFetchingNextPage) void fetchNextPage();
    });
    observer.observe(element);
    return () => observer.disconnect();
  }, [hasNextPage, isFetchingNextPage, isFetchNextPageError, fetchNextPage, rows.length]);

  if (near) {
    return (
      <section className="flex flex-col gap-3 p-4">
        <div className="flex items-center gap-2">
          <Button onClick={() => setNear(false)}>{t("nearMisses.back")}</Button>
          <h2 className="text-sm font-medium">{t("nearMisses.title")}</h2>
        </div>
        <NearMisses categoryId={categoryId} whole={whole} />
      </section>
    );
  }

  return (
    <section className={`flex flex-col gap-3 p-4 ${embedded ? "border-b border-border-subtle" : ""}`}>
      <SectionHeader
        embedded={embedded}
        title={embedded ? (titled ? (view === "missing" ? t("nav.missing") : t("nav.upgrades")) : undefined) : t("workIndex.status.wanted")}
        facts={
      <div className="flex flex-wrap items-center gap-2">
        {fixed === undefined && (["missing", "cutoff"] as const).map((key) => (
          <button
            key={key}
            type="button"
            aria-pressed={view === key}
            onClick={() => setView(key)}
            className={`rounded-full border px-3 py-1 text-xs ${view === key ? "border-accent bg-active text-active-ink" : "border-border-subtle text-ink-muted hover:text-ink"}`}
          >
            {key === "missing" ? t("workIndex.status.missing") : t("partWanted.cutoffUnmet")}
          </button>
        ))}
        {fixed === undefined && (
          <button type="button" onClick={() => setNear(true)} className="rounded-full border border-border-subtle px-3 py-1 text-xs text-ink-muted hover:text-ink">
            {t("nearMisses.title")}
          </button>
        )}
        <input
          type="search"
          value={text}
          onChange={(event) => setText(event.target.value)}
          placeholder={t("partWanted.filter")}
          aria-label={t("partWanted.filter")}
          className="rounded-md border border-border-subtle bg-transparent px-2 py-1 text-xs"
        />
        {view === "missing" ? (
          <select
            value={oldest ? "oldest" : "newest"}
            onChange={(event) => setOldest(event.target.value === "oldest")}
            aria-label={t("partWanted.newestFirst")}
            className="rounded-md border border-border-subtle bg-transparent px-2 py-1 text-xs"
          >
            <option value="newest">{t("partWanted.newestFirst")}</option>
            <option value="oldest">{t("partWanted.oldestFirst")}</option>
          </select>
        ) : undefined}
      </div>
        }
        actions={
        <>
        <SearchingLink />
        {rows.length > 0 && (view === "cutoff" || view === "missing") ? (
          <button
            type="button"
            disabled={sweep !== null}
            onClick={() => void searchListed()}
            className="flex items-center gap-1 rounded-md border border-border-subtle px-2 py-1 text-xs text-ink-muted hover:text-ink disabled:opacity-50"
          >
            <Search aria-hidden className="size-3.5" />
            {sweep ? t("partWanted.searchingOf", { done: sweep.done + 1, total: sweep.total }) : t("partWanted.searchListed", { groups: words.groups ?? "" })}
          </button>
        ) : undefined}
        </>
        }
      />
      <p className="text-xs text-ink-muted">
        {view === "missing"
          ? t("partWanted.monitoredThatAreOutAndNot", { parts: words.parts ?? "", group: words.group ?? "" })
          : t("partWanted.onDiskWhoseFileIsBelow", { Parts: words.Parts ?? "", group: words.group ?? "", part: words.part ?? "" })}
      </p>
      {view === "cutoff" && !judged && categoryId && (
        <p className="text-sm text-ink-muted">
          {tr("partWanted.noTarget", { link: <Link to="/library/$categoryId/config/quality" params={{ categoryId: categoryId ?? "" }} className="text-accent underline">
            {t("partWanted.qualityPage")}
          </Link> })}
        </p>
      )}
      {pages.isLoading && <p className="text-sm text-ink-muted">{t("mediaServers.loading")}</p>}
      {pages.error !== null && !pages.isLoading && <p className="text-sm text-danger">{t("importLists.preview.failed")}</p>}
      {!pages.isLoading && rows.length === 0 && pages.error === null && (view === "missing" || judged) && (
        <p className="text-sm text-ink-muted">{view === "missing" ? t("partWanted.nothingIsMissing") : t("partWanted.everyMeasuredFileMeetsThe")}</p>
      )}
      <ul className="flex flex-col divide-y divide-border-subtle rounded-lg border border-border-subtle bg-surface">
        {rows.map((part) => {
          const note = notes[keyOf(part)];
          return (
            <li key={part.part_id} className="flex flex-wrap items-center gap-3 px-3 py-2 text-sm">
              <Link to="/library/$categoryId/works/$workId" params={{ categoryId: String(part.category_id), workId: String(part.work_id) }} className="w-56 truncate font-medium hover:underline">
                {part.work_title}
              </Link>
              {all && <span className="w-28 truncate text-xs text-ink-muted">{libraryName(part.category_id)}</span>}
              <span className="w-28 truncate text-ink-muted">
                {part.group_label} · {part.number}
              </span>
              <span className="min-w-0 flex-1 truncate">{part.title ?? t("partWanted.tba")}</span>
              <span className="w-24 text-xs text-ink-muted">{part.date ?? ""}</span>
              {part.file && (
                <span className="flex flex-wrap gap-1">
                  {fileTagChips(part.file).slice(0, 3).map((chip) => (
                    <Chip key={chip.text} tone={chip.tone} title={chip.title}>{chip.text}</Chip>
                  ))}
                </span>
              )}
              {note && <span className="text-xs text-ink-muted">{note}</span>}
              <button
                type="button"
                title={view === "missing" ? t("partWanted.searchThisAndSendTheBest", { group: words.group ?? "" }) : t("partWanted.searchThisForAStrictlyBetter", { group: words.group ?? "" })}
                aria-label={t("partWanted.search", { work_title: part.work_title, group_label: part.group_label })}
                onClick={() => grab.mutate(part)}
                className="text-ink-muted hover:text-ink"
              >
                <Search aria-hidden className="size-4" />
              </button>
              <button
                type="button"
                onClick={() => setDialog(part)}
                className="rounded-md border border-border-subtle px-2 py-0.5 text-xs text-ink-muted hover:text-ink"
              >
                {t("partWanted.interactive")}
              </button>
            </li>
          );
        })}
      </ul>
      {pages.hasNextPage && (
        <div ref={sentinel} className="py-2 text-center text-xs text-ink-muted">
          {pages.isFetchingNextPage ? t("mediaServers.loading") : ""}
        </div>
      )}
      {dialog && (
        <InteractiveSearch
          workId={dialog.work_id}
          scope={{ group: dialog.group_ref, part: view === "cutoff" ? dialog.part_id : undefined }}
          title={view === "cutoff" ? `${dialog.work_title} ${dialog.group_label} ${dialog.number}` : `${dialog.work_title}, ${dialog.group_label}`}
          onClose={() => setDialog(null)}
        />
      )}
    </section>
  );
}
