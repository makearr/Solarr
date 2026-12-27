import * as DropdownMenu from "@radix-ui/react-dropdown-menu";
import { Link, useParams, useRouterState } from "@tanstack/react-router";
import { Building2, ChevronDown, ChevronRight, Compass, Ellipsis, Layers, Plus, Users } from "lucide-react";
import { useState } from "react";

import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import { useDiscoverLibraries, useLibraryTree } from "@/lib/resources";
import { arrangeLibraries, useSidebarPins } from "@/lib/sidebarLibraries";
import { useMediaTypes } from "@/lib/useMediaTypes";
import { useOpenGroups, useOpenLibrary } from "@/lib/useOpenSections";
import { useShowCollections } from "@/lib/useShowCollections";
import { useSidebarCollapsed } from "@/list/useNarrow";
import { MediaTypeIcon } from "@/ui/MediaTypeIcon";

import { Logo } from "./Logo";
import { useNavBadges } from "./navBadges";
import { entryTab, sectionAt, visibleNavigation, type BadgeName, type NavEntry, type NavGroup, type Viewer } from "./sections";
import { SettingsSidebar } from "./SettingsSidebar";
import { focusRing, rowStyle } from "./sidebarStyle";
import { useViewer } from "./useViewer";

type LibraryEntry = components["schemas"]["Library"];

/** A library's default level: the person's last-visited one (ADR-54) while the library still declares it, else Artists
 *  (Lidarr's landing view), else its first. */
export function defaultLevelKey(library: LibraryEntry): string | undefined {
  if (library.members?.length) return "all";
  const keys = new Set(library.levels.map((level) => level.key));
  if (library.last_level && keys.has(library.last_level)) return library.last_level;
  return library.levels.find((level) => level.key === "artists")?.key ?? library.levels[0]?.key;
}

const menuStyle = "z-50 max-h-[80vh] min-w-48 overflow-y-auto rounded-md border border-border-subtle bg-surface p-1 text-sm shadow-lg";
const menuItemStyle = "flex cursor-default items-center gap-2 rounded px-2 py-1.5 outline-none data-[highlighted]:bg-raised";

/** The sidebar. `expanded` forces the full width (the phone's drawer); otherwise it is an icon rail on medium screens,
 *  except inside Settings, whose menu has no icon-only form. */
export function Sidebar({ expanded = false }: { expanded?: boolean }) {
  const viewer = useViewer();
  const path = useRouterState({ select: (state) => state.location.pathname });
  const narrow = useSidebarCollapsed();
  const inSettings = viewer.administrator && (path === "/settings" || path.startsWith("/settings/"));
  const rail = narrow && !expanded && !inSettings;

  return (
    <nav
      data-region="sidebar"
      aria-label={t("sidebar.sections")}
      className={`flex shrink-0 flex-col overflow-x-hidden overflow-y-auto border-r border-border-subtle bg-sidebar pb-3 ${
        expanded ? "h-full w-64" : rail ? "w-[58px]" : "w-[228px]"
      }`}
    >
      {inSettings ? <SettingsSidebar viewer={viewer} /> : <MainSidebar viewer={viewer} rail={rail} path={path} />}
    </nav>
  );
}

function MainSidebar({ viewer, rail, path }: { viewer: Viewer; rail: boolean; path: string }) {
  const badges = useNavBadges(viewer);
  const groups = useOpenGroups();
  const visible = visibleNavigation(viewer);
  const current = sectionAt(path)?.key;
  const group = (entries: NavGroup) => (
    <Group key={entries.key} label={entries.label} rail={rail} open={groups.isOpen(entries.key)} onToggle={() => groups.toggle(entries.key)}>
      {entries.entries.map((entry) => (
        <EntryRow key={entry.key} entry={entry} viewer={viewer} rail={rail} active={current === entry.key} badge={entry.badge ? badges[entry.badge] : ""} />
      ))}
    </Group>
  );
  return (
    <>
      <div className={`flex items-center py-3 ${rail ? "justify-center px-2" : "px-4"}`}>
        <Logo showName={!rail} size="lg" />
      </div>
      {visible.filter((entry) => entry.key === "overview").map(group)}
      <Libraries viewer={viewer} rail={rail} open={groups.isOpen("libraries")} onToggle={() => groups.toggle("libraries")} />
      {visible.filter((entry) => entry.key !== "overview").map(group)}
    </>
  );
}

