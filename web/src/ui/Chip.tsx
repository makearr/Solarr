import type { ReactNode } from "react";

export type ChipTone = "neutral" | "accent" | "ok" | "caution" | "orange" | "warn" | "danger" | "busy";

const TONES: Record<ChipTone, string> = {
  neutral: "bg-raised text-ink-muted",
  accent: "bg-accent/15 text-accent",
  ok: "bg-ok/15 text-ok",
  caution: "bg-caution/15 text-caution",
  orange: "bg-orange/15 text-orange",
  warn: "bg-warn/15 text-warn",
  danger: "bg-danger/15 text-danger",
  busy: "bg-busy/15 text-busy",
};

/** A small rounded label: a state, a format, a count. */
export function Chip({ tone = "neutral", title, children }: { tone?: ChipTone; title?: string; children: ReactNode }) {
  return (
    <span title={title} className={`inline-flex w-fit items-center gap-1 rounded-full px-2 py-px text-xs font-medium ${TONES[tone]}`}>
      {children}
    </span>
  );
}
