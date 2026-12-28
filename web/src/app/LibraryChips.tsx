import { t } from "@/lib/i18n";
import { useLibraryLabel } from "@/lib/libraryLabel";
import type { LibraryEntry } from "@/lib/resources";
import { chipStyle } from "@/ui/ChipLinks";

/** The library filter of a page that lists across libraries: every one, or one of those given. */
export function LibraryChips({ libraries, value, onChange }: { libraries: readonly LibraryEntry[]; value: string | undefined; onChange: (library: string | undefined) => void }) {
  const libraryLabel = useLibraryLabel();
  return (
    <div role="group" aria-label={t("globalWanted.library")} className="flex gap-1.5 overflow-x-auto py-0.5 [scrollbar-width:none]">
      <button type="button" aria-pressed={!value} onClick={() => onChange(undefined)} className={chipStyle(!value)}>
        {t("globalWanted.allLibraries")}
      </button>
      {libraries.map((library) => (
        <button key={library.id} type="button" aria-pressed={value === String(library.id)} onClick={() => onChange(String(library.id))} className={chipStyle(value === String(library.id))}>
          {libraryLabel(library)}
        </button>
      ))}
    </div>
  );
}
