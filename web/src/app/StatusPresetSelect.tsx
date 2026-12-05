import { t } from "@/lib/i18n";
import { STATUS_PRESETS } from "@/lib/statusPresets";
import { ToolbarSelect } from "@/ui/Toolbar";

/** The preset filters every library index offers (Available, Missing, Wanted, Missing items, ...), one place for all of them. */
export function StatusPresetSelect({ value, onChange }: { value: string; onChange: (value: string) => void }) {
  return (
    <ToolbarSelect label={t("workIndex.statusFilter")} value={value} onChange={onChange}>
      <option value="">{t("workIndex.status.any")}</option>
      {STATUS_PRESETS.map((preset) => (
        <option key={preset} value={preset}>
          {t(`workIndex.status.${preset}`)}
        </option>
      ))}
    </ToolbarSelect>
  );
}
