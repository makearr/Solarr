export type BarTone = "accent" | "ok" | "warn" | "danger" | "busy";

const TONES: Record<BarTone, string> = { accent: "bg-accent", ok: "bg-ok", warn: "bg-warn", danger: "bg-danger", busy: "bg-busy" };

/** How far something has come, as a thin rounded bar. */
export function Bar({ fraction, label, tone = "accent", className = "" }: { fraction: number; label: string; tone?: BarTone; className?: string }) {
  const percent = Math.round(Math.min(Math.max(fraction, 0), 1) * 100);
  return (
    <div
      role="progressbar"
      aria-label={label}
      aria-valuenow={percent}
      aria-valuemin={0}
      aria-valuemax={100}
      className={`h-1.5 min-w-12 overflow-hidden rounded-full bg-raised ${className}`}
    >
      <div className={`bar-fill h-full rounded-full ${TONES[tone]}`} style={{ width: `${percent}%` }} />
    </div>
  );
}
