import { useQuery } from "@tanstack/react-query";
import { useNavigate, useSearch } from "@tanstack/react-router";

import { api, ok } from "@/api/client";
import { t } from "@/lib/i18n";

import { FilesBelongsElsewhere, FilesDefective, FilesDuplicates, FilesUnidentified, LIBRARY_FILES_PAGES, LibraryFilter } from "./FilesChecks";
import { Findings } from "./Findings";
import { Import } from "./Import";
import { RecycleBin } from "./RecycleBin";
import { TagChanges } from "./TagChanges";

export const FILES_PAGES = ["import", "unidentified", "duplicates", "defective", "findings", "tag-changes", "belongs-elsewhere", "recycle-bin"] as const;
export type FilesPage = (typeof FILES_PAGES)[number];

/** Manage > Files: what waits to be placed (imports, unidentified files), what the libraries hold wrongly (duplicates, defective files, files that belong elsewhere) and what was deleted (the recycle bin); the tab lives in the address (`?page=`), the library filter of the checks beside it (`category_id`). */
export function Files() {
  const navigate = useNavigate();
  const { page, category_id: categoryId } = useSearch({ strict: false }) as { page?: string; category_id?: string | number };
  const active: FilesPage = FILES_PAGES.find((one) => one === page) ?? "import";
  // From the counters the housekeeping sweep keeps, never a live count; a check not counted yet shows no figure.
  const counts = useQuery({
    queryKey: ["files-counts", categoryId ?? "all"],
    staleTime: 30_000,
    retry: false,
    queryFn: () => ok(api.GET("/library/files-counts", { params: { query: { category_id: categoryId === undefined ? undefined : Number(categoryId) } } })),
  });
  const problems = useQuery({
    queryKey: ["findings", "summary", categoryId ?? "all"],
    staleTime: 30_000,
    retry: false,
    queryFn: () => ok(api.GET("/library/findings/summary", { params: { query: { category_id: categoryId === undefined ? undefined : Number(categoryId) } } })),
  });
  const figure: Partial<Record<FilesPage, number | undefined>> = {
    unidentified: counts.data?.unidentified,
    duplicates: counts.data?.duplicates,
    defective: counts.data?.defective,
    "belongs-elsewhere": counts.data?.belongs_elsewhere,
    findings: problems.data?.total,
  };
  return (
    <div className="flex h-full flex-col">
      <h1 className="sr-only">{t("files.page")}</h1>
      <nav aria-label={t("files.pages")} className="flex flex-wrap gap-x-1 border-b border-border-subtle px-6 pt-4 text-sm">
        {FILES_PAGES.map((one) => (
          <button
            key={one}
            type="button"
            aria-current={one === active ? "page" : undefined}
            onClick={() => void navigate({ to: ".", replace: true, search: { page: one, category_id: LIBRARY_FILES_PAGES.some((check) => check === one) ? categoryId : undefined } as never })}
            className={`-mb-px rounded-t-md border-b-2 px-3 py-1.5 focus-visible:outline-2 focus-visible:outline-accent ${
              one === active ? "border-accent font-medium text-ink" : "border-transparent text-ink-muted hover:text-ink"
            }`}
          >
            {t(`files.tab.${one}`)}
            {figure[one] !== undefined && <span className="ml-1.5 rounded-full bg-border-subtle px-1.5 text-xs tabular-nums text-ink-muted">{figure[one]}</span>}
          </button>
        ))}
      </nav>
      {LIBRARY_FILES_PAGES.some((check) => check === active) && <LibraryFilter />}
      <div className="min-h-0 flex-1 overflow-y-auto">
        {active === "import" && <Import />}
        {active === "unidentified" && <FilesUnidentified />}
        {active === "duplicates" && <FilesDuplicates />}
        {active === "defective" && <FilesDefective />}
        {active === "findings" && <Findings />}
        {active === "tag-changes" && <TagChanges />}
        {active === "belongs-elsewhere" && <FilesBelongsElsewhere />}
        {active === "recycle-bin" && <RecycleBin />}
      </div>
    </div>
  );
}
