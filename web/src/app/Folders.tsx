import { DownloadFolderSection } from "./DownloadFolders";
import { t } from "@/lib/i18n";
import { PageHeader } from "@/ui/PageHeader";
import { MoveJobList } from "./Moves";
import { RootFolderSection } from "./RootFolders";

/** Storage -> Folders: every folder Solarr reads or writes, library roots and download folders on one page (user,
 *  2026-10-23), then the moves running between them. */
export function Folders() {
  return (
    <div className="mx-auto flex h-full max-w-4xl flex-col gap-6 overflow-y-auto p-6">
      <PageHeader title={t("libraryFolders.folders")} />
      <RootFolderSection />
      <DownloadFolderSection />
      <MoveJobList />
    </div>
  );
}
