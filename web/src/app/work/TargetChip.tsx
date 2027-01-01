import type { components } from "@/api/schema";
import { targetClosenessChip } from "@/lib/targetCloseness";
import { Chip } from "@/ui/Chip";
import { t } from "@/lib/i18n";

type PartFile = components["schemas"]["PartFile"];

/** How a file's size stands against its library's target quality; the plain yes or no when nothing could be compared. */
export function TargetChip({ file, short = false }: { file: PartFile; short?: boolean }) {
  const chip = <Closeness file={file} short={short} />;
  if (!file.contradicted?.length) return chip;
  const detail = file.contradicted
    .map((one) => t("targetChip.namedMeasured", { field: CLAIM_FIELDS[one.field]?.() ?? one.field, claimed: one.claimed, measured: one.measured }))
    .join("\n");
  return (
    <>
      {chip}{" "}
      <Chip tone="warn" title={detail}>
        {short ? t("targetChip.misnamedShort") : t("targetChip.misnamed")}
      </Chip>
    </>
  );
}

/** The claims a release name can be wrong in, worded here. */
const CLAIM_FIELDS: Record<string, () => string> = {
  resolution: () => t("release.claim.resolution"), video_bitrate: () => t("release.claim.bitrate"), bitrate_kbps: () => t("release.claim.bitrate"),
  audio_codec: () => t("release.claim.audio_codec"), lossless: () => t("release.claim.lossless"), bit_depth: () => t("release.claim.bit_depth"),
  sample_rate: () => t("release.claim.sample_rate"),
};

function Closeness({ file, short }: { file: PartFile; short: boolean }) {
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
