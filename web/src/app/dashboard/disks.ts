import type { components } from "@/api/schema";

type RootFolder = components["schemas"]["RootFolder"];

interface Disk {
  readonly folders: readonly RootFolder[];
  readonly free: number;
  readonly total: number;
}

/** Root folders by the volume they take their space from, counted once; one whose volume is unknown stands alone. */
export function disks(folders: readonly RootFolder[]): Disk[] {
  const byId = new Map<string, RootFolder[]>();
  for (const folder of folders) {
    const id = folder.volume_id ?? folder.filesystem_id ?? `folder ${folder.id}`;
    byId.set(id, [...(byId.get(id) ?? []), folder]);
  }
  return [...byId.values()].map((held) => {
    // An offline folder measures nothing, so the figures come from the ones that answer.
    const online = held.filter((folder) => folder.online && folder.total_bytes);
    const measured = online.length > 0 ? online : held.slice(0, 1);
    const free = Math.min(...measured.map((folder) => folder.free_bytes ?? 0));
    // A pool gives each dataset all it has left, so its size is that once and what each dataset holds; the same figure twice is one dataset seen twice.
    const used = new Map(measured.map((folder) => [folder.filesystem_id ?? String(folder.id), (folder.total_bytes ?? 0) - (folder.free_bytes ?? 0)]));
    return { folders: held, free, total: free + [...new Set(used.values())].reduce((sum, bytes) => sum + bytes, 0) };
  });
}
