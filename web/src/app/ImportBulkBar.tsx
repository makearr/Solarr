import { useState } from "react";
import { useMutation } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import { useLibraryLabel } from "@/lib/libraryLabel";
import { useCategories } from "@/lib/resources";
import { Button } from "@/ui/Button";
import { Dialog } from "@/ui/Dialog";
import { Failed } from "@/ui/Failed";
import { inputStyle } from "@/ui/form";

import { IdentifyAs, type IdentityChoice, queryFromPath } from "./IdentifyAs";

type ImportUnit = components["schemas"]["ImportUnit"];
type Commit = components["schemas"]["ImportCommitHeldRequest"];

/** Which held units are chosen: every one except those unticked, or only those ticked. */
export type UnitSelection = { all: boolean; ids: ReadonlySet<number> };

export const NOTHING_SELECTED: UnitSelection = { all: false, ids: new Set() };

export function isSelected(selection: UnitSelection, id: number): boolean {
  return selection.all !== selection.ids.has(id);
}

export function toggleSelected(selection: UnitSelection, id: number): UnitSelection {
  const ids = new Set(selection.ids);
  if (!ids.delete(id)) ids.add(id);
  return { all: selection.all, ids };
}

const SOURCES = ["remux", "bluray", "webdl", "webrip", "hdtv", "dvd", "cd", "vinyl", "web"] as const;

/** Corrects many held units at once and imports them: library, quality, monitoring and, when they are one thing, what they are. */
export function ImportBulkBar({ sessionId, selection, onSelection, held, sessionCategoryId, onQueued, monitor, onMonitor, rowMonitors }: {
  sessionId: number;
  selection: UnitSelection;
  onSelection: (selection: UnitSelection) => void;
  /** The held units shown so far. */
  held: ImportUnit[];
  sessionCategoryId: number | null;
  onQueued: () => void;
  /** What every row is monitored for unless it was set on its own; choosing it here fills the rows. */
  monitor: string;
  onMonitor: (monitor: string) => void;
  rowMonitors: ReadonlyMap<number, string>;
}) {
  const libraryLabel = useLibraryLabel();
  const categories = useCategories().data ?? [];
  const [library, setLibrary] = useState<number | "">("");
  const [source, setSource] = useState<NonNullable<Commit["source"]> | "">("");
  const [identity, setIdentity] = useState<IdentityChoice | null>(null);
  const [identifying, setIdentifying] = useState(false);
  const first = held.find((unit) => isSelected(selection, unit.id));
  const searchIn = library === "" ? (first?.category_id ?? sessionCategoryId) : library;
  const none = !selection.all && selection.ids.size === 0;

  const commit = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => ok(api.POST("/import/sessions/{id}/commit", {
      params: { path: { id: sessionId } },
      body: {
        ...(selection.all ? { excluded_ids: [...selection.ids] } : { unit_ids: [...selection.ids] }),
        ...(library === "" ? {} : { category_id: library }),
        ...(monitor === "" ? {} : { monitor }),
        ...(rowMonitors.size === 0 ? {} : { monitors: [...rowMonitors].map(([unit_id, value]) => ({ unit_id, monitor: value })) }),
        ...(source === "" ? {} : { source }),
        ...(identity ? { provider: identity.provider, external_id: identity.external_id } : {}),
      },
    })),
    onSuccess: () => {
      onSelection(NOTHING_SELECTED);
      setIdentity(null);
      onQueued();
    },
  });

  return (
    <div className="flex flex-wrap items-center gap-2 border-b border-border-subtle px-3 py-2 text-xs">
      <label className="flex items-center gap-1.5">
        <input
          type="checkbox"
          checked={selection.all && selection.ids.size === 0}
          onChange={(event) => onSelection(event.target.checked ? { all: true, ids: new Set() } : NOTHING_SELECTED)}
        />
        {t("importBulk.selectAll")}
      </label>
      <select aria-label={t("importBulk.library")} className={inputStyle} value={library}
        onChange={(event) => { setLibrary(event.target.value === "" ? "" : Number(event.target.value)); setIdentity(null); }}>
        <option value="">{t("importBulk.asRouted")}</option>
        {categories.map((category) => <option key={category.id} value={category.id}>{libraryLabel(category)}</option>)}
      </select>
      <select aria-label={t("importBulk.quality")} className={inputStyle} value={source}
        onChange={(event) => setSource(event.target.value as typeof source)}>
        <option value="">{t("importBulk.qualityFromName")}</option>
        {SOURCES.map((value) => <option key={value} value={value}>{value}</option>)}
      </select>
      <MonitorSelect value={monitor} onChange={onMonitor} empty={t("importBulk.monitorDefault")} />
      <Button disabled={none || searchIn === null} onClick={() => setIdentifying(true)}>
        {identity ? t("importBulk.identified") : t("importSessions.identifyAs")}
      </Button>
      <Button variant="primary" disabled={none} busy={commit.isPending} onClick={() => commit.mutate()}>
        {selection.all ? t("importBulk.importAll") : t("importBulk.importSelected", { count: selection.ids.size })}
      </Button>
      {commit.isError && <Failed error={commit.error} inline className="text-danger">{t("import.thatCouldNotBe2")}</Failed>}
      {identifying && searchIn !== null && (
        <Dialog title={t("importSessions.identifyAs")} width="wide" onClose={() => setIdentifying(false)}>
          <IdentifyAs
            categoryId={searchIn}
            guess={queryFromPath(`${first?.rel_path ?? ""}/`)}
            busy={false}
            failed={null}
            onPlace={(choice) => { setIdentity(choice); setIdentifying(false); }}
          />
        </Dialog>
      )}
    </div>
  );
}

/** What an item an import adds is monitored for: the common choices, then the ones the library's type offers. */
export function MonitorSelect({ value, onChange, empty, options = [] }: {
  value: string;
  onChange: (value: string) => void;
  empty: string;
  options?: readonly { key: string; label: string }[];
}) {
  const common = [
    { key: "none", label: t("downloadFolders.monitorNone") },
    { key: "all", label: t("downloadFolders.monitorAll") },
    { key: "future", label: t("downloadFolders.monitorFuture") },
    { key: "library", label: t("downloadFolders.monitorLibrary") },
  ];
  const own = options.filter((option) => !common.some((entry) => entry.key === option.key));
  return (
    <select aria-label={t("downloadFolders.monitorAddedItems")} title={t("downloadFolders.monitorAddedHelp")} className={inputStyle} value={value}
      onChange={(event) => onChange(event.target.value)}>
      <option value="">{empty}</option>
      {[...common, ...own].map((option) => <option key={option.key} value={option.key}>{option.label}</option>)}
    </select>
  );
}
