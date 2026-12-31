import { ageLabel, shownAge } from "@/lib/ageBadge";
import type { LinkProps } from "@tanstack/react-router";
import { Link } from "@tanstack/react-router";
import * as DropdownMenu from "@radix-ui/react-dropdown-menu";
import { LayoutGrid, Rows3, Settings2, StretchHorizontal } from "lucide-react";

import { albumStatusFill, useStatusLabel, type AlbumStatus } from "@/lib/albumStatus";
import type { components } from "@/api/schema";
import type { useLibraryList } from "@/list/useLibraryList";
import { t, vocabularyOf } from "@/lib/i18n";
import { remoteImage } from "@/lib/remoteImage";
import { useLibrary } from "@/lib/useLibrary";
import { useMediaTypes, type MediaTypeInfo } from "@/lib/useMediaTypes";
import { HeartButton } from "@/ui/HeartButton";
import { MenuCheck } from "@/ui/MenuCheck";

import { CoverArt } from "./CoverArt";
import { ActionButtons, MonitorToggle, useItemActions } from "./LevelItemActions";
import { ArtistCoverMark, Poster } from "./Poster";
import { WatchBadge } from "./WatchBadge";
import { formatBytes } from "@/lib/format";

/** One album or artist as Radarr's index views show it (asked 2026-09-30), whichever list it came from. */
export interface IndexEntry {
  id: number;
  kind: "works" | "artists" | "tracks";
  title: string;
  subtitle?: string;
  year?: number;
  status?: AlbumStatus;
  presentCount?: number;
  requiredCount?: number;
  monitored?: boolean;
  overview?: string;
  sizeBytes?: number;
  artistCover?: boolean;
  image: { subject: "works" | "people"; id: number } | null;
  /** A provider's picture, for a work whose picture is not its own artwork (a series' poster). */
  imageSrc?: string;
  /** A tall poster rather than a square cover. */
  portrait?: boolean;
  /** A logo marking the tile, its organisation's: a series' network. */
  badgeSrc?: string;
  badgeTitle?: string;
  /** What the counts count: "tracks", "episodes". */
  partsLabel?: string;
  /** The caller's watch state of the work, from the list read. */
  watch?: Work["watch"];
  link: LinkProps | null;
}

export type IndexView = "poster" | "overview" | "list";

type Work = components["schemas"]["Work"];

/** A work from the works list as the index views show it: inside its library when there is one, in its type's shape. */
export function workEntry(work: Work, categoryId?: string, info?: MediaTypeInfo, kind?: string): IndexEntry {
  return {
    id: work.id, kind: "works", title: work.title,
    subtitle: [work.artist, work.narrators && t("work.readBy", { narrators: work.narrators }), work.year, work.age === undefined ? null : ageLabel(shownAge(work.age, false) ?? 0), work.unverified ? "unverified" : null, work.catalogue_only ? t("workPage.notOnMusicBrainz") : null].filter(Boolean).join(" · "),
    year: work.year, status: work.status, presentCount: work.present_count, requiredCount: work.required_count,
    monitored: work.monitored, overview: work.overview, sizeBytes: work.size_bytes, artistCover: work.artist_cover,
    // Nothing to ask for when neither the work, its lead nor a provider poster has a picture.
    image: work.no_artwork && !work.poster_url ? null : { subject: "works", id: work.id },
    imageSrc: work.poster_url ? remoteImage(work.poster_url, "small") : undefined,
    badgeSrc: work.badge_url ? remoteImage(work.badge_url, "thumb") : undefined,
    badgeTitle: work.badge_name,
    watch: work.watch,
    portrait: info?.work_image === "poster",
    partsLabel: info ? vocabularyOf(info, kind).parts : undefined,
    link: categoryId
      ? { to: "/library/$categoryId/works/$workId", params: { categoryId, workId: String(work.id) } }
      : { to: "/works/$id", params: { id: String(work.id) } },
  };
}

/** An organisation's logo on a light chip, as a corner badge: the logos are drawn for a white ground. */
function LogoBadge({ src, title }: { src: string; title?: string }) {
  return (
    <span title={title} className="flex h-6 max-w-16 items-center rounded-md bg-white/90 px-1.5 shadow-sm">
      <img src={src} alt={title ?? ""} loading="lazy" className="max-h-4 max-w-full object-contain" />
    </span>
  );
}

