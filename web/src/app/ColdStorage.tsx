import { useState } from "react";
import { useMutation } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { formatBytes } from "@/lib/format";
import { t } from "@/lib/i18n";
import { Button } from "@/ui/Button";
import { inputStyle } from "@/ui/form";
import { HelpTip } from "@/ui/HelpTip";

type Link = components["schemas"]["PeerLink"];
const RULES = ["cold_next", "cold_new_days", "cold_watched_days", "cold_limit_gb"] as const;

/** Keep only the hot set of a linked library here. Switching on asks for a look at what it would move first. */
export function ColdStorage({ peerId, libraryId, link, busy, onChange }: {
  peerId: number; libraryId: number; link: Link; busy: boolean; onChange: (link: Link) => void;
}) {
  const [rules, setRules] = useState({
    cold_next: link.cold_next ?? 5, cold_new_days: link.cold_new_days ?? 30,
    cold_watched_days: link.cold_watched_days ?? 7, cold_limit_gb: link.cold_limit_gb ?? 0,
  });
  const preview = useMutation({
    mutationFn: () => ok(api.GET("/peers/{id}/libraries/{library_id}/cold", {
      params: { path: { id: peerId, library_id: libraryId }, query: { category_id: link.category_id, ...rules } },
    })),
  });
  return (
    <details className="w-full text-xs">
      <summary className="cursor-pointer">{t(link.cold ? "instances.cold.on" : "instances.cold.off")}</summary>
      <div className="flex flex-col gap-2 pt-2">
        {link.cold_kept?.map((reason) => <p key={reason} className="text-warn">{t(`instances.cold.kept.${reason}`)}</p>)}
        <p className="text-ink-muted">{t("instances.cold.help")}</p>
        <div className="flex flex-wrap items-center gap-3">
          {RULES.map((rule) => (
            <span key={rule} className="flex items-center gap-1">
              <label className="flex items-center gap-1">
                {t(`instances.cold.${rule}`)}
                <input className={`${inputStyle} w-20`} type="number" min="0" value={rules[rule]}
                  onChange={(event) => { setRules({ ...rules, [rule]: Math.max(0, Number(event.target.value)) }); preview.reset(); }} />
              </label>
              <HelpTip>{t(`instances.cold.${rule}.help`)}</HelpTip>
            </span>
          ))}
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button disabled={preview.isPending} onClick={() => preview.mutate()}>{t("instances.cold.preview")}</Button>
          <Button disabled={busy || !preview.data} onClick={() => onChange({ ...link, ...rules, cold: true })}>
            {t(link.cold ? "instances.cold.save" : "instances.cold.switchOn")}
          </Button>
          {link.cold && <Button disabled={busy} onClick={() => onChange({ ...link, cold: false })}>{t("instances.cold.switchOff")}</Button>}
        </div>
        {preview.isError && <p className="text-danger">{t("instances.cold.previewFailed")}</p>}
        {preview.data && preview.data.leave.files === 0 && preview.data.kept.includes("shared_folder")
          ? <p className="text-warn">{t("instances.cold.nothingShared")}</p>
          : preview.data?.kept.map((reason) => <p key={reason} className="text-warn">{t(`instances.cold.kept.${reason}`)}</p>)}
        {preview.data && (["leave", "arrive"] as const).map((side) => (
          <div key={side}>
            <p>{t(`instances.cold.${side}`, { files: preview.data[side].files, size: formatBytes(preview.data[side].bytes) })}</p>
            {preview.data[side].titles.length > 0 && (
              <ul className="max-h-40 overflow-y-auto text-ink-muted">
                {preview.data[side].titles.map((one, index) => <li key={index}>{one.title} {one.ref} · {formatBytes(one.size)}</li>)}
              </ul>
            )}
          </div>
        ))}
      </div>
    </details>
  );
}
