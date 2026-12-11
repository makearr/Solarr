import type { MediaTypeInfo } from "./useMediaTypes";

/** A library's heading on a page that lists one section per category: its name, plus the kind when the type has several. */
export function sectionName(library: { name: string; kind?: string } | undefined, type: MediaTypeInfo | undefined): string {
  const name = library?.name ?? "Library";
  const kind = type?.kinds?.find((entry) => entry.key === library?.kind);
  return kind && (type?.kinds?.length ?? 0) > 1 ? `${name} ${kind.label}` : name;
}
