import { useContext, useEffect, useMemo, useState, type ReactNode } from "react";
import { Link, useParams, useRouterState, useSearch } from "@tanstack/react-router";

import { t } from "@/lib/i18n";
import { useLibraryKinds } from "@/lib/libraryLabel";
import { useLibraryTree } from "@/lib/resources";
import { ChipLinks } from "@/ui/ChipLinks";
import { PageHeadContext } from "@/ui/pageHead";
import { TabRow, type TabRowItem } from "@/ui/TabRow";

import { useReviewCounts } from "./navBadges";
import { activeTab, entryTab, librarySections, rememberTab, sectionAt, visibleTabs, type NavPage, type Viewer } from "./sections";
import { defaultLevelKey } from "./Sidebar";
import { useViewer } from "./useViewer";

/** A page under its title and tab row. */
export function PageFrame({ children }: { children: ReactNode }) {
  const [slot, setSlot] = useState<HTMLElement | null>(null);
  const { categoryId } = useParams({ strict: false }) as { categoryId?: string };
  const { libraryId } = useLibraryKinds(categoryId ?? "");
  const crumb = useLibraryTree().data?.find((entry) => String(entry.id) === libraryId)?.name;
  const title = useTabTitle(categoryId);
  const head = useMemo(() => ({ slot, crumb, title }), [slot, crumb, title]);
  return (
    <PageHeadContext value={head}>
      <PageTabs setSlot={setSlot} />
      <SettingsMenu categoryId={categoryId}>{children}</SettingsMenu>
    </PageHeadContext>
  );
}

/** On the page of an entry's tab, the tab's name; pages below a tab keep their own. */
function useTabTitle(categoryId: string | undefined): string | undefined {
  const viewer = useViewer();
  const location = useRouterState({ select: (state) => state.location });
  const entry = categoryId ? undefined : sectionAt(location.pathname);
  const tab = entry && activeTab(visibleTabs(entry.tabs, viewer), { path: location.pathname, search: location.search as Record<string, unknown> });
  if (!entry || !tab || tab.path !== location.pathname) return undefined;
  return tab.whole ? entry.label : tab.label;
}

/** A library's settings pages in a menu beside them, a row above them on narrow screens. */
function SettingsMenu({ categoryId, children }: { categoryId: string | undefined; children: ReactNode }) {
  const viewer = useViewer();
  const path = useRouterState({ select: (state) => state.location.pathname });
  const section = categoryId ? librarySections(categoryId).find((candidate) => activeTab(candidate.pages, { path })) : undefined;
  const pages = section?.key === "settings" ? visibleTabs(section.pages, viewer) : [];
  const page = activeTab(pages, { path });
  // The wrappers stay whatever the page, so moving in and out of settings does not remount it.
  return (
    <div className="flex min-h-0 flex-1 flex-col lg:flex-row">
      {pages.length > 1 && (
        <nav aria-label={section!.label} className="flex shrink-0 gap-1 overflow-x-auto px-6 pt-3 lg:w-56 lg:flex-col lg:overflow-y-auto lg:border-r lg:border-border-subtle lg:px-3">
          {pages.map((entry) => (
            <Link key={entry.path} to={entry.path} aria-current={entry === page ? "page" : undefined} className={`shrink-0 whitespace-nowrap rounded-lg px-3 py-1.5 text-sm ${entry === page ? "bg-active text-active-ink" : "text-ink-muted hover:text-ink"}`}>
              {entry.label}
            </Link>
          ))}
        </nav>
      )}
      <div className="flex min-h-0 min-w-0 flex-1 flex-col">{children}</div>
    </div>
  );
}

/** Above the tab row: the page's own title and actions, else the name of the tabs' place. */
function Heading({ setSlot, name }: { setSlot: (slot: HTMLElement | null) => void; name: string }) {
  const { crumb } = useContext(PageHeadContext);
  return (
    <div className="shrink-0 px-6 pt-4 pb-1">
      <div ref={setSlot} className="peer empty:hidden" />
      {/* Hidden from readers: a page without a shown title has its own hidden one. */}
      <p aria-hidden className="hidden text-[1.375rem] leading-tight font-bold tracking-tight peer-empty:block">
        {crumb && <span className="font-medium text-ink-muted">{crumb} / </span>}
        {name}
      </p>
    </div>
  );
}

/** The one tab row of a page: a library's tabs on its pages, else the tabs of the sidebar entry it belongs to. A title,
 *  a person and Discover's own library pages belong to neither, and Settings lists its pages in the sidebar. */
