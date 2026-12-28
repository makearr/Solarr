import { useState } from "react";
import { ArrowDown, ArrowUp, GripVertical } from "lucide-react";

import { t } from "@/lib/i18n";
import { useMotion } from "@/lib/motion";
import { useLibraryTree } from "@/lib/resources";
import { arrangeLibraries, moveTo, useSidebarPins } from "@/lib/sidebarLibraries";
import { MODES, SCHEMES } from "@/lib/theme";
import { useTheme } from "@/lib/useTheme";

import { Card, Field, SettingRow, Switch } from "./SettingsCard";

/** Light or dark, the colour scheme and whether things move. */
export function ThemeCard() {
  const theme = useTheme();
  const [motion, setMotion] = useMotion();
  return (
    <Card title={t("appearance.theme")} help={t("appearance.themeHelp")}>
      {theme.hasBothModes ? (
        <fieldset className="flex flex-wrap gap-4">
          <legend className="sr-only">{t("appearance.mode")}</legend>
          {MODES.map((mode) => (
            <label key={mode.id} className="flex items-center gap-2 text-sm">
              <input type="radio" name="mode" checked={theme.mode === mode.id} onChange={() => theme.setMode(mode.id)} />
              {mode.label}
            </label>
          ))}
        </fieldset>
      ) : (
        <p className="text-xs text-ink-muted">{t("themeToggle.thisColourSchemeHasOnly")}</p>
      )}
      <Field label={t("appearance.scheme")}>
        <select className="max-w-xs rounded-md border border-border-subtle bg-surface px-2 py-1 text-sm text-ink" value={theme.scheme} onChange={(event) => theme.setScheme(event.target.value)}>
          {SCHEMES.map((scheme) => (
            <option key={scheme.id} value={scheme.id}>{scheme.label}</option>
          ))}
        </select>
      </Field>
      <SettingRow label={t("appearance.motion")} help={t("appearance.motionHelp")}>
        <Switch label={t("appearance.motion")} checked={motion} onChange={setMotion} />
      </SettingRow>
    </Card>
  );
}

/** Which libraries the sidebar keeps, and in what order, by buttons or by dragging. */
export function SidebarLibrariesCard() {
  const libraries = useLibraryTree().data ?? [];
  const [pins, setPins] = useSidebarPins();
  const [dragged, setDragged] = useState<number>();
  const { shown, more } = arrangeLibraries(libraries, pins);
  const pinned = shown.map((library) => library.id);
  const unpinned = more.map((library) => library.id);
  const move = (id: number, to: number) => setPins({ pinned: moveTo(pinned, id, to), unpinned });
  const pin = (id: number, keep: boolean) =>
    setPins(keep ? { pinned: [...pinned, id], unpinned: unpinned.filter((other) => other !== id) } : { pinned: pinned.filter((other) => other !== id), unpinned: [...unpinned, id] });
  return (
    <Card title={t("appearance.sidebar")} help={t("appearance.sidebarHelp")}>
      <ul className="flex flex-col">
        {[...shown, ...more].map((library, at) => {
          const kept = at < shown.length;
          return (
            <li
              key={library.id}
              draggable={kept}
              onDragStart={() => setDragged(library.id)}
              onDragOver={(event) => kept && dragged !== undefined && event.preventDefault()}
              onDrop={(event) => {
                event.preventDefault();
                if (dragged !== undefined) move(dragged, at);
                setDragged(undefined);
              }}
              className="flex items-center gap-2 border-b border-border-subtle py-1 text-sm last:border-0"
            >
              <GripVertical aria-hidden className={`size-3.5 shrink-0 text-ink-muted ${kept ? "cursor-grab" : "opacity-20"}`} />
              <label className="flex min-w-0 flex-1 items-center gap-2">
                <input type="checkbox" checked={kept} onChange={(event) => pin(library.id, event.target.checked)} />
                <span className="truncate">{library.name}</span>
              </label>
              <button type="button" aria-label={t("appearance.moveUp", { name: library.name })} disabled={!kept || at === 0} onClick={() => move(library.id, at - 1)} className="rounded p-1 text-ink-muted hover:text-ink disabled:opacity-30">
                <ArrowUp aria-hidden className="size-3.5" />
              </button>
              <button type="button" aria-label={t("appearance.moveDown", { name: library.name })} disabled={!kept || at === shown.length - 1} onClick={() => move(library.id, at + 1)} className="rounded p-1 text-ink-muted hover:text-ink disabled:opacity-30">
                <ArrowDown aria-hidden className="size-3.5" />
              </button>
            </li>
          );
        })}
      </ul>
    </Card>
  );
}