function Group({ label, rail, open, onToggle, action, children }: {
  label: string;
  rail: boolean;
  open: boolean;
  onToggle: () => void;
  action?: React.ReactNode;
  children: React.ReactNode;
}) {
  return (
    <div className="px-2">
      {rail ? (
        <div aria-hidden className="mx-1 my-2 border-t border-border-subtle" />
      ) : (
        <div className="flex items-center gap-1 pt-3 pb-1">
          <button type="button" onClick={onToggle} aria-expanded={open} className={`flex flex-1 items-center justify-between rounded px-2 text-xs text-ink-muted hover:text-ink ${focusRing}`}>
            <span>{label}</span>
            {open ? <ChevronDown aria-hidden className="size-3" /> : <ChevronRight aria-hidden className="size-3" />}
          </button>
          {action}
        </div>
      )}
      {(rail || open) && <ul className="flex flex-col gap-0.5">{children}</ul>}
    </div>
  );
}

const BADGE_WARNS: ReadonlySet<BadgeName> = new Set<BadgeName>(["review", "status"]);

function Badge({ children, warn, active }: { children: React.ReactNode; warn?: boolean; active?: boolean }) {
  const colour = active ? "bg-active-ink/20 text-active-ink" : warn ? "bg-warn/15 text-warn" : "bg-accent/15 text-accent";
  return <span className={`ml-auto shrink-0 rounded-full px-1.5 text-[0.6875rem] font-medium tabular-nums ${colour}`}>{children}</span>;
}

function EntryRow({ entry, viewer, rail, active, badge }: { entry: NavEntry; viewer: Viewer; rail: boolean; active: boolean; badge: string }) {
  const target = entryTab(entry.key, entry.tabs, viewer);
  const Icon = entry.icon;
  const warns = entry.badge !== undefined && BADGE_WARNS.has(entry.badge);
  return (
    <li>
      <Link
        to={(target?.path ?? entry.path) as never}
        search={(target?.search ?? {}) as never}
        title={rail ? entry.label : undefined}
        aria-label={rail ? [entry.label, badge].filter(Boolean).join(" ") : undefined}
        aria-current={active ? "page" : undefined}
        className={`relative ${rowStyle(active, rail)}`}
      >
        <Icon aria-hidden className="size-4 shrink-0" />
        {!rail && <span className="truncate">{entry.label}</span>}
        {badge !== "" && !rail && <Badge warn={warns} active={active}>{badge}</Badge>}
        {badge !== "" && rail && <span aria-hidden className={`absolute top-1 right-1 size-1.5 rounded-full ${warns ? "bg-warn" : "bg-accent"}`} />}
      </Link>
    </li>
  );
}

function Libraries({ viewer, rail, open, onToggle }: { viewer: Viewer; rail: boolean; open: boolean; onToggle: () => void }) {
  const all = useLibraryTree().data ?? [];
  const params = useParams({ strict: false }) as { categoryId?: string };
  const [pins] = useSidebarPins();
  const current = all.find((library) => [library, ...(library.members ?? [])].some((entry) => String(entry.id) === params.categoryId));
  const { shown, more } = arrangeLibraries(all, pins, current?.id);
  const [openLibrary, toggleLibrary] = useOpenLibrary(current ? String(current.id) : undefined);
  const [moreOpen, setMoreOpen] = useState(false);
  if (!viewer.administrator && all.length === 0) return null;

  const node = (library: LibraryEntry) => (
    <LibraryNode
      key={library.id}
      library={library}
      rail={rail}
      current={library === current}
      open={openLibrary === String(library.id)}
      onToggle={() => toggleLibrary(String(library.id))}
    />
  );
  const addLibrary = viewer.administrator && (
    <Link to="/settings/libraries" aria-label={t("nav.addLibrary")} title={t("nav.addLibrary")} className={`rounded p-0.5 text-ink-muted hover:text-ink ${focusRing}`}>
      <Plus aria-hidden className="size-3.5" />
    </Link>
  );

  return (
    <Group label={t("nav.libraries")} rail={rail} open={open} onToggle={onToggle} action={addLibrary}>
      {shown.map(node)}
      {more.length > 0 && !rail && (
        <li>
          <button type="button" onClick={() => setMoreOpen((held) => !held)} aria-expanded={moreOpen} className={rowStyle(false)}>
            <Ellipsis aria-hidden className="size-4 shrink-0" />
            <span>{t("nav.more")}</span>
            <Badge>{more.length}</Badge>
          </button>
          {moreOpen && <ul className="flex flex-col gap-0.5">{more.map(node)}</ul>}
        </li>
      )}
      {more.length > 0 && rail && (
        <li>
          <DropdownMenu.Root>
            <DropdownMenu.Trigger aria-label={t("nav.more")} title={t("nav.more")} className={`w-full ${rowStyle(false, true)}`}>
              <Ellipsis aria-hidden className="size-4 shrink-0" />
            </DropdownMenu.Trigger>
            <DropdownMenu.Portal>
              <DropdownMenu.Content side="right" align="start" sideOffset={6} className={menuStyle}>
                {more.map((library) => (
                  <DropdownMenu.Item key={library.id} asChild>
                    <Link to="/library/$categoryId/$level" params={{ categoryId: String(library.id), level: defaultLevelKey(library) ?? "all" }} className={menuItemStyle}>
                      <MediaTypeIcon mediaType={library.media_type} aria-hidden className="size-4 shrink-0" />
                      {library.name}
                    </Link>
                  </DropdownMenu.Item>
                ))}
              </DropdownMenu.Content>
            </DropdownMenu.Portal>
          </DropdownMenu.Root>
        </li>
      )}
    </Group>
  );
}

