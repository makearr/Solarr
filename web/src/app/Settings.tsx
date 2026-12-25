import { underBase } from "@/lib/base";
import { Link } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowDown, ArrowUp } from "lucide-react";

import { api, ok } from "@/api/client";
import { t, type MessageKey } from "@/lib/i18n";
import type { components } from "@/api/schema";

import { Blocklist } from "./Blocklist";
import { Tags } from "./Tags";
import { Categories } from "./Categories";
import { DiscoverSettings } from "./DiscoverSettings";
import { MetadataSettings } from "./MetadataSettings";
import { Network } from "./Network";
import { Streaming } from "./Streaming";
import { Priority } from "./Priority";
import { Searching } from "./Searching";
import { UnwantedFiles } from "./UnwantedFiles";
import { PageHeader } from "@/ui/PageHeader";
import { useDensity } from "@/lib/density";
import { ADMINISTRATOR_WIDGETS, useDashboardWidgets, useFooterItems, useShowCalendar, useShowFooter, useShowThumbnails, type FooterItem } from "@/lib/interfacePreferences";
import { useIsAdministrator } from "@/lib/useAdministrator";
import { isTierVisible, useTier, type Tier } from "@/lib/useTier";

import { SubTabs } from "@/ui/SubTabs";

import { Card } from "./SettingsCard";
import { RunNowButton } from "./RunNowButton";
import { Failed, ReadFailed } from "@/ui/Failed";

/** Settings -> General, split apart on the 2026-09-19 review: Libraries, Blocklists, Network,
 *  Metadata. Quality profiles, indexers and download clients live where they are configured. */
function SettingsPage({
  title,
  requiredTier = "normal",
  children,
}: {
  title: string;
  requiredTier?: Tier;
  children: React.ReactNode;
}) {
  const tier = useTier();
  // Reached by a link or an old bookmark: say why it is empty rather than show a bare title (2026-09-28).
  const hidden = !isTierVisible(tier, requiredTier);
  return (
    <div className="h-full overflow-y-auto">
      <div className="mx-auto flex max-w-5xl flex-col gap-6 p-6">
        <PageHeader title={title} />
        {hidden ? (
          <p className="text-sm text-ink-muted">
            {t("settings.tierGate", { tier: requiredTier === "expert" ? t("qualityProfileEditor.expert") : t("priority.advanced") })}
          </p>
        ) : (
          children
        )}
      </div>
    </div>
  );
}

type SolarrMode = NonNullable<components["schemas"]["GeneralSettings"]["solarr_mode"]>;

const SOLARR_MODES: readonly { value: SolarrMode; label: string; help: string }[] = [
  { value: "normal", label: t("settings.normal"), help: t("settings.everythingSolarrIsSetUp") },
  { value: "read_only", label: t("settings.readOnlyLibraries"), help: t("settings.nothingIsWrittenIntoA") },
  { value: "pause_downloads", label: t("settings.pauseDownloads"), help: t("settings.nothingIsSentToA") },
  { value: "observe", label: t("settings.observeOnly"), help: t("settings.librariesAreReadOnlyNo") },
  { value: "arr_companion", label: t("settings.arrCompanion"), help: t("settings.observeOnlyAndTheMonitoringOf") },
];

/** Switches that belong to no one page. */
type GeneralNumberField = "follow_sweep_budget" | "activity_keep_days" | "media_server_push_debounce_seconds" | "media_server_played_percent";

const GENERAL_NUMBERS: { field: GeneralNumberField; label: MessageKey; help: MessageKey; max: number }[] = [
  { field: "follow_sweep_budget", label: "settings.followBudget", help: "settings.followBudgetHelp", max: 10000 },
  { field: "activity_keep_days", label: "settings.activityKeep", help: "settings.activityKeepHelp", max: 3650 },
  { field: "media_server_push_debounce_seconds", label: "settings.pushWait", help: "settings.pushWaitHelp", max: 3600 },
  { field: "media_server_played_percent", label: "settings.playedShare", help: "settings.playedShareHelp", max: 100 },
];

