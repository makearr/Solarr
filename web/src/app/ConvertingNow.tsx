import { t } from "@/lib/i18n";
import { useRunningConversions, type RunningConversion } from "@/lib/runningConversions";

/** m:ss or h:mm:ss for a whole number of seconds; a dash when unknown. */
export function clock(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds <= 0) return "-";
  const whole = Math.round(seconds);
  const hours = Math.floor(whole / 3600);
  const minutes = Math.floor((whole % 3600) / 60);
  const rest = String(whole % 60).padStart(2, "0");
  return hours > 0 ? `${hours}:${String(minutes).padStart(2, "0")}:${rest}` : `${minutes}:${rest}`;
}

/** Every running conversion with its file, library, engine, pass, share done, speed, time spent and time left, live. */
export function ConvertingNow({ title = true }: { title?: boolean }) {
  const running = useRunningConversions();
  return (
    <section aria-label={t("transcode.running.title")} className="flex flex-col gap-1 text-xs">
      {title && <h2 className="text-sm font-medium">{t("transcode.running.title")}</h2>}
      {running.length === 0 ? (
        <p className="text-ink-muted">{t("transcode.running.none")}</p>
      ) : (
        <div className="overflow-x-auto">
          <table className="w-full">
            <thead>
              <tr className="text-left text-ink-muted">
                {(["file", "library", "engine", "pass", "done", "speed", "elapsed", "left"] as const).map((column) => (
                  <th key={column} className="py-1 pr-3 font-normal">
                    {t(`transcode.running.${column}`)}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {running.map((one) => (
                <RunningRow key={one.media_object_id} one={one} />
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}

function RunningRow({ one }: { one: RunningConversion }) {
  return (
    <tr className="border-t border-border-subtle align-top">
      <td className="max-w-[24rem] truncate py-1 pr-3" title={one.path}>
        {one.path}
      </td>
      <td className="py-1 pr-3">{one.library_name}</td>
      <td className="py-1 pr-3">{one.engine}</td>
      <td className="py-1 pr-3 tabular-nums">{one.pass}</td>
      <td className="py-1 pr-3 tabular-nums">{one.total_seconds > 0 ? `${Math.floor(one.percent)}%` : "-"}</td>
      <td className="py-1 pr-3 tabular-nums">{one.speed > 0 ? `${one.speed.toFixed(one.speed < 10 ? 1 : 0)}x` : "-"}</td>
      <td className="py-1 pr-3 tabular-nums">{clock(one.elapsed_seconds)}</td>
      <td className="py-1 tabular-nums">{clock(one.eta_seconds)}</td>
    </tr>
  );
}