function useLibraryRows(library: LibraryEntry): LibraryRow[] {
  const mediaTypes = useMediaTypes();
  const showCollections = useShowCollections();
  const discover = useDiscoverLibraries().data;
  return libraryEntries(library, library.members ?? [], {
    showCollections,
    withDiscover: discover?.some((entry) => entry.category_id === library.id) ?? false,
    typeName: (entry) => mediaTypes.find((info) => info.key === entry.media_type)?.work.many ?? entry.media_type,
    kindLabel: (entry) => mediaTypes.find((info) => info.key === entry.media_type)?.kinds?.find((kind) => kind.key === entry.kind)?.label,
  });
}

function RowIcon({ row }: { row: LibraryRow }) {
  const style = "size-4 shrink-0";
  if (row.discover) return <Compass aria-hidden className={style} />;
  if (row.entity === "franchise") return <Layers aria-hidden className={style} />;
  if (row.entity === "person") return <Users aria-hidden className={style} />;
  if (row.entity === "organisation") return <Building2 aria-hidden className={style} />;
  return <MediaTypeIcon mediaType={row.mediaType} aria-hidden className={style} />;
}

/** One row's link, the same in the open tree and in the rail's flyout, whose menu hands it its own props and ref. */
function RowLink({ library, row, active, className, ...rest }: { library: LibraryEntry; row: LibraryRow; active: boolean; className: string; ref?: React.Ref<HTMLAnchorElement> }) {
  const body = (
    <>
      <RowIcon row={row} />
      <span className="truncate" title={row.discover ? undefined : row.label}>{row.discover ? t("discover.page") : row.label}</span>
    </>
  );
  if (row.discover) {
    return <Link {...rest} to="/discover" search={{ library: library.id }} className={className}>{body}</Link>;
  }
  return (
    <Link {...rest} to="/library/$categoryId/$level" params={{ categoryId: row.id, level: row.key }} aria-current={active ? "page" : undefined} className={className}>
      {body}
    </Link>
  );
}

function LibraryNode({ library, rail, current, open, onToggle }: {
  library: LibraryEntry;
  rail: boolean;
  current: boolean;
  open: boolean;
  onToggle: () => void;
}) {
  const params = useParams({ strict: false }) as { categoryId?: string; level?: string };
  const rows = useLibraryRows(library);
  const target = defaultLevelKey(library);
  const categoryId = String(library.id);
  const isHere = (row: LibraryRow) => !row.discover && row.id === params.categoryId && row.key === params.level;
  const keyOf = (row: LibraryRow) => (row.discover ? "discover" : `${row.id}:${row.key}`);

  if (rail) {
    return (
      <li>
        <DropdownMenu.Root>
          <DropdownMenu.Trigger aria-label={library.name} title={library.name} className={`w-full ${rowStyle(current, true)}`}>
            <MediaTypeIcon mediaType={library.media_type} aria-hidden className="size-4 shrink-0" />
          </DropdownMenu.Trigger>
          <DropdownMenu.Portal>
            <DropdownMenu.Content side="right" align="start" sideOffset={6} className={menuStyle}>
              {target && (
                <DropdownMenu.Item asChild>
                  <Link to="/library/$categoryId/$level" params={{ categoryId, level: target }} className={`${menuItemStyle} font-semibold`}>{library.name}</Link>
                </DropdownMenu.Item>
              )}
              {rows.map((row) => (
                <DropdownMenu.Item key={keyOf(row)} asChild>
                  <RowLink library={library} row={row} active={isHere(row)} className={`${menuItemStyle} ${isHere(row) ? "bg-active text-active-ink" : ""}`} />
                </DropdownMenu.Item>
              ))}
            </DropdownMenu.Content>
          </DropdownMenu.Portal>
        </DropdownMenu.Root>
      </li>
    );
  }

  const nameStyle = `flex min-w-0 flex-1 items-center gap-2.5 rounded-md px-2 py-1.5 text-sm hover:bg-raised ${focusRing} ${current ? "font-medium text-ink" : "text-ink-muted hover:text-ink"}`;
  const name = (
    <>
      <MediaTypeIcon mediaType={library.media_type} aria-hidden className="size-4 shrink-0" />
      <span className="truncate">{library.name}</span>
    </>
  );
  return (
    <li>
      <div className="flex items-center">
        {target ? (
          <Link to="/library/$categoryId/$level" params={{ categoryId, level: target }} className={nameStyle}>{name}</Link>
        ) : (
          <span className={nameStyle}>{name}</span>
        )}
        <button
          type="button"
          onClick={onToggle}
          aria-expanded={open}
          aria-label={`${open ? t("sidebar.collapse") : t("sidebar.expand")} ${library.name}`}
          className={`rounded-md p-1.5 text-ink-muted hover:bg-raised hover:text-ink ${focusRing}`}
        >
          {open ? <ChevronDown aria-hidden className="size-3.5" /> : <ChevronRight aria-hidden className="size-3.5" />}
        </button>
      </div>
      {open && (
        <ul className="ml-4 flex flex-col gap-0.5 border-l border-border-subtle pl-1.5">
          {rows.map((row) => (
            <li key={keyOf(row)}>
              <RowLink library={library} row={row} active={isHere(row)} className={rowStyle(isHere(row))} />
            </li>
          ))}
        </ul>
      )}
    </li>
  );
}

