import { Fragment, useEffect, useRef, useState } from "react";
import { Link, useNavigate, useSearch } from "@tanstack/react-router";
import * as DropdownMenu from "@radix-ui/react-dropdown-menu";
import { useInfiniteQuery } from "@tanstack/react-query";
import { Columns3, Bookmark, BookmarkCheck, ChevronDown, ChevronRight, Link2, Search, Trash2, User, FileInput, Repeat } from "lucide-react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import type { MediaTypeInfo } from "@/lib/useMediaTypes";
import { t, type Vocabulary } from "@/lib/i18n";
import { Button } from "@/ui/Button";
import { ReadFailed } from "@/ui/Failed";
import { Chip } from "@/ui/Chip";
import { MenuCheck } from "@/ui/MenuCheck";
import { HeartButton } from "@/ui/HeartButton";
import { ConfirmDialog } from "@/ui/ConfirmDialog";

import { useShowThumbnails } from "@/lib/interfacePreferences";

import { FileThumb } from "../FileThumb";
import { PlayButton } from "../player/PlayButton";
import { ReadButton } from "../reader/ReadButton";
import { useUnsearched } from "@/lib/useUnsearched";
import { FileFindings } from "../FileFindings";
import { TargetChip } from "./TargetChip";
import { TranscodeBadge, useTranscodeAction } from "./FileExpert";
import { RowMenu } from "@/ui/RowMenu";
import { useHolderName } from "@/lib/albumStatus";
import { fileTagChips, formatMinutes, partState, sceneNumber, type PartState } from "./workFormat";
import { formatPlaytime } from "@/lib/format";

type Part = components["schemas"]["WorkPart"];
type Group = components["schemas"]["WorkGroup"];
type Credit = components["schemas"]["Credit"];

const PART_COLUMNS = ["files", "quality", "codec", "audio", "subtitles", "group", "size", "runtime", "aired", "credits"] as const;
export type PartColumn = (typeof PART_COLUMNS)[number];

/** The columns a person hides on the parts tables, kept in the address (`hide=runtime,aired`) so a link carries the view. */
export function usePartColumns(): { hidden: ReadonlySet<PartColumn>; toggle: (column: PartColumn) => void } {
  const search = useSearch({ strict: false }) as { hide?: string };
  const navigate = useNavigate();
  const hidden = new Set(String(search.hide ?? "").split(",").filter((entry): entry is PartColumn => PART_COLUMNS.includes(entry as PartColumn)));
  const toggle = (column: PartColumn) => {
    const next = new Set(hidden);
    if (!next.delete(column)) next.add(column);
    void navigate({ to: ".", search: (held: Record<string, unknown>) => ({ ...held, hide: next.size ? [...next].join(",") : undefined }), replace: true });
  };
  return { hidden, toggle };
}

/** Which of the parts tables' columns show: the file's chips as a whole or one kind at a time, runtime, air date, credits. */
export function PartColumnsMenu() {
  const { hidden, toggle } = usePartColumns();
  const labels: Record<PartColumn, string> = {
    files: t("partColumns.files"), quality: t("partColumns.quality"), codec: t("partColumns.codec"), audio: t("partColumns.audio"),
    subtitles: t("partColumns.subtitles"), group: t("partColumns.group"), size: t("partColumns.size"), runtime: t("partColumns.runtime"), aired: t("partColumns.aired"), credits: t("partColumns.credits"),
  };
  return (
    <DropdownMenu.Root>
      <DropdownMenu.Trigger aria-label={t("partColumns.title")} title={t("partColumns.title")} className="flex items-center gap-1 self-end rounded-md border border-border-subtle px-2 py-1 text-xs text-ink-muted hover:text-ink">
        <Columns3 aria-hidden className="size-3.5" />
        {t("partColumns.title")}
      </DropdownMenu.Trigger>
      <DropdownMenu.Portal>
        <DropdownMenu.Content align="end" sideOffset={4} className="z-50 min-w-44 rounded-md border border-border-subtle bg-surface p-1 text-sm shadow-lg">
          {PART_COLUMNS.map((column) => (
            <DropdownMenu.CheckboxItem
              key={column}
              checked={!hidden.has(column)}
              onSelect={(event) => event.preventDefault()}
              onCheckedChange={() => toggle(column)}
              className="flex cursor-default items-center gap-2 rounded px-2 py-1 outline-none data-[highlighted]:bg-canvas"
            >
              <MenuCheck />
              {labels[column]}
            </DropdownMenu.CheckboxItem>
          ))}
        </DropdownMenu.Content>
      </DropdownMenu.Portal>
    </DropdownMenu.Root>
  );
}

