import type { components } from "@/api/schema";

import { disks } from "@/app/dashboard/disks";

type RootFolder = components["schemas"]["RootFolder"];

/** The space of the disks under some root folders, each counted once; an offline root's last figures are not free space. */
export function diskSpace(roots: readonly RootFolder[]): { total: number; free: number } {
  return disks(roots.filter((root) => root.online && (root.total_bytes ?? 0) > 0))
    .reduce((sum, disk) => ({ total: sum.total + disk.total, free: sum.free + disk.free }), { total: 0, free: 0 });
}
