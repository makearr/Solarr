import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";

type PersonWork = components["schemas"]["PersonWork"];

// The order Lidarr's artist page groups release types in, the secondary ones after the singles.
const ORDER = ["Album", "EP", "Single", "Live", "Compilation", "Soundtrack", "Remix", "Spoken", "Broadcast", "Other"];
const LABELS: Record<string, string> = {
  Album: t("releaseTypes.Album"), EP: t("releaseTypes.EP"), Single: t("releaseTypes.Single"), Live: t("releaseTypes.Live"),
  Compilation: t("releaseTypes.Compilation"), Soundtrack: t("releaseTypes.Soundtrack"), Remix: t("releaseTypes.Remix"),
  Spoken: t("releaseTypes.SpokenWord"), Broadcast: t("releaseTypes.Broadcast"), Other: t("releaseTypes.Other"),
};

// MusicBrainz's secondary types that have a section; a release with several goes by the first listed here.
const SECONDARY: readonly (readonly [string, string])[] = [
  ["live", "Live"], ["compilation", "Compilation"], ["soundtrack", "Soundtrack"], ["remix", "Remix"],
  ["spokenword", "Spoken"], ["audiobook", "Spoken"], ["audio drama", "Spoken"],
];

/** The section a release belongs in: its secondary type where one has a section, else its primary type, "" for none known. */
export function sectionOf(work: Pick<PersonWork, "primary_type" | "secondary_types">): string {
  const held = (work.secondary_types ?? []).map((type) => type.toLowerCase());
  return SECONDARY.find(([type]) => held.includes(type))?.[1] ?? work.primary_type ?? "";
}

export interface DiscographyRow {
  label: string;
  count: number;
  /** How many of the section's releases are all here. */
  complete: number;
  /** Absent for a section's heading. */
  work?: PersonWork;
}

/** A heading per section and its releases below it, each section keeping the order the releases came in. */
export function discographyRows(works: readonly PersonWork[]): DiscographyRow[] {
  const sections = new Map<string, PersonWork[]>();
  for (const work of works) {
    const key = sectionOf(work);
    const list = sections.get(key);
    if (list) list.push(work);
    else sections.set(key, [work]);
  }
  // Known sections in their order, then a type never seen before, then releases with no type.
  const rank = (key: string) => (key === "" ? ORDER.length + 1 : ORDER.includes(key) ? ORDER.indexOf(key) : ORDER.length);
  return [...sections]
    .sort(([a], [b]) => rank(a) - rank(b))
    .flatMap(([key, held]) => {
      const heading = {
        label: key === "" ? t("personPage.notYetClassified") : (LABELS[key] ?? key),
        count: held.length,
        complete: held.filter((work) => work.status === "complete" || work.status === "elsewhere").length,
      };
      return [heading, ...held.map((work) => ({ ...heading, work }))];
    });
}
