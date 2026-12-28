import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import { formatBytes } from "@/lib/format";

import { Bar } from "./dashboard/Card";
import { disks } from "./dashboard/disks";

/** One line per disk, its space counted once, the folders on it named below. */
export function DiskList({ folders }: { folders: readonly components["schemas"]["RootFolder"][] }) {
  return (
    <ul className="flex flex-col gap-3">
      {disks(folders).map((disk) => {
        const share = disk.total > 0 ? 1 - disk.free / disk.total : 0;
        const offline = disk.folders.every((folder) => !folder.online);
        const names = disk.folders.map((folder) => folder.label || folder.path);
        return (
          <li key={disk.folders[0]!.id} className="flex flex-col gap-1 text-sm">
            <span className="flex items-baseline gap-2">
              <span className="min-w-0 flex-1 truncate" title={names.join("\n")}>
                {names.length === 1 ? names[0] : t("dashboard.diskFolders", { count: names.length })}
              </span>
              <span className="shrink-0 text-xs tabular-nums text-ink-muted">
                {offline ? t("instances.state.offline") : disk.total > 0 ? t("dashboard.freeOfTotal", { free: formatBytes(disk.free), total: formatBytes(disk.total) }) : ""}
              </span>
            </span>
            <Bar share={share} warn={share >= 0.85 || offline} />
            {names.length > 1 && <span className="text-xs break-words text-ink-muted">{names.join(" · ")}</span>}
          </li>
        );
      })}
    </ul>
  );
}
