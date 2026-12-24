import type { components } from "@/api/schema";

export type RuleForm = components["schemas"]["Rule"];

/** The failure reasons a download_failed rule can ask for; an import failure has only its own. */
export const DOWNLOAD_REASONS = ["DOWNLOAD_FAILED", "STALLED", "REJECTED_WORSE", "GONE_AT_INDEXER", "CORRUPT", "MANUAL"];

export const isHealthEvent = (event: string): boolean => event === "health_raised" || event === "health_cleared";

export const hasReason = (event: string): boolean => event === "download_failed" || isHealthEvent(event);

export const hasQuality = (event: string): boolean => ["grabbed", "download_failed", "import_failed", "imported", "upgraded"].includes(event);

/** The rule to send: conditions the chosen event cannot meet are dropped rather than refused. */
export function ruleBody(form: RuleForm): components["schemas"]["RuleWrite"] {
  const health = isHealthEvent(form.event);
  return {
    name: form.name.trim(),
    enabled: form.enabled,
    event: form.event,
    webhook_id: form.webhook_id,
    category_id: health ? 0 : form.category_id,
    media_type: health ? "" : form.media_type,
    tag_id: health ? 0 : form.tag_id,
    reason: hasReason(form.event) ? form.reason : "",
    quality_profile_id: hasQuality(form.event) ? form.quality_profile_id : 0,
  };
}