export const POSTER_WIDTHS = { small: 128, medium: 168, large: 224 } as const;
export type PosterSize = keyof typeof POSTER_WIDTHS;
export const POSTER_GAP = 16;
export const POSTER_PADDING = 24;
export const OVERVIEW_ROW_HEIGHT = 168;
const POSTER_LABEL_HEIGHT = 46;
const POSTER_BAR_HEIGHT = 10;
const POSTER_SEARCH_HEIGHT = 34;

/** Radarr's poster Options: size and what each tile shows, remembered per person. */
export interface PosterOptions {
  size: PosterSize;
  showTitle: boolean;
  showMonitored: boolean;
  showAvailability: boolean;
  showSearch: boolean;
}
export const DEFAULT_POSTER_OPTIONS: PosterOptions = {
  size: "medium", showTitle: true, showMonitored: true, showAvailability: true, showSearch: false,
};

/** A poster row's height for the options chosen: the cover (square, or taller by imageRatio), then what is shown under it. */
export function posterRowHeight(options: PosterOptions, cellWidth: number, imageRatio = 1): number {
  return (
    cellWidth * imageRatio + POSTER_GAP + (options.showTitle ? POSTER_LABEL_HEIGHT : 0) +
    (options.showAvailability ? POSTER_BAR_HEIGHT : 0) + (options.showSearch ? POSTER_SEARCH_HEIGHT : 0)
  );
}

const FAVORITE_SUBJECT = { works: "work", artists: "person", tracks: "work_part" } as const;

/** The heart of an album, artist or track. */
function EntryHeart({ entry }: { entry: IndexEntry }) {
  return <HeartButton subject={FAVORITE_SUBJECT[entry.kind]} id={entry.id} name={entry.title} />;
}

const actionable = (entry: IndexEntry) => entry.kind === "works" || entry.kind === "artists";

/** One poster with Radarr's bookmark and hover actions; a component of its own, since the actions are hooks. */
export function IndexPoster({ entry, options }: { entry: IndexEntry; options: PosterOptions }) {
  const actions = useItemActions(entry.kind, entry.id, entry.monitored);
  return (
    <div>
      <Poster
        subject={entry.image?.subject ?? "works"}
        imageId={entry.image?.id ?? null}
        title={entry.title}
        subtitle={entry.subtitle ?? (entry.year != null ? String(entry.year) : undefined)}
        link={entry.link}
        imageSrc={entry.imageSrc}
        portrait={entry.portrait}
        badge={
          entry.watch || entry.artistCover || entry.badgeSrc ? (
            <span className="flex items-center gap-1">
              <WatchBadge watch={entry.watch} />
              {entry.artistCover ? <ArtistCoverMark /> : entry.badgeSrc ? <LogoBadge src={entry.badgeSrc} title={entry.badgeTitle} /> : undefined}
            </span>
          ) : undefined
        }
        topLeft={options.showMonitored ? <MonitorToggle actions={actions} /> : undefined}
        heart={<EntryHeart entry={entry} />}
        hoverActions={actionable(entry) ? <ActionButtons actions={actions} showNote={false} /> : undefined}
        showTitle={options.showTitle}
        round={entry.kind === "artists"}
        status={options.showAvailability ? entry.status : undefined}
        presentCount={entry.presentCount}
        requiredCount={entry.requiredCount}
      />
      {options.showSearch && actionable(entry) && (
        <button
          type="button"
          disabled={actions.search.isPending}
          onClick={() => actions.search.mutate()}
          className="mt-1.5 w-full truncate rounded-md border border-border-subtle py-1 text-xs text-ink-muted hover:text-ink disabled:opacity-50"
          title={actions.note}
        >
          {actions.note ?? t("action.search")}
        </button>
      )}
    </div>
  );
}

const menuItem = "flex cursor-default items-center gap-2 rounded px-2 py-1 outline-none data-[highlighted]:bg-canvas";

