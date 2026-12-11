import { X } from "lucide-react";

import { t } from "@/lib/i18n";
import { STATUS_PRESETS } from "@/lib/statusPresets";

/** What a list's restored view hides: the letter it starts at and the status it keeps, with one button that drops both. */
export function NarrowedViewChip({ filters, onClear }: { filters: Record<string, string | undefined>; onClear: () => void }) {
  const letter = filters.from ?? "";
  const status = filters.status ?? "";
  if (!letter && !status) return null;
  const parts: string[] = [];
  if (letter) parts.push(t("view.startsAt", { letter: letter.toUpperCase() }));
  if (status) {
    const preset = STATUS_PRESETS.find((entry) => entry === status);
    parts.push(preset ? t(`workIndex.status.${preset}`) : status);
  }
  return (
    <div className="flex items-center gap-2 px-4 pb-2 text-xs">
      <span className="inline-flex items-center gap-2 rounded-full border border-accent bg-accent/10 px-3 py-1" data-testid="narrowed-view">
        {parts.join(" · ")}
        <button type="button" aria-label={t("view.showAll")} title={t("view.showAll")} onClick={onClear} className="text-ink-muted hover:text-ink">
          <X aria-hidden className="size-3" />
        </button>
      </span>
    </div>
  );
}
