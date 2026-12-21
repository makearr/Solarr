import type { components } from "@/api/schema";
import { targetClosenessChip } from "@/lib/targetCloseness";
import { Chip } from "@/ui/Chip";
import { t } from "@/lib/i18n";

type PartFile = components["schemas"]["PartFile"];

/** How a file's size stands against its library's target quality; the plain yes or no when nothing could be compared. */
export function TargetChip({ file, short = false }: { file: PartFile; short?: boolean }) {
  const closeness = targetClosenessChip(file);
  if (closeness) {
    return (
      <Chip tone={closeness.tone} title={closeness.title}>
        {short ? `${file.target_size_pct}%` : closeness.text}
      </Chip>
    );
  }
  if (file.meets_target != null) {
    return <Chip tone={file.meets_target ? "ok" : "warn"}>{short ? t("targetChip.target") : file.meets_target ? t("targetChip.meetsTheTarget") : t("targetChip.belowTheTarget")}</Chip>;
  }
  if (file.meets_cutoff != null) return <Chip tone={file.meets_cutoff ? "ok" : "warn"}>{short ? t("targetChip.cutoff") : file.meets_cutoff ? t("targetChip.meetsTheCutoff") : t("targetChip.belowTheCutoff")}</Chip>;
  return null;
}
