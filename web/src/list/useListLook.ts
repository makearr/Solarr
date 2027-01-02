import { useState } from "react";

import { useDensityScale, scaleOf } from "@/lib/density";
import { usePreference } from "@/lib/usePreference";
import { useCustomize, type Customizing } from "@/ui/Customize";

import { DEFAULT_LOOK, lookOf, withLook, type ListLook, type LookScope, type LookView, type StoredLooks } from "./look";

export interface LookDraft {
  readonly look: ListLook;
  readonly everywhere: boolean;
}

export interface ListLooking {
  readonly look: ListLook;
  /** What a row height or poster width is multiplied by. */
  readonly scale: number;
  readonly customize: Customizing<LookDraft>;
  readonly reset: () => void;
  readonly loaded: boolean;
}

/** One list's look, as saved or as being edited. */
export function useListLook(scope: LookScope): ListLooking {
  const [stored, save, loaded] = usePreference<StoredLooks | null>(`list.look.${scope.kind}`, null);
  const [posters] = usePreference<Partial<ListLook> | null>("posters.options", null);
  const appScale = useDensityScale();
  const legacy = posters ?? {};
  const customize = useCustomize<LookDraft>({ look: lookOf(stored, scope.id, legacy), everywhere: false }, (draft) => save(withLook(stored, scope.id, draft.look, draft.everywhere, legacy)));
  const { look, everywhere } = customize.value;
  return {
    look,
    scale: look.density === "app" ? appScale : scaleOf(look.density),
    customize,
    reset: () => customize.change({ look: DEFAULT_LOOK, everywhere }),
    loaded,
  };
}

/** The view a list shows: the fixed default, unless switched for this visit; with "as last left", the remembered one. */
export function useListView(looking: ListLooking, scope: LookScope, last: LookView, remember: (view: LookView) => void): [LookView, (view: LookView) => void] {
  const [visit, setVisit] = useState<{ key: string; view: LookView }>();
  const key = `${scope.kind}@${scope.id}`;
  const fixed = looking.look.view;
  // While editing, the chosen default shows, not what was switched to before.
  const switched = !looking.customize.editing && visit?.key === key ? visit.view : undefined;
  const view = switched ?? (fixed === "last" ? last : fixed);
  return [view, (next) => (fixed === "last" ? remember(next) : setVisit({ key, view: next }))];
}