function PageTabs({ setSlot }: { setSlot: (slot: HTMLElement | null) => void }) {
  const viewer = useViewer();
  const { categoryId } = useParams({ strict: false }) as { categoryId?: string };
  return categoryId ? <LibraryPageTabs categoryId={categoryId} viewer={viewer} setSlot={setSlot} /> : <EntryTabs viewer={viewer} setSlot={setSlot} />;
}

function useRemember(key: string | undefined, tab: NavPage | undefined) {
  useEffect(() => {
    if (key && tab) rememberTab(key, tab);
  }, [key, tab]);
}

function EntryTabs({ viewer, setSlot }: { viewer: Viewer; setSlot: (slot: HTMLElement | null) => void }) {
  const { title } = useContext(PageHeadContext);
  const location = useRouterState({ select: (state) => state.location });
  const entry = sectionAt(location.pathname);
  const tabs = entry ? visibleTabs(entry.tabs, viewer) : [];
  const active = activeTab(tabs, { path: location.pathname, search: location.search as Record<string, unknown> });
  useRemember(entry?.key, active);
  if (!entry || !active || tabs.length < 2) return null;
  const items = tabs.map((tab) => ({ key: tab.label, label: tab.label, to: tab.path, search: tab.search, active: tab === active }));
  return (
    <>
      <Heading setSlot={setSlot} name={title ?? entry.label} />
      {entry.key === "review" || entry.key === "files" ? <ReviewTabs viewer={viewer} label={entry.label} items={items} /> : <TabRow label={entry.label} items={items} />}
    </>
  );
}

function ReviewTabs({ viewer, label, items }: { viewer: Viewer; label: string; items: TabRowItem[] }) {
  const { category_id: categoryId } = useSearch({ strict: false }) as { category_id?: string | number };
  const { byPath } = useReviewCounts(viewer, categoryId);
  return <TabRow label={label} items={items.map((item) => ({ ...item, badge: byPath[item.to] ?? byPath[item.to.replace(/^\/files\//, "/review/")] }))} />;
}

function LibraryPageTabs({ categoryId, viewer, setSlot }: { categoryId: string; viewer: Viewer; setSlot: (slot: HTMLElement | null) => void }) {
  const path = useRouterState({ select: (state) => state.location.pathname });
  const { level } = useParams({ strict: false }) as { level?: string };
  const { libraryId: head, kinds } = useLibraryKinds(categoryId);
  const library = useLibraryTree().data?.find((entry) => String(entry.id) === head);

  const section = librarySections(categoryId).find((candidate) => activeTab(candidate.pages, { path }));
  const pages = section ? visibleTabs(section.pages, viewer) : [];
  const page = activeTab(pages, { path });
  const own = librarySections(head ?? categoryId).find((candidate) => candidate.key === section?.key)?.pages ?? [];
  useRemember(section && `library:${head}:${section.key}`, page && own.find((entry) => entry.label === page.label));

  if (!head || !library || (!level && !section)) return null;

  const browse = defaultLevelKey(library);
  const items: TabRowItem[] = browse
    ? [{ key: "browse", label: t("libraryTabs.browse"), to: `/library/${head}/${browse}`, active: !section }]
    : [];
  for (const candidate of librarySections(head)) {
    const target = entryTab(`library:${head}:${candidate.key}`, candidate.pages, viewer);
    if (!target) continue;
    items.push({
      key: candidate.key,
      label: candidate.label,
      to: target.path,
      active: candidate.key === section?.key,
      badge: candidate.key === "wanted" ? library.wanted : candidate.key === "watched" ? library.watched : undefined,
    });
  }
  // The same page of each member, for a tab of a mixed library.
  const members = page && kinds.length > 1
    ? kinds.map((kind) => ({
        key: kind.categoryId,
        label: kind.label,
        to: page.path.replace(/^\/library\/[^/]+/, `/library/${kind.categoryId}`),
        active: kind.categoryId === categoryId,
      }))
    : [];

  return (
    <>
      <Heading setSlot={setSlot} name={section?.label ?? t("libraryTabs.browse")} />
      <TabRow label={library.name} items={items} />
      {((pages.length > 1 && section!.key !== "settings") || members.length > 0) && (
        <div className="flex flex-wrap items-center gap-x-4 gap-y-1 px-6 pt-3">
          {pages.length > 1 && section!.key !== "settings" && (
            <ChipLinks label={section!.label} items={pages.map((entry) => ({ key: entry.path, label: entry.label, to: entry.path, active: entry === page }))} />
          )}
          {members.length > 0 && <ChipLinks label={t("libraryTabs.members")} items={members} />}
        </div>
      )}
    </>
  );
}
