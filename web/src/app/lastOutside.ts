export interface Outside {
  readonly path: string;
  readonly search: Record<string, unknown>;
}

let last: Outside = { path: "/", search: {} };

/** Settings has its own sidebar; its way back is the page it was entered from. */
export function rememberOutside(at: Outside): void {
  if (at.path !== "/settings" && !at.path.startsWith("/settings/")) last = at;
}

export function lastOutside(): Outside {
  return last;
}