export function GeneralSettings() {
  const queryClient = useQueryClient();
  const general = useQuery({ queryKey: ["general-settings"], queryFn: () => ok(api.GET("/settings/general")) });
  const change = useMutation({
    mutationFn: (body: components["schemas"]["GeneralSettings"]) => ok(api.PATCH("/settings/general", { body })),
    onSuccess: (data) => {
      queryClient.setQueryData(["general-settings"], data);
      void queryClient.invalidateQueries({ queryKey: ["video-hashing"] });
      void queryClient.invalidateQueries({ queryKey: ["discover-settings"] });
    },
  });
  const generate = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (path: "/settings/general/video-previews/generate" | "/settings/general/video-hashes/generate") => ok(api.POST(path)),
  });
  const retryUnreadable = useMutation({
    mutationFn: () => ok(api.POST("/settings/general/unreadable-files/retry")),
    meta: { handlesErrors: true },
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["system-health"] }),
  });
  return (
    <SettingsPage title={t("settings.general")}>
      {general.isError && !general.data && <ReadFailed error={general.error} />}
      <Card title={t("settings.mode")} help={t("settings.howMuchOfTheOutsideWorld")}>
        <fieldset className="flex flex-col gap-2" disabled={!general.data || change.isPending}>
          <legend className="sr-only">{t("settings.solarrMode")}</legend>
          {SOLARR_MODES.map((choice) => (
            <label key={choice.value} className="flex items-start gap-2 text-sm">
              <input
                type="radio"
                name="solarr-mode"
                className="mt-1"
                checked={(general.data?.solarr_mode ?? "normal") === choice.value}
                onChange={() => change.mutate({ solarr_mode: choice.value })}
              />
              <span>
                {choice.label}
                <span className="block text-xs text-ink-muted">{choice.help}</span>
              </span>
            </label>
          ))}
        </fieldset>
      </Card>
      <Card title={t("settings.assistant")} help={t("settings.assistantHelp")}>
        <a href={underBase("/setup")} className="inline-block rounded-md border border-border-subtle px-3 py-1.5 text-sm text-ink hover:border-accent">
          {t("settings.assistantRun")}
        </a>
      </Card>
      <Card title={t("discover.title")} help={t("settings.recommendationsHelp")}>
        <div className="flex items-center justify-between gap-3">
        <label className="flex items-center gap-2 text-sm">
          <input
            type="checkbox"
            disabled={!general.data || change.isPending}
            checked={general.data?.recommendations ?? false}
            onChange={(event) => change.mutate({ recommendations: event.target.checked })}
          />
          {t("settings.recommendations")}
        </label>
        <RunNowButton keys={["discover_refresh"]} />
        </div>
      </Card>
      <Card title={t("settings.interface")} help={t("settings.interfaceHelp")}>
        <div className="flex items-start justify-between gap-3">
        <label className="flex items-start gap-2 text-sm">
          <input
            type="checkbox"
            className="mt-1"
            disabled={!general.data || change.isPending}
            checked={general.data?.show_collections ?? false}
            onChange={(event) => change.mutate({ show_collections: event.target.checked })}
          />
          <span>
            {t("settings.showCollections")}
            <span className="block text-xs text-ink-muted">{t("settings.showCollectionsHelp")}</span>
          </span>
        </label>
        <RunNowButton keys={["music_collections", "movie_universes", "tv_franchises", "franchise_link"]} label={t("settings.matchCollections")} />
        </div>
      </Card>
      <Card title={t("settings.fileChecks")} help={t("settings.fileChecksHelp")}>
        <div className="flex items-start justify-between gap-3">
        <label className="flex items-start gap-2 text-sm">
          <input
            type="checkbox"
            className="mt-1"
            disabled={!general.data || change.isPending}
            checked={general.data?.verify_files ?? false}
            onChange={(event) => change.mutate({ verify_files: event.target.checked })}
          />
          <span>
            {t("settings.verifyFiles")}
            <span className="block text-xs text-ink-muted">{t("settings.verifyFilesHelp")}</span>
          </span>
        </label>
        <RunNowButton keys={["probe"]} />
        </div>
      </Card>
      <Card title={t("settings.backgroundWork")} help={t("settings.switchesForWorkSolarrDoes")}>
        <p className="text-sm text-ink-muted">
          {t("searching.movedHere")} <Link to="/settings/searching" className="text-accent hover:underline">{t("searching.link")}</Link>
        </p>
        <div className="flex items-start justify-between gap-3">
        <label className="flex items-start gap-2 text-sm" title={general.data?.video_previews === true ? t("settings.hashFree") : undefined}>
          <input
            type="checkbox"
            className="mt-1"
            disabled={!general.data || change.isPending}
            checked={general.data?.video_hashing === true || general.data?.video_previews === true}
            onChange={(event) => change.mutate({ video_hashing: event.target.checked })}
          />
          <span>
            {t("settings.hashVideos")}
            <span className="block text-xs text-ink-muted">{t("settings.hashVideosHelp")} {general.data?.video_previews === true ? t("settings.hashStaysOn") : ""}</span>
          </span>
        </label>
        <GenerateButton label={t("settings.generateMissingHashes")} busy={generate.isPending} onClick={() => generate.mutate("/settings/general/video-hashes/generate")} />
        </div>
        <div className="flex items-start justify-between gap-3">
        <label className="flex items-start gap-2 text-sm">
          <input
            type="checkbox"
            className="mt-1"
            disabled={!general.data || change.isPending}
            checked={general.data?.video_previews ?? false}
            onChange={(event) => change.mutate({ video_previews: event.target.checked })}
          />
          <span>
            {t("settings.videoPreviews")}
            <span className="block text-xs text-ink-muted">{t("settings.keepsASingleFrameUp")}</span>
          </span>
        </label>
        <GenerateButton label={t("settings.generateMissingPreviews")} busy={generate.isPending} onClick={() => generate.mutate("/settings/general/video-previews/generate")} />
        </div>
        {GENERAL_NUMBERS.map(({ field, label, help, max }) => (
          <label key={field} className="flex items-start justify-between gap-3 text-sm">
            <span>
              {t(label)}
              <span className="block text-xs text-ink-muted">{t(help)}</span>
            </span>
            <input
              type="number"
              min={0}
              max={max}
              aria-label={t(label)}
              className="w-24 rounded-md border border-border-subtle bg-surface px-2 py-1"
              disabled={!general.data || change.isPending}
              key={`${field}-${general.data?.[field] ?? ""}`}
              defaultValue={general.data?.[field]}
              onBlur={(event) => {
                const value = Number(event.target.value);
                if (event.target.value !== "" && Number.isInteger(value) && value !== general.data?.[field]) change.mutate({ [field]: value });
              }}
            />
          </label>
        ))}
        <div className="flex items-start justify-between gap-3">
          <span className="text-sm">
            {t("settings.unreadable.title")}
            <span className="block text-xs text-ink-muted">{t("settings.unreadable.help")}</span>
          </span>
          <GenerateButton label={t("settings.unreadable.button")} busy={retryUnreadable.isPending} onClick={() => retryUnreadable.mutate()} />
        </div>
        {retryUnreadable.isSuccess && <p className="text-sm text-ok">{t("settings.unreadable.started", { count: retryUnreadable.data.count })}</p>}
        {retryUnreadable.isError && <Failed error={retryUnreadable.error} className="text-sm text-danger">{t("settings.unreadable.refused")}</Failed>}
        {generate.isError && <Failed error={generate.error} className="text-sm text-danger">{t("settings.unreadable.refused")}</Failed>}
        {generate.isSuccess && <p className="text-sm text-ok">{t("settings.startedInTheBackground")}</p>}
      </Card>
      <InstanceCard />
    </SettingsPage>
  );
}

