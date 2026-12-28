import { t } from "@/lib/i18n";
import { chipStyle } from "@/ui/ChipLinks";

/** The library filter of a page that lists across libraries: every one, or one of those given; a mixed library is one. */
export function LibraryChips({ libraries, value, onChange }: { libraries: readonly { id: number; name: string }[]; value: string | undefined; onChange: (library: string | undefined) => void }) {
  return (
    <div role="group" aria-label={t("globalWanted.library")} className="flex min-w-0 max-w-full gap-1.5 overflow-x-auto py-0.5 [scrollbar-width:none]">
      <button type="button" aria-pressed={!value} onClick={() => onChange(undefined)} className={chipStyle(!value)}>
        {t("globalWanted.allLibraries")}
      </button>
      {libraries.map((library) => (
        <button key={library.id} type="button" aria-pressed={value === String(library.id)} onClick={() => onChange(String(library.id))} className={chipStyle(value === String(library.id))}>
          {library.name}
        </button>
      ))}
    </div>
  );
}
