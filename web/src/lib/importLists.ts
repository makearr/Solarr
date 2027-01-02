import type { components } from "@/api/schema";

type ImportList = components["schemas"]["ImportList"];
type PreviewEntry = components["schemas"]["ImportListPreviewEntry"];
type Verdict = PreviewEntry["verdict"];
export type LimitName = components["schemas"]["ImportListLimitName"];

/** Two lists' settings say the same once blank values are left out. */
export function sameOptions(a: Record<string, string>, b: Record<string, string>): boolean {
  const keys = new Set([...Object.keys(a), ...Object.keys(b)]);
  return [...keys].every((key) => (a[key] ?? "").trim() === (b[key] ?? "").trim());
}

/** An edit keeps an enabled list enabled only when its type and settings stay as previewed (ADR-38); a new list and
 *  new settings are saved disabled and previewed. */
export function keepsEnabled(list: ImportList | undefined, type: string, options: Record<string, string>): boolean {
  return list !== undefined && list.enabled && list.type === type && sameOptions(list.options, options);
}

/** The comma-separated choices with key ticked or unticked, in the order the field offers them. */
export function toggleChoice(offered: string[], picked: string[], key: string): string {
  return offered.filter((candidate) => (candidate === key) !== picked.includes(candidate)).join(",");
}

/** The order a preview lists verdicts in: what would be added first, then what waits, then what is left out. */
export const VERDICT_ORDER: Verdict[] = ["add", "unchecked", "limited", "held", "handled", "excluded", "filtered", "foreign", "unresolved"];

/** The options key a limit is stored under. */
export const limitKey = (name: LimitName) => `limit_${name}`;

/** What a save keeps of the typed options: the type's own settings and the limits the library can judge, blanks left out. */
export function keptOptions(options: Record<string, string>, fields: string[], limits: LimitName[]): Record<string, string> {
  const kept: Record<string, string> = {};
  for (const key of [...fields, ...limits.map(limitKey)]) {
    const value = options[key]?.trim();
    if (value) kept[key] = value;
  }
  return kept;
}

/** What a preview says of an entry's limits: which hold it back and which it states nothing for. */
export function limitNote(entry: PreviewEntry, held: (name: LimitName, value: string) => string, unknown: (names: LimitName[]) => string): string {
  const parts = (entry.held_back ?? []).map((hit) => held(hit.limit, hit.value));
  if (entry.unknown?.length) parts.push(unknown(entry.unknown));
  return parts.join(" · ");
}