/** The name worker nodes and other instances show for this one. */
function InstanceCard() {
  const queryClient = useQueryClient();
  const instance = useQuery({ queryKey: ["system-instance"], queryFn: () => ok(api.GET("/system/instance")) });
  const rename = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (name: string) => ok(api.PATCH("/system/instance", { body: { name } })),
    onSuccess: (data) => queryClient.setQueryData(["system-instance"], data),
  });
  const readOnly = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (accept: boolean) => ok(api.PATCH("/system/instance", { body: { accept_changes: accept } })),
    onSuccess: (data) => queryClient.setQueryData(["system-instance"], data),
  });
  const data = instance.data;
  const chosen = data && data.name !== data.default_name ? data.name : "";
  return (
    <Card title={t("settings.instance.title")} help={t("settings.instance.help")}>
      <label className="flex flex-col gap-1 text-xs text-ink-muted">
        {t("settings.instance.name")}
        <input
          className="max-w-xs rounded-md border border-border-subtle bg-surface px-2 py-1 text-sm text-ink"
          maxLength={80}
          disabled={!data || rename.isPending}
          key={chosen}
          defaultValue={chosen}
          placeholder={data?.default_name}
          onBlur={(event) => {
            if (event.target.value.trim() !== chosen) rename.mutate(event.target.value);
          }}
        />
      </label>
      {rename.isError && <Failed error={rename.error} className="text-sm text-danger">{t("common.saveFailed")}</Failed>}
      <label className="flex items-start gap-2 text-sm">
        <input
          type="checkbox" disabled={!data || readOnly.isPending} checked={data ? !data.accept_changes : false}
          onChange={(event) => readOnly.mutate(!event.target.checked)}
        />
        <span>
          {t("settings.instance.readOnly")}
          <span className="block text-xs text-ink-muted">{t("settings.instance.readOnlyHelp")}</span>
        </span>
      </label>
      {readOnly.isError && <Failed error={readOnly.error} className="text-sm text-danger">{t("common.saveFailed")}</Failed>}
    </Card>
  );
}

