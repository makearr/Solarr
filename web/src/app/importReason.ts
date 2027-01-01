import type { components } from "@/api/schema";
import { t, type MessageKey } from "@/lib/i18n";

type ImportSession = components["schemas"]["ImportSession"];
type ImportUnit = components["schemas"]["ImportUnit"];

/** Whether every waiting unit of a session has a library to go to, its own or the session's: a Best match one has none itself. */
export function waitingHaveLibraries(session: Pick<ImportSession, "category_id" | "units_unassigned">): boolean {
  return session.category_id !== undefined || (session.units_unassigned ?? 0) === 0;
}

/** What "Place all identified" takes of the units waiting for a person: those matched at or above the threshold,
 *  to an item a provider named or one the library already holds. */
export function identifiedUnits(held: ImportUnit[], threshold: number): ImportUnit[] {
  return held.filter((unit) => unit.confidence >= threshold && (unit.work_id != null || (unit.candidates?.length ?? 0) > 0));
}

/** A unit's stored reason in words. */
export function reasonText(reason: string): string {
  if (reason === "LEARNED") return t("importSessions.matchesCorrection");
  if (reason === "UNPAIRED") return t("importSessions.leftUnpaired");
  if (reason === "DISMISSED") return t("importSessions.dismissedUnpaired");
  if (reason === "TRACK_FILLED") return t("importSessions.trackFilled");
  if (reason === "NOT_PLACED") return t("importSessions.notPlaced");
  const unreadable = /^ARCHIVE_UNREADABLE: (.*)$/s.exec(reason);
  if (unreadable) return t("importSessions.archiveUnreadable", { detail: unreadable[1]! });
  const silent = /^SOURCE_SILENT\|([^|]*)\|(.*)$/.exec(reason);
  if (silent) {
    const source = silent[1]!;
    return silent[2]
      ? t("importSessions.sourceSilentUntil", { source, time: new Date(silent[2]).toLocaleString() })
      : t("importSessions.sourceSilent", { source });
  }
  const refused = /^REFUSED\|([a-z_]+)\|(.*)$/s.exec(reason);
  if (refused) return refusalText(refused[1]!, refused[2]!);
  if (reason.startsWith("LEFT|")) {
    const files = leftFiles(reason).map((one) => `${one.file.slice(one.file.lastIndexOf("/") + 1)} (${t(LEFT_REASON[one.reason])})`);
    return t("importSessions.leftFiles", { files: files.join(", ") });
  }
  return reason;
}

/** What a reason's words leave out: the whole path of each file left in the source. */
export function reasonTitle(reason: string): string | undefined {
  return reason.startsWith("LEFT|") ? leftFiles(reason).map((one) => one.file).join("\n") : undefined;
}

/** The files a placed unit left in the source, each with why. */
function leftFiles(reason: string) {
  return JSON.parse(reason.slice(5)) as { file: string; reason: keyof typeof LEFT_REASON }[];
}

const LEFT_REASON = {
  identical: "importSessions.leftIdentical", forced_dropped: "importSessions.leftForced", hearing_dropped: "importSessions.leftHearing",
  hearing_unused: "importSessions.leftHearingUnused", normal_unused: "importSessions.leftNormalUnused",
  unnumbered: "importSessions.leftUnnumbered", numbering_unclear: "importSessions.leftUnclear", not_listed: "importSessions.leftNotListed",
  already_held: "importSessions.leftHeld", refused: "importSessions.leftRefused",
} as const;

/** Why a unit could not be placed. */
function refusalText(kind: string, detail: string): string {
  if (kind === "nothing_new") return t("importSessions.refusedNothingNew");
  if (kind === "taken") return t("importSessions.refusedTaken", { path: detail });
  if (kind === "other_type") return t("importSessions.refusedOtherType", { title: detail });
  if (kind === "no_candidate") return t("importSessions.refusedNoCandidate");
  if (kind === "weak_guess") return t("importSessions.refusedWeakGuess");
  if (kind === "blocked") return t("importSessions.refusedBlocked");
  if (kind === "no_root") return t("importSessions.refusedNoRoot");
  if (kind === "changed") return t("importSessions.refusedChanged");
  if (kind === "rules") return t("importSessions.refusedRules", { detail: rulesText(detail) });
  return t("importSessions.refusedFailed", { detail });
}

/** The rules that refused a unit; the failed audio check arrives as a sentence of its own. */
function rulesText(detail: string): string {
  if (!detail.startsWith("[")) return detail;
  const refused = JSON.parse(detail) as { rule: string; got?: string; wanted?: string }[];
  return refused.map((one) => {
    if (one.got) return t("importSessions.rule.tooShort", { got: one.got, wanted: one.wanted ?? "" });
    const key = RULE_WORDS[one.rule];
    return key ? t(key) : one.rule.replace(/[-_]/g, " ");
  }).join(", ");
}

const RULE_WORDS: Record<string, MessageKey> = {
  "sample": "importSessions.rule.sample",
  "sample-indeterminate": "importSessions.rule.sampleUnknown",
  "hidden-file": "importSessions.rule.hiddenFile",
  "dangerous-file": "importSessions.rule.dangerousFile",
  "executable-file": "importSessions.rule.executableFile",
  "user-rejected-extension": "importSessions.rule.rejectedExtension",
  "no-audio": "importSessions.rule.noAudio",
  "multi-part": "importSessions.rule.multiPart",
  "unpacking": "importSessions.rule.unpacking",
  "full-season-in-one-file": "importSessions.rule.fullSeason",
  "split-episode": "importSessions.rule.splitEpisode",
  "not-in-grabbed-release": "importSessions.rule.notInRelease",
  "unreadable-archive": "importSessions.rule.unreadableArchive",
  refused_by_correction: "importSessions.rule.takenOff",
  not_an_upgrade: "importSessions.rule.notAnUpgrade",
};
