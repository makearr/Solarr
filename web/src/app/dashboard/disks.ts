import type { components } from "@/api/schema";

type RootFolder = components["schemas"]["RootFolder"];

interface Disk {
  readonly folders: readonly RootFolder[];
  readonly free: number;
  readonly total: number;
}

/** Root folders by the filesystem they are on, whose space is counted once; one without an id stands alone. */
export function disks(folders: readonly RootFolder[]): Disk[] {
  const byId = new Map<string, RootFolder[]>();
  for (const folder of folders) {
    const id = folder.filesystem_id ?? `folder ${folder.id}`;
    byId.set(id, [...(byId.get(id) ?? []), folder]);
  }
  return [...byId.values()].map((held) => {
    // An offline folder measures nothing, so the figures come from one that answers.
    const measured = held.find((folder) => folder.online && folder.total_bytes) ?? held[0]!;
    return { folders: held, free: measured.free_bytes ?? 0, total: measured.total_bytes ?? 0 };
  });
}
