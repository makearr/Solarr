import { useLibrary } from "./useLibrary";
import { useMediaTypes, type MediaTypeInfo } from "./useMediaTypes";

/** Whether the library's kind only holds what is on disk (podcasts, news): nothing is monitored, searched for or measured against a target. */
export function useUnsearched(info: MediaTypeInfo | undefined, categoryId: string | undefined): boolean {
  const kind = useLibrary(categoryId)?.kind;
  return kind !== undefined && info?.kinds?.find((one) => one.key === kind)?.unsearched === true;
}

/** The same answer for a work, from its media type's key: for the places that launch the player and have the work, not the type's info. */
export function useWorkUnsearched(mediaType: string, categoryId: string | undefined): boolean {
  return useUnsearched(useMediaTypes().find((entry) => entry.key === mediaType), categoryId);
}
