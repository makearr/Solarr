import { useEffect } from "react";
import { useParams, useRouterState, useSearch } from "@tanstack/react-router";

import { t } from "@/lib/i18n";
import { useLibraryKinds } from "@/lib/libraryLabel";
import { useLibraryTree } from "@/lib/resources";
import { ChipLinks } from "@/ui/ChipLinks";
import { TabRow, type TabRowItem } from "@/ui/TabRow";

import { useReviewCounts } from "./navBadges";
import { activeTab, entryTab, librarySections, rememberTab, sectionAt, visibleTabs, type NavPage, type Viewer } from "./sections";
import { defaultLevelKey } from "./Sidebar";
import { useViewer } from "./useViewer";

/** The one tab row of a page: a library's tabs on its pages, else the tabs of the sidebar entry it belongs to. A title,
 *  a person and Discover's own library pages belong to neither, and Settings lists its pages in the sidebar. */
export function PageTabs() {
  const viewer = useViewer();
  const { categoryId } = useParams({ strict: false }) as { categoryId?: string };
  return categoryId ? <LibraryPageTabs categoryId={categoryId} viewer={viewer} /> : <EntryTabs viewer={viewer} />;
}

function useRemember(key: string | undefined, tab: NavPage | undefined) {
  useEffect(() => {
    if (key && tab) rememberTab(key, tab);
  }, [key, tab]);
}

function EntryTabs({ viewer }: { viewer: Viewer }) {
  const location = useRouterState({ select: (state) => state.location });
  const entry = sectionAt(location.pathname);
  const tabs = entry ? visibleTabs(entry.tabs, viewer) : [];
  const active = activeTab(tabs, { path: location.pathname, search: location.search as Record<string, unknown> });
  useRemember(entry?.key, active);
  if (!entry || !active || tabs.length < 2) return null;
  const items = tabs.map((tab) => ({ key: tab.label, label: tab.label, to: tab.path, search: tab.search, active: tab === active }));
  if (entry.key === "review") return <ReviewTabs viewer={viewer} label={entry.label} items={items} />;
  return <TabRow label={entry.label} items={items} />;
}

function ReviewTabs({ viewer, label, items }: { viewer: Viewer; label: string; items: TabRowItem[] }) {
  const { category_id: categoryId } = useSearch({ strict: false }) as { category_id?: string | number };
  const { byPath } = useReviewCounts(viewer, categoryId);
  return <TabRow label={label} items={items.map((item) => ({ ...item, badge: byPath[item.to] }))} />;
}

function LibraryPageTabs({ categoryId, viewer }: { categoryId: string; viewer: Viewer }) {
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
      <TabRow label={library.name} lead={library.name} items={items} />
      {(pages.length > 1 || members.length > 0) && (
        <div className="flex flex-wrap items-center gap-x-4 gap-y-1 px-6 pt-3">
          {pages.length > 1 && (
            <ChipLinks label={section!.label} items={pages.map((entry) => ({ key: entry.path, label: entry.label, to: entry.path, active: entry === page }))} />
          )}
          {members.length > 0 && <ChipLinks label={t("libraryTabs.members")} items={members} />}
        </div>
      )}
    </>
  );
}
