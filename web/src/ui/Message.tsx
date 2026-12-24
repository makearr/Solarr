import type { ReactNode } from "react";

/** A muted line in place of content: loading, empty, or could not be read. */
export function Message({ children }: { children: ReactNode }) {
  return <p className="text-sm text-ink-muted">{children}</p>;
}

/** The same line where it stands for a whole page. */
export function PageMessage({ children }: { children: ReactNode }) {
  return <p className="p-6 text-sm text-ink-muted">{children}</p>;
}

/** The same line inside a panel or a row. */
export function PanelMessage({ children }: { children: ReactNode }) {
  return <p className="p-3 text-xs text-ink-muted">{children}</p>;
}
