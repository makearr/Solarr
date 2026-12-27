import { useParams } from "@tanstack/react-router";

import { t } from "@/lib/i18n";
import { useLibrary } from "@/lib/useLibrary";
import { PageHeader } from "@/ui/PageHeader";

import { LibraryFolders } from "./LibraryFolders";

/** A library's root folders, as a page of its settings. */
export function LibraryConfigFolders() {
  const { categoryId } = useParams({ strict: false }) as { categoryId: string };
  const library = useLibrary(categoryId);
  return (
    <div className="flex h-full flex-col gap-4 overflow-y-auto p-6">
      <PageHeader title={t("libraryFolders.folders")} />
      {library && <LibraryFolders category={library} />}
    </div>
  );
}