/** Every part of a work, or of one group, a page at a time until all are here; nothing is fetched until enabled. */
export function useAllParts(workId: number, group: string | undefined, enabled = true) {
  const parts = useInfiniteQuery({
    queryKey: ["work", workId, "parts", group ?? null],
    enabled,
    initialPageParam: "",
    queryFn: ({ pageParam }) => ok(api.GET("/works/{id}/parts", {
      params: { path: { id: workId }, query: { limit: 200, ...(group !== undefined ? { group } : {}), ...(pageParam ? { cursor: pageParam } : {}) } },
    })),
    getNextPageParam: (last) => last.next_cursor || undefined,
  });
  const { hasNextPage, isFetchingNextPage, isFetchNextPageError, fetchNextPage } = parts;
  // Not after a failed page, or the effect asks again on every render it causes.
  useEffect(() => {
    if (hasNextPage && !isFetchingNextPage && !isFetchNextPageError) void fetchNextPage();
  }, [hasNextPage, isFetchingNextPage, isFetchNextPageError, fetchNextPage]);
  return { parts: (parts.data?.pages ?? []).flatMap((page) => page.items), loading: parts.isLoading, error: parts.error };
}

/** Where a part's time comes from and when it starts to count as missing, for the reader who doubts it. */
function outNote(part: Part): string | undefined {
  if (!part.available_basis) return undefined;
  if (part.available_basis === "unannounced") return t("work.outUnannounced");
  return t("work.outBasis", { basis: part.available_basis, hours: part.out_grace_hours ?? 36 });
}

const STATE: Record<PartState, { label: string; tone: string }> = {
  present: { label: t("workParts.onDisk"), tone: "text-ok" },
  elsewhere: { label: t("albumStatus.elsewhereUnnamed"), tone: "text-accent" },
  missing: { label: t("workIndex.status.missing"), tone: "text-danger" },
  upcoming: { label: t("workParts.notOutYet"), tone: "text-ink-muted" },
  unmonitored: { label: t("workIndex.status.unmonitored"), tone: "text-ink-muted" },
};

/** What a part row may do; an absent action is one the viewer may not take. */
export interface PartActions {
  onMonitor?: (part: Part, monitored: boolean) => void;
  /** Search one part on its own: only a type that narrows a group's search to a part (an episode) offers it. */
  onGrab?: (part: Part, group: Group) => void;
  onInteractive?: (part: Part, group: Group) => void;
  onRemove?: (part: Part, deleteFiles: boolean) => void;
  /** What a part takes part in beyond its work (a crossover event, the same broadcast in another series). */
  badgesOf?: (part: Part) => React.ReactNode;
  /** Rows around a part's own, in its group: another series' episodes of the same crossover event, in watch order. */
  rowsAround?: (part: Part, placement: "before" | "after") => React.ReactNode;
  onCrossover?: (part: Part) => void;
  /** Put a file the server has on a part that has none. */
  onUseFile?: (part: Part) => void;
  /** The work the parts belong to: what it plays opens in that work's own player card. */
  workId?: number;
}

