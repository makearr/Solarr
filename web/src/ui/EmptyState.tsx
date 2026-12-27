import type { ReactNode } from "react";

/** What a page or section shows with nothing in it: what that means, and what to do about it. */
export function EmptyState({ icon, title, hint, action }: { icon?: ReactNode; title: ReactNode; hint?: ReactNode; action?: ReactNode }) {
  return (
    <div className="flex flex-col items-center gap-2 rounded-lg border border-dashed border-border-subtle bg-surface/60 px-6 py-10 text-center">
      {icon && <span className="grid size-11 place-items-center rounded-xl bg-accent/15 text-accent">{icon}</span>}
      <p className="text-sm font-medium">{title}</p>
      {hint && <p className="max-w-md text-xs text-ink-muted">{hint}</p>}
      {action}
    </div>
  );
}
