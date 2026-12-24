import type { components } from "@/api/schema";

type RootFolder = components["schemas"]["RootFolder"];

/** The space of the disks under some root folders. An offline root's last figures are not free space, and roots on one
 *  filesystem share theirs, so it counts once; datasets of one pool have ids of their own and may still overlap. */
export function diskSpace(roots: readonly RootFolder[]): { total: number; free: number } {
  const seen = new Set<string>();
  const sum = { total: 0, free: 0 };
  for (const root of roots) {
    if (!root.online || (root.total_bytes ?? 0) <= 0) continue;
    if (root.filesystem_id && seen.has(root.filesystem_id)) continue;
    if (root.filesystem_id) seen.add(root.filesystem_id);
    sum.total += root.total_bytes ?? 0;
    sum.free += root.free_bytes ?? 0;
  }
  return sum;
}