/** Sonarr's season: a header with its monitoring, counts and searches, opening to its episodes. */
export function GroupSection({
  workId,
  group,
  initiallyOpen,
  categoryId,
  info,
  words,
  actions,
  onGroupMonitor,
  onGroupGrab,
  onGroupInteractive,
  note,
  focusRef,
}: {
  workId: number;
  group: Group;
  initiallyOpen: boolean;
  categoryId: string | undefined;
  info: MediaTypeInfo | undefined;
  words: Vocabulary;
  actions: PartActions;
  onGroupMonitor?: (monitored: boolean) => void;
  onGroupGrab?: () => void;
  onGroupInteractive?: () => void;
  note?: string;
  /** The part a link asked for: its row is marked and scrolled to. */
  focusRef?: string;
}) {
  const [open, setOpen] = useState(initiallyOpen);
  const Chevron = open ? ChevronDown : ChevronRight;
  const { parts, loading, error } = useAllParts(workId, group.ref, open);
  return (
    <section className="rounded-lg border border-border-subtle bg-surface">
      <header className="flex items-center gap-3 px-3 py-2">
        <MonitorToggle monitored={group.monitored} label={group.label} onChange={onGroupMonitor} />
        <button type="button" onClick={() => setOpen(!open)} aria-expanded={open} className="flex flex-1 items-center gap-2 text-left">
          <Chevron aria-hidden className="size-4 text-ink-muted" />
          <span className="text-sm font-semibold">{group.label}</span>
          <span className="text-xs text-ink-muted">
            {group.present_count}
            {group.required_count ? `/${Math.max(group.required_count, group.present_count)}` : ""}
          </span>
        </button>
        {group.next_out && group.present_count === 0 && (
          <span className="rounded-full border border-warn px-1.5 py-px text-[0.6875rem] text-warn">
            {t("work.notOutUntil", { date: new Date(group.next_out).toLocaleDateString(undefined, { dateStyle: "medium" }) })}
          </span>
        )}
        {note && <span className="text-xs text-ink-muted">{note}</span>}
        {onGroupGrab && (
          <Button variant="icon" title={t("workParts.searchAndSendTheBestRelease", { label: group.label })} aria-label={`${t("action.search")} ${group.label}`} onClick={onGroupGrab}>
            <Search aria-hidden className="size-4" />
          </Button>
        )}
        {onGroupInteractive && (
          <Button variant="icon" title={t("workParts.chooseTheReleaseYourself")} aria-label={`${t("action.interactive")} ${group.label}`} onClick={onGroupInteractive}>
            <User aria-hidden className="size-4" />
          </Button>
        )}
      </header>
      {open && (
        <div className="border-t border-border-subtle">
          {error !== null && <div className="px-3 py-2"><ReadFailed error={error} /></div>}
          {loading ? (
            <p className="px-3 py-2 text-xs text-ink-muted">{t("work.loading")}</p>
          ) : (error === null || parts.length > 0) && (
            <PartTable parts={parts} group={group} categoryId={categoryId} info={info} words={words} actions={actions} focusRef={focusRef} />
          )}
        </div>
      )}
    </section>
  );
}

/** Lidarr's tracklist or a season's episodes: one row per part, under its section's heading when there are several. */
export function PartTable({
  parts,
  group,
  categoryId,
  info,
  words,
  actions,
  focusRef,
  workOut,
}: {
  parts: readonly Part[];
  group: Group | undefined;
  categoryId: string | undefined;
  info: MediaTypeInfo | undefined;
  words: Vocabulary;
  actions: PartActions;
  focusRef?: string;
  /** When the work is out, for parts without a date of their own. */
  workOut?: string;
}) {
  if (parts.length === 0) return <p className="px-3 py-2 text-xs text-ink-muted">{t("work.noParts", words)}</p>;
  const sections = [...new Set(parts.map((part) => part.section ?? ""))];
  const headed = sections.length > 1;
  return (
    <table className="w-full text-sm">
      {sections.map((section) => (
        <tbody key={section}>
          {headed && (
            <tr>
              <th colSpan={6} className="bg-canvas px-3 py-1 text-left text-xs font-medium text-ink-muted">
                {section}
              </th>
            </tr>
          )}
          {parts
            .filter((part) => (part.section ?? "") === section)
            .map((part, index, inSection) => (
              <Fragment key={part.id}>
                {part.composition && part.composition !== inSection[index - 1]?.composition && (
                  <tr>
                    <th colSpan={6} className="px-3 pt-2 text-left text-xs font-medium">{part.composition}</th>
                  </tr>
                )}
                {actions.rowsAround?.(part, "before")}
                <PartRow part={part} group={group} categoryId={categoryId} info={info} actions={actions} focused={focusRef === part.media_ref} workOut={workOut} />
                {actions.rowsAround?.(part, "after")}
              </Fragment>
            ))}
        </tbody>
      ))}
    </table>
  );
}

