import type { ReactNode } from "react";

/** A panel of the page: a title with its icon, what stands on the right of it, and the body. */
export function Card({
  title,
  icon,
  aside,
  tone = "plain",
  className = "",
  children,
}: {
  title: ReactNode;
  icon?: ReactNode;
  /** A link, a switch or a count at the right of the title. */
  aside?: ReactNode;
  /** "warn" borders a card whose content deserves a second look. */
  tone?: "plain" | "warn";
  className?: string;
  children?: ReactNode;
}) {
  return (
    <section
      className={`rise flex min-w-0 flex-col gap-3 rounded-lg border bg-surface p-4 ${tone === "warn" ? "border-warn" : "border-border-subtle"} ${className}`}
    >
      <header className="flex items-center gap-2">
        {icon && (
          <span aria-hidden className="shrink-0 text-accent">
            {icon}
          </span>
        )}
        <h2 className="flex min-w-0 flex-1 items-center gap-1.5 text-sm font-semibold">{title}</h2>
        {aside && <div className="shrink-0 text-xs">{aside}</div>}
      </header>
      {children}
    </section>
  );
}
