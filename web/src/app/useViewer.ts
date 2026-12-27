import { useShowCalendar } from "@/lib/interfacePreferences";
import { useDiscoverLibraries, useLibraries } from "@/lib/resources";
import { useIsAdministrator } from "@/lib/useAdministrator";
import { useTier } from "@/lib/useTier";

import type { Condition, Viewer } from "./sections";

/** Who is looking and what this installation has: what decides which pages a menu lists. */
export function useViewer(): Viewer {
  const tier = useTier();
  const administrator = useIsAdministrator();
  const [calendar] = useShowCalendar();
  const discover = (useDiscoverLibraries().data?.length ?? 0) > 0;
  const music = useLibraries().data?.some((library) => library.media_type === "music") ?? false;
  const conditions = new Set<Condition>();
  if (calendar) conditions.add("calendar");
  if (discover) conditions.add("discover");
  if (music) conditions.add("music");
  return { tier, administrator, conditions };
}