export type LibraryRow =
  | { discover?: undefined; id: string; key: string; label: string; entity: string; mediaType: string }
  | { discover: true };

/** The levels that span a library whichever member declares them, each shown once after the works. */
const SHARED = ["person", "organisation"];

/** A library's rows: every member's works first (a section named by its kind, a repeated label by its type), then
 *  Discover, Collections, people and organisations once each. A level declared ahead of the works (Artists) leads them. */
export function libraryEntries(
  library: LibraryEntry,
  members: readonly LibraryEntry[],
  options: {
    showCollections: boolean;
    withDiscover: boolean;
    typeName: (entry: LibraryEntry) => string;
    kindLabel: (entry: LibraryEntry) => string | undefined;
  },
): LibraryRow[] {
  const all = [library, ...members];
  const rowOf = (entry: LibraryEntry, level: LibraryEntry["levels"][number], label: string): LibraryRow =>
    ({ id: String(entry.id), key: level.key, label, entity: level.entity, mediaType: entry.media_type });
  const taken = new Set<string>();
  const works: LibraryRow[] = [];
  const lead = new Set<string>();
  for (const entry of all) {
    const sections = all.filter((other) => other.media_type === entry.media_type).length > 1;
    const first = entry.levels.findIndex((level) => level.entity === "work");
    entry.levels.forEach((level, at) => {
      const leads = at < first;
      if (leads) lead.add(`${entry.id}:${level.key}`);
      else if (level.entity !== "work" && level.entity !== "work_part") return;
      const named = sections && level.entity === "work" ? (options.kindLabel(entry) ?? level.label) : level.label;
      const label = taken.has(named) ? `${named} \u00b7 ${options.typeName(entry)}` : named;
      taken.add(named);
      works.push(rowOf(entry, level, label));
    });
  }
  const firstOf = (entity: string) => {
    for (const entry of all) {
      const level = entry.levels.find((candidate) => candidate.entity === entity && !lead.has(`${entry.id}:${candidate.key}`));
      if (level) return { entry, level };
    }
    return undefined;
  };
  // Crossovers are part of Collections: that row leads to them while collections themselves are not listed. Listed, the
  // crossovers keep a row of their own until the Collections page can choose them.
  const franchise = firstOf("franchise");
  const crossovers = firstOf("collection");
  const listed = options.showCollections && franchise !== undefined;
  const collections = listed
    ? [rowOf(franchise.entry, franchise.level, franchise.level.label), ...(crossovers ? [rowOf(crossovers.entry, crossovers.level, crossovers.level.label)] : [])]
    : crossovers ? [{ ...rowOf(crossovers.entry, crossovers.level, franchise?.level.label ?? crossovers.level.label), entity: "franchise" }] : [];
  const spanning = SHARED.flatMap((entity) => {
    const found = firstOf(entity);
    return found ? [rowOf(found.entry, found.level, found.level.label)] : [];
  });
  return [...works, ...(options.withDiscover ? [{ discover: true } as LibraryRow] : []), ...collections, ...spanning];
}
