import { useIsAdministrator } from "@/lib/useAdministrator";
import { DuplicateSwitches } from "./VideoDuplicates";
import { type ReactNode, useState } from "react";
import { useNavigate, useSearch } from "@tanstack/react-router";

import { t } from "@/lib/i18n";
import { useLibraryLabel } from "@/lib/libraryLabel";
import { useCategories } from "@/lib/resources";
import { inputStyle, labelStyle } from "@/ui/form";

import { DefectsBody } from "./Defects";
import { DuplicatesBody } from "./Duplicates";
import { LibraryCheckBody } from "./LibraryCheck";
import { SimilarVideos } from "./SimilarVideos";
import { Unidentified } from "./Unidentified";

type Category = NonNullable<ReturnType<typeof useCategories>["data"]>[number];

/** The Files pages that look at libraries; each takes the library filter (`category_id`), none meaning all of them. */
export const LIBRARY_FILES_PAGES = ["unidentified", "duplicates", "defective", "findings", "tag-changes", "belongs-elsewhere"] as const;

/** The library filter of the Files checks, kept in the address so each page and a reload see the same one. */
export function LibraryFilter() {
  const navigate = useNavigate();
  const categories = useCategories();
  const label = useLibraryLabel();
  const { category_id: selected } = useSearch({ strict: false }) as { category_id?: string | number };
  return (
    <label className={`${labelStyle} px-6 pt-3`}>
      {t("files.library")}
      <select
        className={`${inputStyle} max-w-xs`}
        value={selected === undefined ? "" : String(selected)}
        onChange={(event) =>
          void navigate({ to: ".", replace: true, search: ((previous: Record<string, unknown>) => ({ ...previous, category_id: event.target.value || undefined })) as never })
        }
      >
        <option value="">{t("files.allLibraries")}</option>
        {categories.data?.filter((category) => category.library_id == null).map((category) => (
          <option key={category.id} value={category.id}>
            {label(category)}
          </option>
        ))}
      </select>
    </label>
  );
}

/** One section per library (the filtered one, else every library); a section reads its library's list only once opened. */
function PerLibrary({ render }: { render: (categoryId: string) => ReactNode }) {
  const categories = useCategories();
  const { category_id: selected } = useSearch({ strict: false }) as { category_id?: string | number };
  const heads = categories.data?.filter((category) => category.library_id == null && (selected === undefined || String(category.id) === String(selected))) ?? [];
  return (
    <div className="flex flex-col gap-3 p-6">
      {heads.map((category) => (
        <LibrarySection key={category.id} category={category} startOpen={selected !== undefined}>
          {render(String(category.id))}
        </LibrarySection>
      ))}
      {categories.data?.length === 0 && <p className="text-sm text-ink-muted">{t("renameAll.noLibrary")}</p>}
    </div>
  );
}

function LibrarySection({ category, startOpen, children }: { category: Category; startOpen: boolean; children: ReactNode }) {
  const label = useLibraryLabel();
  const [open, setOpen] = useState(startOpen);
  return (
    <details open={open} onToggle={(event) => setOpen(event.currentTarget.open)} className="rounded-lg border border-border-subtle bg-surface">
      <summary className="cursor-pointer px-4 py-2 text-sm font-medium">{label(category)}</summary>
      {open && children}
    </details>
  );
}

export function FilesUnidentified() {
  return <Unidentified />;
}

export function FilesDuplicates() {
  const { category_id: selected } = useSearch({ strict: false }) as { category_id?: string | number };
  const administrator = useIsAdministrator();
  return (
    <>
      {selected === undefined && administrator && (
        <div className="flex flex-col gap-4 px-6 pt-6">
          <DuplicateSwitches />
          <SimilarVideos scope="everywhere" />
        </div>
      )}
      <PerLibrary render={(categoryId) => <DuplicatesBody categoryId={categoryId} embedded />} />
    </>
  );
}

export function FilesDefective() {
  const { category_id: selected } = useSearch({ strict: false }) as { category_id?: string | number };
  return <DefectsBody categoryId={selected === undefined ? undefined : String(selected)} embedded />;
}

export function FilesBelongsElsewhere() {
  return <PerLibrary render={(categoryId) => <LibraryCheckBody id={Number(categoryId)} />} />;
}
