import * as DropdownMenu from "@radix-ui/react-dropdown-menu";
import { useQuery } from "@tanstack/react-query";
import { Link, useNavigate, useRouterState } from "@tanstack/react-router";
import {
  ArrowLeft, Ban, Captions, Clapperboard, Compass, Database, FileCog, Gauge, HardDrive, Library, ListPlus, Network, Palette, Play, Plug, Scale, Search, Settings, ShieldBan, Tags, Users, Workflow,
  type LucideIcon, GraduationCap, Languages } from "lucide-react";
import { useState } from "react";

import { api, ok } from "@/api/client";
import { t } from "@/lib/i18n";
import { useLibraryTree } from "@/lib/resources";
import { useSetMyTier } from "@/lib/useTier";

import { matches } from "./CommandPalette";
import { lastOutside } from "./lastOutside";
import { activeTab, SETTINGS_MENU, visibleSettings, type Viewer } from "./sections";
import { useSettingHits } from "./settingsSearch";
import { focusRing, rowStyle } from "./sidebarStyle";
import { useDebouncedValue } from "./useDebouncedValue";
import { TierChoice } from "./UserMenu";

const ICONS: Readonly<Record<string, LucideIcon>> = {
  "/settings/libraries": Library,
  "/settings/quality": Gauge,
  "/settings/metadata": Clapperboard,
  "/settings/alias-lists": Languages,
  "/settings/block-lists": Ban,
  "/settings/learned": GraduationCap,
  "/settings/subtitles": Captions,
  "/settings/tags": Tags,
  "/settings/searching": Search,
  "/settings/discover": Compass,
  "/settings/rules": Scale,
  "/settings/import-lists": ListPlus,
  "/settings/blocklists": ShieldBan,
  "/settings/player": Play,
  "/settings/transcoding": Workflow,
  "/settings/cache": HardDrive,
  "/settings/disk": FileCog,
  "/settings/general": Settings,
  "/settings/appearance": Palette,
  "/settings/users": Users,
  "/settings/network": Network,
  "/settings/providers": Plug,
  "/settings/database": Database,
};

const TIER_WORD = { normal: t("settings.normal"), advanced: t("priority.advanced"), expert: t("qualityProfileEditor.expert") } as const;

/** The sidebar inside Settings: the way back, a search over pages and single settings, and the menu. */
export function SettingsSidebar({ viewer }: { viewer: Viewer }) {
  const path = useRouterState({ select: (state) => state.location.pathname });
  const [query, setQuery] = useState("");
  const back = lastOutside();
  const groups = visibleSettings(viewer);
  const pages = groups.flatMap((group) => group.pages);
  const active = activeTab(pages, { path });
  const hidden = SETTINGS_MENU.flatMap((group) => group.pages).length > pages.length;

  return (
    <>
      <Link to={back.path as never} search={back.search as never} className={`mx-2 mt-3 flex items-center gap-2.5 rounded-md px-2 py-1.5 text-sm text-ink hover:bg-raised ${focusRing}`}>
        <ArrowLeft aria-hidden className="size-4 shrink-0" />
        {t("sidebar.backToSolarr")}
      </Link>
      <input
        type="search"
        value={query}
        onChange={(event) => setQuery(event.target.value)}
        onKeyDown={(event) => event.key === "Escape" && setQuery("")}
        aria-label={t("sidebar.searchSettings")}
        placeholder={t("sidebar.searchSettings")}
        className={`mx-3 mt-2 rounded-md border border-border-subtle bg-canvas px-2.5 py-1.5 text-sm placeholder:text-ink-muted ${focusRing}`}
      />
      {query.trim().length >= 2 ? (
        <SettingsResults query={query.trim()} viewer={viewer} onChoose={() => setQuery("")} />
      ) : (
        <>
          {groups.map((group) => (
            <div key={group.key} className="px-2">
              <h2 className="px-2 pt-4 pb-1 text-xs text-ink-muted">{group.label}</h2>
              <ul className="flex flex-col gap-0.5">
                {group.pages.map((entry) => {
                  const Icon = ICONS[entry.path] ?? Settings;
                  return (
                    <li key={entry.path}>
                      <Link to={entry.path as never} aria-current={entry === active ? "page" : undefined} className={rowStyle(entry === active)}>
                        <Icon aria-hidden className="size-4 shrink-0" />
                        <span className="truncate">{entry.label}</span>
                      </Link>
                    </li>
                  );
                })}
              </ul>
            </div>
          ))}
          {hidden && <HiddenByLevel />}
        </>
      )}
    </>
  );
}

function HiddenByLevel() {
  const me = useQuery({ queryKey: ["me"], queryFn: () => ok(api.GET("/me")) });
  if (!me.data) return null;
  const { tier, tier_max: tierMax } = me.data;
  if (tier === "expert") return null;
  return (
    <div className="px-4 py-4 text-xs text-ink-muted">
      <p>{t("sidebar.hiddenByLevel", { level: TIER_WORD[tier] })}</p>
      {tierMax !== tier && (
        <DropdownMenu.Root>
          <DropdownMenu.Trigger className={`mt-1 rounded text-accent hover:underline ${focusRing}`}>{t("sidebar.changeLevel")}</DropdownMenu.Trigger>
          <DropdownMenu.Portal>
            <DropdownMenu.Content align="start" sideOffset={4} className="z-50 min-w-40 rounded-md border border-border-subtle bg-surface p-1 text-sm shadow-lg">
              <TierChoice tier={tier} tierMax={tierMax} />
            </DropdownMenu.Content>
          </DropdownMenu.Portal>
        </DropdownMenu.Root>
      )}
    </div>
  );
}

function SettingsResults({ query, viewer, onChoose }: { query: string; viewer: Viewer; onChoose: () => void }) {
  const navigate = useNavigate();
  const raise = useSetMyTier();
  const debounced = useDebouncedValue(query, 150);
  const libraries = useLibraryTree().data ?? [];
  const hits = useSettingHits(
    true,
    viewer.tier,
    libraries.flatMap((library) => [library, ...(library.members ?? [])]).map((library) => ({ id: library.id, name: library.name })),
  );
  const open = (to: string, search: Readonly<Record<string, string>> = {}) => {
    onChoose();
    void navigate({ to: to as never, search: search as never });
  };
  const results = [
    ...visibleSettings(viewer).flatMap((group) =>
      group.pages
        .filter((entry) => matches({ label: entry.label, hint: group.label }, debounced))
        .map((entry) => ({ id: entry.path, label: entry.label, hint: group.label as string | undefined, run: () => open(entry.path) })),
    ),
    ...hits.filter((hit) => matches(hit, debounced)).map((hit) => ({
      id: hit.id,
      label: hit.label,
      hint: hit.hint,
      run: () => {
        if (hit.raiseTo) raise.mutate(hit.raiseTo);
        open(hit.path, hit.search);
      },
    })),
  ];
  if (results.length === 0) return <p className="px-4 py-4 text-xs text-ink-muted">{t("palette.empty")}</p>;
  return (
    <ul className="flex flex-col gap-0.5 px-2 py-3">
      {results.map((result) => (
        <li key={result.id}>
          <button type="button" onClick={result.run} className={`flex w-full flex-col rounded-md px-2 py-1.5 text-left text-sm hover:bg-raised ${focusRing}`}>
            <span className="max-w-full truncate text-ink">{result.label}</span>
            {result.hint && <span className="max-w-full truncate text-xs text-ink-muted">{result.hint}</span>}
          </button>
        </li>
      ))}
    </ul>
  );
}
