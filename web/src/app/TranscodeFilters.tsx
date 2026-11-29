import { useState } from "react";

import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import { Button } from "@/ui/Button";
import { Dialog } from "@/ui/Dialog";
import { inputStyle } from "@/ui/form";

export type FilterDef = components["schemas"]["TranscodeFilterDef"];
export type FilterLevel = components["schemas"]["TranscodeFilterStrength"];
/** The values of manual filters, by kind and then parameter. */
export type ManualValues = components["schemas"]["TranscodeManualValues"];

const LEVELS = ["off", "low", "medium", "strong", "manual"] as const;
const LEVEL_INDEX: Record<string, number> = { low: 0, medium: 1, strong: 2 };

/** One filter of a setup: its level, and a Details button that opens the same dialog for every filter. */
export function FilterRow({
  label,
  def,
  level,
  manual,
  available,
  onLevel,
  onManual,
  children,
}: {
  label: string;
  def: FilterDef | undefined;
  level: FilterLevel;
  manual: ManualValues | undefined;
  available: boolean;
  onLevel: (level: FilterLevel) => void;
  onManual: (values: Record<string, number>) => void;
  /** Beside the level: the choice of method behind a label such as Denoise. */
  children?: React.ReactNode;
}) {
  const [open, setOpen] = useState(false);
  const shown = level === "" ? "off" : level;
  return (
    <div className="flex flex-wrap items-end gap-2">
      <label className="flex flex-col gap-1 text-xs text-ink-muted">
        {label}
        <select className={inputStyle} value={shown} disabled={!available} onChange={(event) => onLevel(event.target.value as FilterLevel)}>
          {LEVELS.map((one) => (
            <option key={one} value={one}>
              {t(`transcode.setup.strength.${one}`)}
            </option>
          ))}
        </select>
      </label>
      {children}
      {def && (
        <Button type="button" variant="ghost" onClick={() => setOpen(true)} aria-label={t("transcode.filter.detailsOf", { name: label })}>
          {t("transcode.filter.details")}
        </Button>
      )}
      {!available && <span className="text-xs text-warn">{t("transcode.filter.notInThisFfmpeg")}</span>}
      {open && def && <FilterDialog def={def} level={shown} values={manual?.[def.kind]} onClose={() => setOpen(false)} onLevel={onLevel} onManual={onManual} />}
    </div>
  );
}

/** What a filter does at each level, with the numbers of the manual one; the same dialog for every filter. */
function FilterDialog({
  def,
  level,
  values,
  onClose,
  onLevel,
  onManual,
}: {
  def: FilterDef;
  level: FilterLevel;
  values: Record<string, number> | undefined;
  onClose: () => void;
  onLevel: (level: FilterLevel) => void;
  onManual: (values: Record<string, number>) => void;
}) {
  const current = (name: string, fallback: number) => values?.[name] ?? fallback;
  return (
    <Dialog title={def.label} description={def.help} width="wide" onClose={onClose} actions={<Button onClick={onClose}>{t("transcode.filter.done")}</Button>}>
      <fieldset className="flex flex-col gap-2">
        <legend className="sr-only">{def.label}</legend>
        <LevelChoice name={def.kind} value="off" level={level} onLevel={onLevel} text={t("transcode.filter.offText")} />
        {(["low", "medium", "strong"] as const).map((one) => (
          <LevelChoice key={one} name={def.kind} value={one} level={level} onLevel={onLevel} text={t(`transcode.setup.strength.${one}`)} code={def.levels[LEVEL_INDEX[one]!]} />
        ))}
        <LevelChoice name={def.kind} value="manual" level={level} onLevel={onLevel} text={t("transcode.setup.strength.manual")} code={def.template} />
      </fieldset>
      {def.params.length > 0 && (
        <div className="mt-3 grid gap-3 sm:grid-cols-2">
          {def.params.map((param) => (
            <label key={param.name} className="flex flex-col gap-1 text-xs text-ink-muted">
              {param.label}
              <input
                type="number"
                className={inputStyle}
                min={param.min}
                max={param.max}
                step="any"
                value={current(param.name, param.default)}
                disabled={level !== "manual"}
                onChange={(event) => onManual({ ...(values ?? {}), [param.name]: Number(event.target.value) })}
              />
              <span>{t("transcode.filter.range", { min: param.min, max: param.max, standard: param.default })}</span>
            </label>
          ))}
        </div>
      )}
    </Dialog>
  );
}

function LevelChoice({ name, value, level, onLevel, text, code }: { name: string; value: FilterLevel; level: FilterLevel; onLevel: (level: FilterLevel) => void; text: string; code?: string }) {
  return (
    <label className="flex items-baseline gap-2 text-sm">
      <input type="radio" name={`level-${name}`} checked={level === value} onChange={() => onLevel(value)} />
      <span className="w-20 shrink-0">{text}</span>
      {code && <code className="min-w-0 break-all font-mono text-xs text-ink-muted">{code}</code>}
    </label>
  );
}