/** Radarr's poster Options menu. */
export function PosterOptionsMenu({ options, onChange }: { options: PosterOptions; onChange: (next: PosterOptions) => void }) {
  const toggles: readonly { key: "showTitle" | "showMonitored" | "showAvailability" | "showSearch"; label: string }[] = [
    { key: "showTitle", label: t("indexViews.showTitle") },
    { key: "showMonitored", label: t("indexViews.showMonitored") },
    { key: "showAvailability", label: t("indexViews.showAvailabilityBar") },
    { key: "showSearch", label: t("indexViews.showSearchButton") },
  ];
  return (
    <DropdownMenu.Root>
      <DropdownMenu.Trigger aria-label={t("indexViews.posterOptions")} title={t("indexViews.posterOptions")} className="rounded-md border border-border-subtle p-1.5 text-ink-muted hover:text-ink">
        <Settings2 aria-hidden className="size-4" />
      </DropdownMenu.Trigger>
      <DropdownMenu.Portal>
        <DropdownMenu.Content align="end" sideOffset={4} className="z-50 min-w-48 rounded-md border border-border-subtle bg-surface p-1 text-sm shadow-lg">
          <DropdownMenu.Label className="px-2 py-1 text-xs text-ink-muted">{t("indexViews.posterSize")}</DropdownMenu.Label>
          <DropdownMenu.RadioGroup value={options.size} onValueChange={(size) => onChange({ ...options, size: size as PosterSize })}>
            {(Object.keys(POSTER_WIDTHS) as PosterSize[]).map((size) => (
              <DropdownMenu.RadioItem key={size} value={size} onSelect={(event) => event.preventDefault()} className={`${menuItem} capitalize`}>
                <MenuCheck />
                {size}
              </DropdownMenu.RadioItem>
            ))}
          </DropdownMenu.RadioGroup>
          <DropdownMenu.Separator className="my-1 h-px bg-border-subtle" />
          {toggles.map((toggle) => (
            <DropdownMenu.CheckboxItem
              key={toggle.key}
              checked={options[toggle.key]}
              onSelect={(event) => event.preventDefault()}
              onCheckedChange={(checked) => onChange({ ...options, [toggle.key]: checked })}
              className={menuItem}
            >
              <MenuCheck />
              {toggle.label}
            </DropdownMenu.CheckboxItem>
          ))}
        </DropdownMenu.Content>
      </DropdownMenu.Portal>
    </DropdownMenu.Root>
  );
}

/** Radarr's three views, as a button group. */
export function IndexViewToggle({
  view,
  onChange,
  offered,
}: {
  view: IndexView;
  onChange: (view: IndexView) => void;
  /** The views this index has; all three when absent. */
  offered?: readonly IndexView[];
}) {
  const modes = [
    { mode: "poster" as const, icon: LayoutGrid, label: t("franchise.view.poster") },
    { mode: "overview" as const, icon: StretchHorizontal, label: t("tab.overview") },
    { mode: "list" as const, icon: Rows3, label: t("activity.table") },
  ].filter(({ mode }) => !offered || offered.includes(mode));
  return (
    <div className="flex items-center rounded-md border border-border-subtle">
      {modes.map(({ mode, icon: Icon, label }) => (
        <button
          key={mode}
          type="button"
          aria-pressed={view === mode}
          aria-label={label}
          title={label}
          onClick={() => onChange(mode)}
          className={`p-1.5 first:rounded-l-md last:rounded-r-md focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent ${
            view === mode ? "bg-active text-active-ink" : "text-ink-muted hover:bg-canvas hover:text-ink"
          }`}
        >
          <Icon aria-hidden className="size-4" />
        </button>
      ))}
    </div>
  );
}

/** Radarr's Overview: a cover, the name, a paragraph about it and its details, a row each. */
export function OverviewList<T>({
  list,
  entryOf,
}: {
  list: ReturnType<typeof useLibraryList<T>>;
  entryOf: (item: T) => IndexEntry;
}) {
  // Taken off the list first: the compiler reads `ref={list.scrollRef}` as reading a ref during render.
  const { scrollRef } = list;
  return (
    <div ref={scrollRef} className="h-full overflow-auto">
      <div style={{ height: list.totalSize, position: "relative" }}>
        {list.virtualItems.map((virtual) => {
          const item = list.items[virtual.index];
          if (!item) return null;
          const entry = entryOf(item);
          return (
            <div key={entry.id} className="absolute inset-x-0 px-4" style={{ height: virtual.size, transform: `translateY(${virtual.start}px)` }}>
              <OverviewRow entry={entry} />
            </div>
          );
        })}
      </div>
    </div>
  );
}

