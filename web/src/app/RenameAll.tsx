import { useState } from "react";

import { PageHeader } from "@/ui/PageHeader";
import { useLibraryLabel } from "@/lib/libraryLabel";
import { useCategories } from "@/lib/resources";
import { Button } from "@/ui/Button";
import { ReadFailed } from "@/ui/Failed";
import { t } from "@/lib/i18n";

import { RenamePlanner } from "./RenamePlanner";

/** Every library's files named as its naming says: a preview of what would change, library by library, then the rename. */
export function RenameAll() {
  const categories = useCategories();
  const label = useLibraryLabel();
  const [previews, setPreviews] = useState(0);
  return (
    <div className="h-full overflow-y-auto">
      <div className="mx-auto flex max-w-4xl flex-col gap-4 p-6">
        <div className="flex flex-wrap items-center gap-3">
          <PageHeader title={t("pageTitle.renameFiles")} />
          <Button className="ml-auto" onClick={() => setPreviews(previews + 1)}>
            {t("renameAll.previewEveryLibrary")}
          </Button>
        </div>
        <p className="max-w-2xl text-xs text-ink-muted">
          {t("renameAll.bringsTheFilesOfYour")}
        </p>
        {categories.isError && !categories.data && <ReadFailed error={categories.error} />}
        {categories.data?.map((category) => (
          <section key={`${category.id}-${previews}`} className="rounded-lg border border-border-subtle bg-surface p-4">
            <RenamePlanner title={<h2 className="text-sm font-medium">{label(category)}</h2>} categoryId={category.id} previewAtOnce={previews > 0} />
          </section>
        ))}
        {categories.data?.length === 0 && <p className="text-sm text-ink-muted">{t("renameAll.noLibrary")}</p>}
      </div>
    </div>
  );
}
