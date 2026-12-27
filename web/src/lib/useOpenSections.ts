import { useCallback, useState } from "react";

import { useWhenChanged } from "@/lib/useWhenChanged";

const STORAGE_KEY = "solarr.sidebar.closed";

/** Corrupt or refused storage counts as nothing remembered. */
function load(): string[] {
  try {
    const parsed: unknown = JSON.parse(localStorage.getItem(STORAGE_KEY) ?? "[]");
    return Array.isArray(parsed) ? parsed.filter((key): key is string => typeof key === "string") : [];
  } catch {
    return [];
  }
}

/** Which sidebar groups are folded away. Open is the default, so what is remembered is what was closed. */
export function useOpenGroups() {
  const [closed, setClosed] = useState<ReadonlySet<string>>(() => new Set(load()));
  const toggle = useCallback((key: string) => {
    setClosed((current) => {
      const next = new Set(current);
      if (!next.delete(key)) next.add(key);
      try {
        localStorage.setItem(STORAGE_KEY, JSON.stringify([...next]));
      } catch {
        // A browser refusing storage costs the memory of the groups, nothing more.
      }
      return next;
    });
  }, []);
  return { isOpen: (key: string) => !closed.has(key), toggle };
}

/** One library open at a time, following the address; its arrow opens another or closes it. */
export function useOpenLibrary(current: string | undefined): [string | undefined, (id: string) => void] {
  const [open, setOpen] = useState(current);
  useWhenChanged([current], () => {
    if (current !== undefined) setOpen(current);
  });
  const toggle = useCallback((id: string) => setOpen((held) => (held === id ? undefined : id)), []);
  return [open, toggle];
}
