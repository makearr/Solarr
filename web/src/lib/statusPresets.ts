/** The built-in filters every library index offers, as the list API's `status` reads them. */
export const STATUS_PRESETS = ["present", "missing", "wanted", "incomplete", "unmonitored", "needs_transcode", "downloading", "upcoming", "elsewhere"] as const;
export type StatusPreset = (typeof STATUS_PRESETS)[number];

export function statusFilter(value: string | undefined): StatusPreset | undefined {
  return STATUS_PRESETS.find((preset) => preset === value);
}