function PartRow({
  part,
  group,
  categoryId,
  info,
  actions,
  focused,
  workOut,
}: {
  part: Part;
  group: Group | undefined;
  categoryId: string | undefined;
  info: MediaTypeInfo | undefined;
  actions: PartActions;
  focused: boolean;
  workOut: string | undefined;
}) {
  const { hidden } = usePartColumns();
  const rowRef = useRef<HTMLTableRowElement>(null);
  useEffect(() => {
    if (focused) rowRef.current?.scrollIntoView({ block: "center" });
  }, [focused]);
  const unsearched = useUnsearched(info, categoryId);
  const [removing, setRemoving] = useState(false);
  const [deleteFiles, setDeleteFiles] = useState(false);
  const holder = useHolderName()(categoryId);
  const shown = partState(part, undefined, workOut);
  const state = shown === "elsewhere" && holder ? { ...STATE[shown], label: t("albumStatus.elsewhere", { name: holder }) } : STATE[shown];
  const title = part.preferred_title ?? part.title ?? part.media_ref;
  const [opened] = useState(() => Date.now());
  // The hour matters only for what is still to come.
  const out = part.available_at
    ? new Date(part.available_at).toLocaleString(undefined, { dateStyle: "medium", timeStyle: Date.parse(part.available_at) > opened ? "short" : undefined })
    : part.date;
  const absolute = part.alt_numbers?.absolute;
  const scene = sceneNumber(part);
  const [thumbnails] = useShowThumbnails();
  // A video's episode row leads with its file's frame; a row without a file keeps the space, so the titles line up.
  const framed = thumbnails && info?.video_files === true;
  const chips = part.file && !hidden.has("files") ? fileTagChips(part.file).filter((chip) => !chip.column || !hidden.has(chip.column)) : [];
  // A pictured row keeps to two lines: the title, then the first badges with the others behind a count.
  const shownChips = framed ? chips.slice(0, 2) : chips;
  const moreChips = chips.slice(shownChips.length).map((chip) => chip.text).join(" · ");
  const transcode = useTranscodeAction(part.file?.media_object_id, categoryId);
  return (
    <tr ref={rowRef} className={`border-b border-border-subtle last:border-0 align-middle ${focused ? "bg-accent/10" : ""}`}>
      <td className="w-9 px-3 py-1.5">
        <MonitorToggle monitored={part.monitored} label={title} onChange={actions.onMonitor && ((monitored) => actions.onMonitor?.(part, monitored))} small />
      </td>
      <td className="w-12 py-1.5 tabular-nums text-ink-muted">{part.number ?? part.media_ref}</td>
      <td className="py-1.5">
        <div className="flex gap-3">
          {framed && (part.file ? <FileThumb mediaObjectId={part.file.media_object_id} kind="frame" placeholder /> : <span aria-hidden className="w-[clamp(4rem,9vw,9rem)] shrink-0" />)}
          <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-2 gap-y-0.5 self-center">
            <span>{title}</span>
            {part.preferred_title && part.title && <span className="text-xs text-ink-muted">{part.title}</span>}
            {part.artist_credit && <span className="text-xs text-ink-muted">{part.artist_credit}</span>}
            {absolute && <span className="text-xs text-ink-muted">#{absolute}</span>}
            {part.in_edition && (
              <span className="text-xs text-ink-muted">
                {t("work.inEdition")}{" "}
                {categoryId ? (
                  <Link to="/library/$categoryId/works/$workId/$tab" params={{ categoryId, workId: String(part.in_edition.work_id), tab: "overview" }} className="hover:text-accent hover:underline">
                    {part.in_edition.title}
                  </Link>
                ) : (
                  part.in_edition.title
                )}
              </span>
            )}
            {scene && (
              <span className="text-xs text-ink-muted" title={t("work.sceneNumberHint", { number: scene })}>
                {t("work.sceneNumber", { number: scene })}
              </span>
            )}
            {framed && part.file && <span aria-hidden className="basis-full" />}
            {part.file && !hidden.has("files") && (
              <span className="flex flex-wrap items-center gap-1">
                {shownChips.map((chip) => (
                  <Chip key={chip.text} tone={chip.tone} title={chip.title}>{chip.text}</Chip>
                ))}
                {moreChips && <Chip title={moreChips}>+{chips.length - shownChips.length}</Chip>}
                {!unsearched && <TargetChip file={part.file} />}
              </span>
            )}
            {part.file && actions.workId !== undefined && <FileFindings workId={actions.workId} mediaObjectId={part.file.media_object_id} />}
            {part.file && !hidden.has("files") && <TranscodeBadge mediaObjectId={part.file.media_object_id} categoryId={categoryId} onlyTrouble={framed} />}
            <span className="text-xs text-ink-muted empty:hidden">{transcode.outcome}</span>
            {!hidden.has("credits") && <PartCredits credits={part.credits ?? []} categoryId={categoryId} info={info} />}
            {actions.badgesOf?.(part)}
          </div>
        </div>
      </td>
      <td className={`${hidden.has("runtime") ? "hidden" : "hidden sm:table-cell"} whitespace-nowrap py-1.5 pr-3 text-xs text-ink-muted`}>
        {part.runtime_ms ? (part.runtime_ms >= 10 * 60_000 ? formatMinutes(part.runtime_ms) : formatPlaytime(part.runtime_ms)) : ""}
        {part.rating ? <span className="ml-2" title={part.votes ? t("work.partVotes", { votes: part.votes }) : undefined}>★ {part.rating.toFixed(1)}</span> : null}
      </td>
      <td className={`${hidden.has("aired") ? "hidden" : "hidden md:table-cell"} whitespace-nowrap py-1.5 pr-3 text-xs text-ink-muted`} title={outNote(part)}>
        {out ?? ""}
        {out && part.available_basis && part.available_confidence !== "high" && " ≈"}
      </td>
      <td className="py-1.5 pr-3 text-right text-xs sm:whitespace-nowrap">
        <span className={state.tone}>{state.label}</span>
        <HeartButton subject="work_part" id={part.id} name={title} className="ml-2 inline-flex align-middle" />
        {group && actions.onGrab && (
          <Button variant="icon" className="ml-2" title={t("workParts.searchForItAnd")} aria-label={`${t("action.search")} ${title}`} onClick={() => actions.onGrab?.(part, group)}>
            <Search aria-hidden className="size-3.5" />
          </Button>
        )}
        {part.file && (
          <>
            <PlayButton extension={part.file.extension} item={{ mediaObjectId: part.file.media_object_id, title, durationMs: part.runtime_ms ?? undefined, file: part.file, unsearched, workId: actions.workId }} />
            <ReadButton mediaObjectId={part.file.media_object_id} extension={part.file.extension} title={title} categoryId={categoryId} />
          </>
        )}
        <RowMenu label={`${t("addAnywhere.more")} ${title}`} entries={[
          group && actions.onInteractive ? { label: t("action.interactive"), hint: t("workParts.chooseTheReleaseYourself"), Icon: User, run: () => actions.onInteractive?.(part, group) } : undefined,
          actions.onCrossover ? { label: t("crossover.action"), Icon: Link2, run: () => actions.onCrossover?.(part) } : undefined,
          actions.onUseFile && !part.file ? { label: t("useFile.action"), Icon: FileInput, run: () => actions.onUseFile?.(part) } : undefined,
          transcode.offered ? { label: t("transcode.now.button"), hint: transcode.blocked, Icon: Repeat, disabled: transcode.blocked !== undefined || transcode.busy, run: transcode.start } : undefined,
          actions.onRemove ? { label: t("workParts.stopWantingIt"), Icon: Trash2, danger: true, run: () => setRemoving(true) } : undefined,
        ]} />
        {transcode.dialog}
        {removing && actions.onRemove && (
          <ConfirmDialog
            title={t("work.remove.title", { title })}
            consequence={t("workParts.itIsNoLongerWantedIts")}
            confirmLabel={t("action.remove")}
            danger
            onCancel={() => setRemoving(false)}
            onConfirm={() => {
              actions.onRemove?.(part, deleteFiles && part.file != null);
              setRemoving(false);
            }}
          >
            {part.file && (
              <label className="flex items-center gap-2 text-sm">
                <input type="checkbox" checked={deleteFiles} onChange={(event) => setDeleteFiles(event.target.checked)} />
                {t("work.remove.deleteFiles")}
              </label>
            )}
          </ConfirmDialog>
        )}
      </td>
    </tr>
  );
}

/** A part's own people under its title, one line per role as the type names them: "Director Ann · Guest star Bo (Cy)". */
function PartCredits({ credits, categoryId, info }: { credits: readonly Credit[]; categoryId: string | undefined; info: MediaTypeInfo | undefined }) {
  if (credits.length === 0) return null;
  const roles = [...new Set(credits.map((credit) => credit.role))];
  const label = (role: string) => info?.roles.find((entry) => entry.key === role)?.label ?? role.replace(/_/g, " ");
  return (
    <span className="text-xs text-ink-muted">
      {roles.map((role, index) => (
        <span key={role}>
          {index > 0 && " · "}
          {label(role)}{" "}
          {credits
            .filter((credit) => credit.role === role)
            .slice(0, 5)
            .map((credit, position) => (
              <span key={`${credit.person_id}-${credit.character ?? ""}`}>
                {position > 0 && ", "}
                <PersonLink id={credit.person_id} name={credit.person_name} categoryId={categoryId} />
                {credit.character ? ` (${credit.character})` : ""}
              </span>
            ))}
        </span>
      ))}
    </span>
  );
}

/** A person's page, inside the library when there is one. */
export function PersonLink({ id, name, categoryId }: { id: number; name: string; categoryId: string | undefined }) {
  const link = categoryId
    ? ({ to: "/library/$categoryId/people/$personId", params: { categoryId, personId: String(id) } } as const)
    : ({ to: "/people/$id", params: { id: String(id) } } as const);
  return (
    <Link {...link} className="hover:text-accent hover:underline">
      {name}
    </Link>
  );
}

/** The bookmark Sonarr and Radarr monitor with; read-only without the right to change it. */
export function MonitorToggle({ monitored, label, onChange, small = false }: { monitored: boolean; label: string; onChange?: (monitored: boolean) => void; small?: boolean }) {
  const size = small ? "size-3.5" : "size-4";
  return (
    <Button
      variant="icon"
      aria-pressed={monitored}
      aria-label={`${monitored ? t("action.unmonitor") : t("action.monitor")} ${label}`}
      disabled={!onChange}
      onClick={() => onChange?.(!monitored)}
    >
      {monitored ? <BookmarkCheck aria-hidden className={`${size} text-accent`} /> : <Bookmark aria-hidden className={size} />}
    </Button>
  );
}
