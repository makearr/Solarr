import { useState } from "react";

/** Runs `adopt` during render whenever `deps` differ from the last render (and on the first), so a draft seeded from
 *  data or reset by a key is right in the same paint; an effect doing it renders the stale draft once first. */
export function useWhenChanged(deps: readonly unknown[], adopt: () => void) {
  const [seen, setSeen] = useState<readonly unknown[] | null>(null);
  if (seen === null || seen.length !== deps.length || seen.some((value, index) => !Object.is(value, deps[index]))) {
    setSeen(deps);
    adopt();
  }
}
