/** A switch the preset would set; `offered` is ticked from the start only when it changes nothing already in a person's files. */
export interface Recommendation {
  readonly key: string;
  readonly value: boolean | string;
  readonly ticked: boolean;
}

// Only the keys a library actually has are shown, so a switch a later build registers joins without a change here.
const SWITCHES: readonly Recommendation[] = [
  { key: "tagging.write_ids_to_tags", value: true, ticked: true },
  { key: "tagging.fill_empty_tags", value: true, ticked: true },
  { key: "tagging.write_metadata_to_tags", value: true, ticked: false },
  { key: "tagging.verify_audio", value: true, ticked: true },
  { key: "audio.checks", value: true, ticked: true },
  { key: "audio.gate_truncated", value: true, ticked: true },
  { key: "audio.gate_silence", value: true, ticked: true },
  { key: "audio.gate_corrupt", value: true, ticked: true },
];

export const LYRICS: Recommendation = { key: "lyrics", value: "on", ticked: true };

/** What differs from the recommendation: the library's settings, and lyrics where the library's type offers it. */
export function pendingDefaults(settings: readonly { readonly key: string; readonly value?: unknown }[], lyrics: string | undefined): Recommendation[] {
  const current = new Map(settings.map((one) => [one.key, one.value]));
  const pending = SWITCHES.filter((one) => current.has(one.key) && current.get(one.key) !== one.value);
  return lyrics !== undefined && lyrics !== LYRICS.value ? [...pending, LYRICS] : pending;
}
