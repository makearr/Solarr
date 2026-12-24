import type { components } from "@/api/schema";
import { isTierVisible, type Tier } from "@/lib/useTier";

export type Definition = components["schemas"]["LibrarySettingDefinition"];
export type Values = Record<string, unknown>;

/** Whether a key others hang on is set: a switch that is on, a number that is not negative. */
const isSet = (value: unknown): boolean => value === true || (typeof value === "number" && value >= 0);

/** The definitions to draw: visible at the tier, and whose key, if they hang on one, is set in the draft. */
export function shownSettings(definitions: readonly Definition[], draft: Values, tier: Tier): Definition[] {
  return definitions.filter((one) => isTierVisible(tier, one.tier) && (!one.show_when || isSet(draft[one.show_when])));
}

/** The definitions by card, each card ordered by rank; a definition without a card is in none. */
export function cardsOf(definitions: readonly Definition[]): Map<string, Definition[]> {
  const cards = new Map<string, Definition[]>();
  for (const one of [...definitions].sort((a, b) => (a.rank ?? 0) - (b.rank ?? 0))) {
    if (!one.card) continue;
    cards.set(one.card, [...(cards.get(one.card) ?? []), one]);
  }
  return cards;
}

/** The keys whose draft differs from the saved value, as a patch. */
export function changedValues(definitions: readonly Definition[], draft: Values): Values {
  return Object.fromEntries(
    definitions.filter((one) => one.key in draft && JSON.stringify(draft[one.key]) !== JSON.stringify(one.value)).map((one) => [one.key, draft[one.key]]),
  );
}
