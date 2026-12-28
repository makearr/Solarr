import { useLibraries } from "./resources";
import { useMediaTypes, type MediaTypeInfo } from "./useMediaTypes";

interface Named {
  id: number;
  name: string;
  media_type?: string;
  kind?: string;
  library_id?: number | null;
}

/** What a member of a library is called: its kind where the type has several (a section), else the type's works. */
function sectionName(info: MediaTypeInfo | undefined, mediaType: string, kind: string | undefined, sections: boolean): string {
  const named = info?.kinds?.find((entry) => entry.key === kind && kind !== undefined);
  return sections && named ? named.label : (info?.work.many ?? mediaType);
}

/** A member's name among its library's members: its kind where the library holds several of its type, else the type's works. */
export function memberLabel(info: MediaTypeInfo | undefined, member: Named, members: readonly Named[]): string {
  const mediaType = member.media_type ?? "";
  return sectionName(info, mediaType, member.kind, members.filter((other) => other.media_type === member.media_type).length > 1);
}

function hasSections(libraries: readonly { id: number; media_type: string; library_id?: number }[], head: number, mediaType: string): boolean {
  return libraries.filter((library) => (library.id === head || library.library_id === head) && library.media_type === mediaType).length > 1;
}

/** A library's name as a list of every kind shows it: each type of a mixed library named ("Anime · Movies"). */
export function useLibraryLabel(): (entry: Named) => string {
  const libraries = useLibraries().data ?? [];
  const mediaTypes = useMediaTypes();
  const mixed = new Set(libraries.flatMap((library) => (library.library_id != null ? [library.library_id] : [])));
  return (entry) => {
    const known = libraries.find((library) => library.id === entry.id);
    const head = entry.library_id ?? known?.library_id ?? entry.id;
    if (!mixed.has(head)) return entry.name;
    const mediaType = entry.media_type ?? known?.media_type ?? "";
    return `${entry.name} · ${sectionName(mediaTypes.find((info) => info.key === mediaType), mediaType, entry.kind ?? known?.kind, hasSections(libraries, head, mediaType))}`;
  };
}

/** The same name for a category the server only names by its type, so a section reads by its kind ("Adult · Scenes"). */
export function useCategoryLabel(): (categoryId: number, fallback: string) => string {
  const libraries = useLibraries().data ?? [];
  const label = useLibraryLabel();
  return (categoryId, fallback) => {
    const known = libraries.find((library) => library.id === categoryId);
    return known ? label(known) : fallback;
  };
}

/** The media types of the library categoryId belongs to, its first first, each with its category and works' name; one
 *  entry for a library of one type. */
export function useLibraryKinds(categoryId: string | undefined): { libraryId: string | undefined; kinds: { categoryId: string; label: string }[] } {
  const libraries = useLibraries().data ?? [];
  const mediaTypes = useMediaTypes();
  const entry = libraries.find((library) => String(library.id) === categoryId);
  if (!entry) return { libraryId: categoryId, kinds: [] };
  const head = entry.library_id ?? entry.id;
  const kinds = libraries
    .filter((library) => library.id === head || library.library_id === head)
    .map((library, _index, members) => ({
      categoryId: String(library.id),
      label: sectionName(mediaTypes.find((info) => info.key === library.media_type), library.media_type, library.kind, members.filter((other) => other.media_type === library.media_type).length > 1),
    }));
  return { libraryId: String(head), kinds };
}

/** A level's name in English singular, for a count of one where the type gives no word of its own: "Seasons" is one "season". */
function singularOf(label: string): string {
  const lower = label.toLowerCase();
  if (lower === "series" || lower === "cast" || !lower.endsWith("s")) return lower;
  return lower.endsWith("ies") ? `${lower.slice(0, -3)}y` : lower.slice(0, -1);
}

/** What a level's count is a count of: the media type's own word for its works at the works level, else the level's name, in the form the count asks for. */
export function levelNoun(count: number, level: { label: string; entity: string }, info: MediaTypeInfo | undefined): string {
  if (count !== 1) return level.label.toLowerCase();
  return level.entity === "work" && info?.work.one ? info.work.one.toLowerCase() : singularOf(level.label);
}
