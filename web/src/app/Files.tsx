import { useNavigate, useSearch } from "@tanstack/react-router";

import { t } from "@/lib/i18n";

import { Import } from "./Import";
import { RecycleBin } from "./RecycleBin";

export const FILES_PAGES = ["import", "recycle-bin"] as const;
export type FilesPage = (typeof FILES_PAGES)[number];

/** Manage > Files: what waits to be placed (imports that need attention) and what was deleted (the recycle bin); the tab lives in the address (`?page=`). */
export function Files() {
  const navigate = useNavigate();
  const { page } = useSearch({ strict: false }) as { page?: string };
  const active: FilesPage = FILES_PAGES.find((one) => one === page) ?? "import";
  return (
    <div className="flex h-full flex-col">
      <h1 className="sr-only">{t("files.page")}</h1>
      <nav aria-label={t("files.pages")} className="flex flex-wrap gap-x-1 border-b border-border-subtle px-6 pt-4 text-sm">
        {FILES_PAGES.map((one) => (
          <button
            key={one}
            type="button"
            aria-current={one === active ? "page" : undefined}
            onClick={() => void navigate({ to: ".", replace: true, search: { page: one } as never })}
            className={`-mb-px rounded-t-md border-b-2 px-3 py-1.5 focus-visible:outline-2 focus-visible:outline-accent ${
              one === active ? "border-accent font-medium text-ink" : "border-transparent text-ink-muted hover:text-ink"
            }`}
          >
            {t(`files.tab.${one}`)}
          </button>
        ))}
      </nav>
      <div className="min-h-0 flex-1 overflow-y-auto">
        {active === "import" && <Import />}
        {active === "recycle-bin" && <RecycleBin />}
      </div>
    </div>
  );
}
