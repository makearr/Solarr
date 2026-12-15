import { useMediaTypes } from "@/lib/useMediaTypes";
import { t } from "@/lib/i18n";
import { inputStyle, labelStyle } from "@/ui/form";

/** A library's kind within its media type (TV: Series, Anime, ...); nothing for a type of one kind. "" is the first not already taken (a library's section of the type). */
export function KindSelect({ mediaType, value, onChange, taken = [] }: { mediaType: string; value: string; onChange: (kind: string) => void; taken?: readonly string[] }) {
  const kinds = (useMediaTypes().find((type) => type.key === mediaType)?.kinds ?? []).filter((kind) => !taken.includes(kind.key));
  if (kinds.length === 0) return null;
  const chosen = kinds.find((kind) => kind.key === value) ?? kinds[0]!;
  return (
    <label className={labelStyle} title={chosen.help}>
      {t("mediaServers.kind")}
      <select className={inputStyle} value={chosen.key} onChange={(event) => onChange(event.target.value)}>
        {kinds.map((kind) => (
          <option key={kind.key} value={kind.key}>
            {kind.label}
          </option>
        ))}
      </select>
    </label>
  );
}