/** Every library, and how new content is prioritised across them. */
export function LibrariesSettings() {
  return (
    <SettingsPage title={t("mediaServers.librariesTitle")}>
      <SubTabs
        tabs={[
          { key: "libraries", label: t("mediaServers.librariesTitle"), content: <Categories /> },
          { key: "priority", label: t("transcode.priority"), content: <Priority /> },
        ]}
      />
    </SettingsPage>
  );
}

/** What is never imported or grabbed: file patterns and blocked content, and failed releases. */
export function BlocklistsSettings() {
  const tier = useTier();
  return (
    <SettingsPage title={t("settings.blocklists")}>
      <UnwantedFiles />
      {/* Failed releases stay advanced (answered 2026-09-24): empty until acquisition runs. */}
      {isTierVisible(tier, "advanced") && <Blocklist />}
    </SettingsPage>
  );
}

export function TagsSettings() {
  return (
    <SettingsPage title={t("settings.tags")}>
      <Tags />
    </SettingsPage>
  );
}

export function NetworkSettings() {
  return (
    <SettingsPage title={t("systemStatistics.tab.network")} requiredTier="advanced">
      <Network />
    </SettingsPage>
  );
}

export function PlayerSettings() {
  return (
    <SettingsPage title={t("player.label")} requiredTier="normal">
      <Streaming />
    </SettingsPage>
  );
}

export function DiscoverSettingsPage() {
  return (
    <SettingsPage title={t("discover.page")} requiredTier="normal">
      <DiscoverSettings />
    </SettingsPage>
  );
}

export function SearchingSettingsPage() {
  return (
    <SettingsPage title={t("palette.searching")} requiredTier="normal">
      <Searching />
    </SettingsPage>
  );
}

export function MetadataSettingsPage() {
  return (
    <SettingsPage title={t("mediaServers.useMetadata")} requiredTier="normal">
      <MetadataSettings />
    </SettingsPage>
  );
}

/** The caller's own interface: what the frame around every page shows. */
export function WebUISettings() {
  const [showCalendar, setShowCalendar] = useShowCalendar();
  const [showFooter, setShowFooter] = useShowFooter();
  const [showThumbnails, setShowThumbnails] = useShowThumbnails();
  const [density, setDensity] = useDensity();
  return (
    <SettingsPage title={t("settings.webUi")}>
      <Card title={t("settings.layout")} help={t("settings.yourOwnViewOnly")}>
        <label className="flex items-center gap-2 text-sm">
          <input type="checkbox" checked={showCalendar} onChange={(event) => setShowCalendar(event.target.checked)} />
          {t("settings.showCalendarInThe")}
        </label>
        <label className="flex items-center gap-2 text-sm">
          <input type="checkbox" checked={showFooter} onChange={(event) => setShowFooter(event.target.checked)} />
          {t("settings.showTheStatusBar")}
        </label>
        <label className="flex items-center gap-2 text-sm">
          <input type="checkbox" checked={showThumbnails} onChange={(event) => setShowThumbnails(event.target.checked)} />
          {t("settings.showThumbnailsOfVideos")}
        </label>
      </Card>
      <Card title={t("density.title")} help={t("density.help")}>
        <fieldset className="flex flex-col gap-2">
          <legend className="sr-only">{t("density.title")}</legend>
          {(["comfortable", "compact"] as const).map((choice) => (
            <label key={choice} className="flex items-center gap-2 text-sm">
              <input type="radio" name="density" checked={density === choice} onChange={() => setDensity(choice)} />
              {t(`density.${choice}`)}
            </label>
          ))}
        </fieldset>
      </Card>
      <DashboardWidgets />
      {showFooter && <FooterItems />}
    </SettingsPage>
  );
}

