import { useLibrary } from "./useLibrary";
import type { MediaTypeInfo } from "./useMediaTypes";

/** Whether the library's kind only holds what is on disk (podcasts, news): nothing is monitored, searched for or measured against a target. */
export function useUnsearched(info: MediaTypeInfo | undefined, categoryId: string | undefined): boolean {
  const kind = useLibrary(categoryId)?.kind;
  return kind !== undefined && info?.kinds?.find((one) => one.key === kind)?.unsearched === true;
}
