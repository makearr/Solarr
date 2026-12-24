import type { QueryClient } from "@tanstack/react-query";

import type { components } from "@/api/schema";
import type { MessageKey } from "@/lib/i18n";

/** The states a judged file can be in, in pipeline order. */
export const TRANSCODE_STATES = [
  ["needed", "transcode.needed"],
  ["running", "transcode.running"],
  ["done", "transcode.done"],
  ["not_needed", "transcode.notNeeded"],
  ["failed", "transcode.failed"],
  ["blocked", "transcode.blocked"],
] as const satisfies readonly (readonly [keyof components["schemas"]["TranscodeCounts"], MessageKey])[];

/** Reads every Transcode tab again, after files were queued or put back. */
export function invalidateTranscodes(queryClient: QueryClient): void {
  void queryClient.invalidateQueries({ queryKey: ["transcode-files"] });
  void queryClient.invalidateQueries({ queryKey: ["transcode-summary"] });
  void queryClient.invalidateQueries({ queryKey: ["transcode-overview"] });
}
