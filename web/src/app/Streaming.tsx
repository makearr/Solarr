import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { t } from "@/lib/i18n";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { Button } from "@/ui/Button";
import { ReadFailed } from "@/ui/Failed";
import { inputStyle } from "@/ui/form";

import { Card, SaveBar, SettingRow, Switch } from "./SettingsCard";

type StreamingReport = components["schemas"]["StreamingReport"];
type StreamingSettings = components["schemas"]["StreamingSettings"];

const HARDWARE: Record<StreamingSettings["hardware"], string> = {
  auto: t("diskSettings.automatic"),
  software: t("streaming.processorOnly"),
  vaapi: t("streaming.vaapiIntelAndAmd"),
  qsv: t("transcode.setup.engine.qsv"),
  nvenc: t("transcode.setup.engine.nvenc"),
};

/** The built-in player's server-side conversion: whether it is on, which encoder it uses (detected, or chosen here)
 *  and how much it may take. */
export function Streaming() {
  const queryClient = useQueryClient();
  const report = useQuery({ queryKey: ["streaming"], queryFn: () => ok(api.GET("/streaming")) });
  const store = (data: StreamingReport) => queryClient.setQueryData(["streaming"], data);

  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (body: StreamingSettings) => ok(api.PATCH("/streaming", { body })),
    onSuccess: store,
  });
  const detect = useMutation({ mutationFn: () => ok(api.POST("/streaming/detect")), onSuccess: store });

  if (!report.data) return report.isError ? <ReadFailed error={report.error} /> : null;
  return (
    <StreamingForm
      key={JSON.stringify(report.data.settings)}
      report={report.data}
      busy={save.isPending}
      error={save.isError ? t("streaming.refused") : null}
      onSave={(body) => save.mutate(body)}
      detecting={detect.isPending}
      onDetect={() => detect.mutate()}
    />
  );
}

function StreamingForm({
  report,
  busy,
  error,
  onSave,
  detecting,
  onDetect,
}: {
  report: StreamingReport;
  busy: boolean;
  error: string | null;
  onSave: (body: StreamingSettings) => void;
  detecting: boolean;
  onDetect: () => void;
}) {
  const saved = report.settings;
  const [draft, setDraft] = useState<StreamingSettings>(saved);
  const dirty = JSON.stringify(draft) !== JSON.stringify(saved);
  const set = (change: Partial<StreamingSettings>) => setDraft({ ...draft, ...change });
  const effective = report.effective;

  return (
    <form
      className="settings-grid"
      onSubmit={(event) => {
        event.preventDefault();
        onSave({ ...draft, device: draft.device?.trim() || undefined });
      }}
    >
      <Card
        title={t("streaming.converting")}
        help={t("streaming.filesTheBrowserCannotPlay")}
      >
        <SettingRow label={t("streaming.convertOnTheServer")} help={report.ffmpeg_available ? undefined : t("streaming.ffmpegIsNotInstalledSoNothing")}>
          <Switch label={t("streaming.convertOnTheServer")} checked={draft.transcode_enabled} onChange={(value) => set({ transcode_enabled: value })} />
        </SettingRow>
        <SettingRow label={t("streaming.conversionsAtOnce")} help={t("streaming.aFurtherOneIsRefused")}>
          <input type="number" min={1} max={32} className={`${inputStyle} w-24`} value={draft.max_sessions}
            onChange={(event) => set({ max_sessions: Number(event.target.value) })} />
        </SettingRow>
        <SettingRow label={t("streaming.largestPictureHeight")} help={t("streaming.tallerVideoIsScaledDown")}>
          <input type="number" min={0} max={4320} className={`${inputStyle} w-24`} value={draft.max_height}
            onChange={(event) => set({ max_height: Number(event.target.value) })} />
        </SettingRow>
        <SettingRow label={t("streaming.fallbackVideoBitrateKbitS")} help={t("streaming.forAConvertedOriginal")}>
          <input type="number" min={200} max={100000} step={500} className={`${inputStyle} w-24`} value={draft.video_kbps}
            onChange={(event) => set({ video_kbps: Number(event.target.value) })} />
        </SettingRow>
      </Card>

      <Card
        title={t("streaming.hardware")}
        help={t("streaming.encodingOnAGpu")}
      >
        <SettingRow label={t("transcode.setup.encoder")}>
          <select className={inputStyle} value={draft.hardware}
            onChange={(event) => set({ hardware: event.target.value as StreamingSettings["hardware"] })}>
            {Object.entries(HARDWARE).map(([value, label]) => (
              <option key={value} value={value}>{label}</option>
            ))}
          </select>
        </SettingRow>
        <SettingRow label={t("streaming.renderDevice")} help={t("streaming.emptyTakesTheOneFound")}>
          <input type="text" placeholder="/dev/dri/renderD128" className={`${inputStyle} w-56 font-mono`} value={draft.device ?? ""}
            onChange={(event) => set({ device: event.target.value })} />
        </SettingRow>
        <div className="flex flex-col gap-1 border-t border-border-subtle pt-3 text-sm" aria-live="polite">
          <p>
            {t("streaming.inUse")}{" "}
            <strong>{effective.accel === "software" ? t("streaming.theProcessor") : `${effective.accel.toUpperCase()}${effective.device ? ` on ${effective.device}` : ""}`}</strong>
            {report.active_sessions > 0 && t("streaming.convertingNow", { active_sessions: report.active_sessions })}
          </p>
          {effective.note && <p className="text-xs text-warn">{effective.note}</p>}
          {report.detected.length === 0 ? (
            <p className="text-xs text-ink-muted">
              {t("streaming.noGraphicsEncoderWasFound")}{" "}
              <code>{t("streaming.deviceDevDri")}</code>).</p>
          ) : (
            <ul className="text-xs text-ink-muted">
              {report.detected.map((found) => (
                <li key={`${found.accel}-${found.device ?? ""}`}>
                  {found.name ?? t("systemStatistics.gaugeGpu")} · {found.accel.toUpperCase()}{found.device ? ` · ${found.device}` : ""} ·{" "}
                  <span className={found.working ? "text-ok" : "text-danger"}>{found.working ? t("streaming.works") : t("streaming.doesNotWork", { value: found.detail ? `: ${found.detail}` : "" })}</span>
                </li>
              ))}
            </ul>
          )}
          <div>
            <Button busy={detecting} busyLabel="Looking…" onClick={onDetect}>{t("transcode.detect")}</Button>
          </div>
        </div>
      </Card>
      <SaveBar dirty={dirty} busy={busy} onSave={() => onSave({ ...draft, device: draft.device?.trim() || undefined })} onUndo={() => setDraft(saved)} error={error} />
    </form>
  );
}