/** The dashboard's sections: each on or off, in the order they run top to bottom. */
function DashboardWidgets() {
  const [entries, setEntries] = useDashboardWidgets();
  const administrator = useIsAdministrator();
  const items = entries.filter((entry) => administrator || !ADMINISTRATOR_WIDGETS.has(entry.widget));
  const swap = (at: number, to: number) => {
    const first = entries.indexOf(items[at]!);
    const second = entries.indexOf(items[to]!);
    const next = [...entries];
    [next[first], next[second]] = [next[second]!, next[first]!];
    setEntries(next);
  };
  return (
    <Card title={t("dashboard.widgets")} help={t("dashboard.widgetsHelp")}>
      <ul className="flex max-w-md flex-col">
        {items.map((entry, at) => (
          <li key={entry.widget} className="flex items-center gap-2 border-b border-border-subtle py-1 text-sm last:border-0">
            <label className="flex flex-1 items-center gap-2">
              <input
                type="checkbox"
                checked={entry.shown}
                onChange={(event) => setEntries(entries.map((other) => (other.widget === entry.widget ? { ...other, shown: event.target.checked } : other)))}
              />
              {t(`dashboard.widget.${entry.widget}`)}
            </label>
            <button type="button" aria-label={t("settings.moveUp", { value: t(`dashboard.widget.${entry.widget}`) })} disabled={at === 0} onClick={() => swap(at, at - 1)} className="rounded p-1 text-ink-muted hover:text-ink disabled:opacity-30">
              <ArrowUp aria-hidden className="size-3.5" />
            </button>
            <button type="button" aria-label={t("settings.moveDown", { value: t(`dashboard.widget.${entry.widget}`) })} disabled={at === items.length - 1} onClick={() => swap(at, at + 1)} className="rounded p-1 text-ink-muted hover:text-ink disabled:opacity-30">
              <ArrowDown aria-hidden className="size-3.5" />
            </button>
          </li>
        ))}
      </ul>
    </Card>
  );
}

const FOOTER_LABELS: Record<FooterItem, string> = {
  transcode: t("settings.conversions"),
  events: t("settings.whatJustHappenedNotifications"),
  work: t("statusBar.workRunningNow"),
  queue: t("statusBar.downloadQueue"),
  ip: t("settings.publicIpAddress"),
  time: t("about.serverTime"),
  version: t("about.version"),
};

/** The status bar's items: each on or off, in the order they run left to right. */
function FooterItems() {
  const [items, setItems] = useFooterItems();
  const swap = (at: number, to: number) => {
    const next = [...items];
    [next[at], next[to]] = [next[to]!, next[at]!];
    setItems(next);
  };
  return (
    <Card title={t("settings.statusBar")} help={t("settings.whichItemsTheBarAlong")}>
      <ul className="flex max-w-md flex-col">
        {items.map((entry, at) => (
          <li key={entry.item} className="flex items-center gap-2 border-b border-border-subtle py-1 text-sm last:border-0">
            <label className="flex flex-1 items-center gap-2">
              <input
                type="checkbox"
                checked={entry.shown}
                onChange={(event) => setItems(items.map((other) => (other.item === entry.item ? { ...other, shown: event.target.checked } : other)))}
              />
              {FOOTER_LABELS[entry.item]}
            </label>
            <button type="button" aria-label={t("settings.moveLeft", { value: FOOTER_LABELS[entry.item] })} disabled={at === 0} onClick={() => swap(at, at - 1)} className="rounded p-1 text-ink-muted hover:text-ink disabled:opacity-30">
              <ArrowUp aria-hidden className="size-3.5" />
            </button>
            <button type="button" aria-label={t("settings.moveRight", { value: FOOTER_LABELS[entry.item] })} disabled={at === items.length - 1} onClick={() => swap(at, at + 1)} className="rounded p-1 text-ink-muted hover:text-ink disabled:opacity-30">
              <ArrowDown aria-hidden className="size-3.5" />
            </button>
          </li>
        ))}
      </ul>
    </Card>
  );
}

function GenerateButton({ label, busy, onClick }: { label: string; busy: boolean; onClick: () => void }) {
  return (
    <button type="button" disabled={busy} onClick={onClick} className="shrink-0 rounded-md border border-border-subtle px-3 py-1 text-xs hover:bg-surface disabled:opacity-50">
      {label}
    </button>
  );
}