function OverviewRow({ entry }: { entry: IndexEntry }) {
  const actions = useItemActions(entry.kind, entry.id, entry.monitored);
  const statusLabel = useStatusLabel();
  const libraryId = (entry.link as { params?: { categoryId?: string } } | null | undefined)?.params?.categoryId;
  const library = useLibrary(libraryId);
  const own = useMediaTypes().find((info) => info.key === library?.media_type);
  const parts = entry.partsLabel ?? (own ? vocabularyOf(own, library?.kind).parts : undefined) ?? t("indexViews.parts");
  const details = [
    entry.year != null ? String(entry.year) : null,
    entry.requiredCount != null
      ? `${entry.presentCount ?? 0} of ${entry.requiredCount} ${entry.kind === "artists" ? "albums" : parts}`
      : null,
    entry.status ? statusLabel(entry.status, libraryId) : null,
    entry.sizeBytes ? formatBytes(entry.sizeBytes) : null,
  ].filter((detail): detail is string => detail !== null);
  const body = (
    <div className="flex h-full gap-4 border-b border-border-subtle py-3">
      <div className="relative h-full shrink-0" style={{ width: (OVERVIEW_ROW_HEIGHT - 24) * (entry.portrait ? 0.67 : 1) }}>
        {entry.imageSrc ? (
          <img src={entry.imageSrc} alt="" loading="lazy" className="size-full rounded-md border border-border-subtle object-cover" />
        ) : entry.image && (
          <CoverArt
            subject={entry.image.subject}
            workId={entry.image.id}
            title={entry.title}
            size="small"
            className={`size-full border border-border-subtle object-cover ${entry.kind === "artists" ? "rounded-full" : "rounded-md"}`}
          />
        )}
        {entry.artistCover && (
          <span className="absolute right-1 top-1">
            <ArtistCoverMark />
          </span>
        )}
      </div>
      <div className="flex min-w-0 flex-1 flex-col gap-1">
        <div className="flex items-center gap-2">
          <MonitorToggle actions={actions} />
          <EntryHeart entry={entry} />
          <span className="truncate text-base font-medium">{entry.title}</span>
          {entry.subtitle && <span className="truncate text-sm text-ink-muted">{entry.subtitle}</span>}
          {actionable(entry) && (
            <span className="ml-auto shrink-0">
              <ActionButtons actions={actions} />
            </span>
          )}
        </div>
        {entry.overview && <p className="line-clamp-3 text-sm text-ink-muted">{entry.overview}</p>}
        <div className="mt-auto flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-ink-muted">
          {entry.status && <span className={`size-2 rounded-full ${albumStatusFill(entry.status)}`} />}
          {details.map((detail) => (
            <span key={detail}>{detail}</span>
          ))}
        </div>
      </div>
    </div>
  );
  return entry.link ? (
    <Link {...entry.link} className="block h-full hover:bg-surface">
      {body}
    </Link>
  ) : (
    body
  );
}

/** A table row's monitored bookmark, or its search and refresh buttons. */
export function RowActions({ column, entry }: { column: "monitored" | "actions" | "favorite"; entry: IndexEntry }) {
  const actions = useItemActions(entry.kind, entry.id, entry.monitored);
  if (column === "favorite") return <EntryHeart entry={entry} />;
  return column === "monitored" ? <MonitorToggle actions={actions} /> : <ActionButtons actions={actions} showNote={false} />;
}

/** Posters for a paged list (Wanted), unvirtualised: one page is at most a hundred. */
export function PosterWall({ entries, options }: { entries: readonly IndexEntry[]; options: PosterOptions }) {
  return (
    <div className="grid gap-4 p-4" style={{ gridTemplateColumns: `repeat(auto-fill, minmax(${POSTER_WIDTHS[options.size]}px, 1fr))` }}>
      {entries.map((entry) => (
        <IndexPoster key={entry.id} entry={entry} options={options} />
      ))}
    </div>
  );
}

/** The Overview for a paged list (Wanted), unvirtualised. */
export function OverviewRows({ entries }: { entries: readonly IndexEntry[] }) {
  return (
    <div className="px-4">
      {entries.map((entry) => (
        <div key={entry.id} style={{ height: OVERVIEW_ROW_HEIGHT }}>
          <OverviewRow entry={entry} />
        </div>
      ))}
    </div>
  );
}
