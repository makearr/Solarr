import { DownloadFolderSection } from "./DownloadFolders";
import { t } from "@/lib/i18n";
import { useRootFolders } from "@/lib/resources";
import { PageHeader } from "@/ui/PageHeader";
import { DiskList } from "./DiskList";
import { MoveJobList } from "./Moves";
import { RootFolderSection } from "./RootFolders";

/** Storage: the disks, then every folder Solarr reads or writes, library roots and download folders on one page (user,
 *  2026-10-23), and the moves running between them. */
export function Folders() {
  const folders = useRootFolders();
  return (
    <div className="flex h-full flex-col gap-6 overflow-y-auto p-6">
      <PageHeader title={t("sections.storageGroup")} />
      {(folders.data ?? []).length > 0 && (
        <section className="rounded-lg border border-border-subtle bg-surface p-4">
          <DiskList folders={folders.data ?? []} />
        </section>
      )}
      <RootFolderSection />
      <DownloadFolderSection />
      <MoveJobList />
    </div>
  );
}
