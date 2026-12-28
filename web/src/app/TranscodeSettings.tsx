import { useCategoryLabel } from "@/lib/libraryLabel";
import { ConvertingNow } from "./ConvertingNow";
import { useWhenChanged } from "@/lib/useWhenChanged";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useState } from "react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t, tOr } from "@/lib/i18n";
import { TRANSCODE_STATES, invalidateTranscodes } from "@/lib/transcodes";
import { Button } from "@/ui/Button";
import { DataTable } from "@/ui/DataTable";
import { ReadFailed } from "@/ui/Failed";
import { inputStyle, labelStyle } from "@/ui/form";

import { SafeModeBanner } from "./SafeModeBanner";
import { LanguagePicker } from "./LanguagePicker";
import { Card, Toggle } from "./SettingsCard";
import { formatBytes } from "@/lib/format";

type Global = components["schemas"]["TranscodeGlobalSettings"];
type Library = components["schemas"]["TranscodeLibrary"];
type LaneLimits = components["schemas"]["TranscodeLaneLimits"];

const ORDERS = ["found", "alphabetical", "largest", "smallest", "oldest", "newest", "most_over_target", "least_under_target"] as const;
/** The lanes in ceiling order: each limit counts the lanes before it, so it is at least the one before. */
const LANES = ["cpu", "gpu", "audio", "books"] as const;
const CODECS = ["h264", "hevc", "av1", "vp9"] as const;
const ENGINES = ["software", "qsv", "vaapi", "nvenc"] as const;

/** The settings and summary the Transcode tabs share; both are cached, so each tab reads them without a second request. */
function useTranscodeData() {
  const queryClient = useQueryClient();
  const settings = useQuery({ queryKey: ["transcode-settings"], queryFn: () => ok(api.GET("/settings/transcode")) });
  const summary = useQuery({ queryKey: ["transcode-summary"], queryFn: () => ok(api.GET("/transcode/summary")), refetchInterval: 15_000 });
  const saveGlobal = useMutation({
    mutationFn: (body: Global) => ok(api.PUT("/settings/transcode", { body })),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["transcode-settings"] });
      void queryClient.invalidateQueries({ queryKey: ["transcode-summary"] });
    },
  });
  return { settings, summary: summary.data, summaryError: summary.error, saveGlobal };
}

/** Transcode > Overview: the switch and how it is doing, what is converting now, the pipeline and the savings. */
export function TranscodeOverviewTab() {
  const { settings, summary: sum, summaryError, saveGlobal } = useTranscodeData();
  const global = settings.data?.global;
  const unread = settings.error ?? (sum ? null : summaryError);
  return (
    <div className="flex flex-col gap-6">
      {unread && <ReadFailed error={unread} />}
      <Card
        title={t("transcode.title")}
        help={t("transcode.help")}
        toggle={<Toggle label={t("transcode.switch")} checked={global?.enabled ?? false} disabled={!global || saveGlobal.isPending} onChange={(enabled) => global && saveGlobal.mutate({ ...global, enabled })} />}
      >
        <SafeModeBanner />
        <Banners summary={sum} />
      </Card>
      <ConvertingNow />
      {sum && <Pipeline summary={sum} />}
      {sum && <Statistics summary={sum} />}
    </div>
  );
}

/** Transcode > Settings: the libraries, the lane limits, the originals kept and the hardware. */
export function TranscodeSettingsTab() {
  const { settings, summary: sum, saveGlobal } = useTranscodeData();
  const global = settings.data?.global;
  return (
    <div className="flex flex-col gap-6">
      {settings.isError && <ReadFailed error={settings.error} />}
      {settings.data && <LibrariesCard libraries={settings.data.libraries} />}
      {global && <ParallelCard global={global} onSave={(next) => saveGlobal.mutate(next)} busy={saveGlobal.isPending} />}
      {global && <OriginalsCard global={global} held={sum?.originals_bytes ?? 0} count={sum?.originals_count ?? 0} nextExpiry={sum?.originals_next_expiry} onSave={(next) => saveGlobal.mutate(next)} busy={saveGlobal.isPending} />}
      <HardwareCard />
    </div>
  );
}

function Banners({ summary }: { summary: components["schemas"]["TranscodeSummary"] | undefined }) {
  const queryClient = useQueryClient();
  const resume = useMutation({
    mutationFn: (kind: "video" | "audio" | "comic" | "ebook") => ok(api.POST("/transcode/health/{kind}/resume", { params: { path: { kind } } })),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["transcode-summary"] }),
  });
  const labelOf = useCategoryLabel();
  if (!summary) return null;
  const warnings = summary.libraries.flatMap((library) => (library.warnings ?? []).map((warning) => ({ library, warning })));
  return (
    <div className="flex flex-col gap-2">
      {warnings.map(({ library, warning }) => (
        <p key={`${library.category_id}-${warning.code}`} role="alert" className="rounded-md border border-danger bg-danger/10 p-2 text-sm text-danger">
          {labelOf(library.category_id, library.name)}: {tOr(`transcode.warning.${warning.code}`, warning.code).replace("{value}", warning.value ?? "")}
        </p>
      ))}
      {summary.held_reason === "read_only_mode" && (
        <p role="status" className="rounded-md border border-warn p-2 text-sm">
          {t("transcode.heldReadOnly")}
        </p>
      )}
      {summary.disk_full_roots > 0 && (
        <p role="status" className="rounded-md border border-warn p-2 text-sm">
          {t("transcode.diskFull", { count: summary.disk_full_roots })}
        </p>
      )}
      {summary.health
        .filter((health) => health.mode !== "ok")
        .map((health) => (
          <p key={health.kind} role="status" className="flex flex-wrap items-center gap-3 rounded-md border border-warn p-2 text-sm">
            <span>
              {t("transcode.paused", {
                kind: health.kind === "video" ? t("transcode.lane.cpu") : health.kind === "comic" ? t("transcodeSettings.comic") : health.kind === "ebook" ? t("transcodeSettings.ebook") : t("transcode.lane.audio"),
                time: health.backoff_until ? new Date(health.backoff_until).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }) : "-",
                count: health.consecutive_failures,
                error: health.last_error ?? "",
              })}
            </span>
            <Button busy={resume.isPending} onClick={() => resume.mutate(health.kind)}>
              {t("transcode.tryNow")}
            </Button>
          </p>
        ))}
    </div>
  );
}

function Pipeline({ summary }: { summary: components["schemas"]["TranscodeSummary"] }) {
  const labelOf = useCategoryLabel();
  const queryClient = useQueryClient();
  const [asking, setAsking] = useState<number | null>(null);
  const [count, setCount] = useState<number | null>(null);
  const preview = useMutation({
    mutationFn: (categoryId: number) => ok(api.POST("/transcode/items/retry", { body: { category_id: categoryId || undefined, preview: true } })),
    onSuccess: (result, categoryId) => {
      setCount(result.count);
      setAsking(categoryId);
    },
  });
  const retry = useMutation({
    mutationFn: (categoryId: number) => ok(api.POST("/transcode/items/retry", { body: { category_id: categoryId || undefined } })),
    onSuccess: () => {
      setAsking(null);
      invalidateTranscodes(queryClient);
    },
  });
  const rows = [{ key: 0, name: t("transcode.allLibraries"), counts: summary.counts }, ...summary.libraries.map((library) => ({ key: library.category_id, name: labelOf(library.category_id, library.name), counts: library.counts }))];
  return (
    <Card title={t("transcode.pipeline")} help={t("transcode.pipelineHelp")}>
      <DataTable
        name="transcode-pipeline"
        searchPrefix="pipeline_"
        rows={rows}
        rowKey={(row) => row.key}
        columns={[
          { key: "name", header: "", width: 180, sortValue: (row) => row.name, render: (row) => row.name },
          ...TRANSCODE_STATES.map(([state, label]) => ({
            key: state,
            header: t(label),
            align: "right" as const,
            sortValue: (row: (typeof rows)[number]) => row.counts[state],
            render: (row: (typeof rows)[number]) => (
              <Link to="/transcoding/files" search={{ state, ...(row.key ? { library: String(row.key) } : {}) }} className="hover:underline">
                {row.counts[state].toLocaleString()}
              </Link>
            ),
          })),
          {
            key: "retry",
            header: "",
            width: 280,
            align: "right" as const,
            render: (row: (typeof rows)[number]) =>
              row.counts.failed + row.counts.blocked > 0 &&
              (asking === row.key ? (
                <span className="flex items-center justify-end gap-2 whitespace-normal text-xs">
                  {count === 0 ? t("transcode.retryNone") : t("transcode.retryConfirm", { count: count ?? 0 })}
                  <Button variant="primary" busy={retry.isPending} disabled={count === 0} onClick={() => retry.mutate(row.key)}>
                    {t("transcode.retryFailed")}
                  </Button>
                  <Button onClick={() => setAsking(null)}>{t("transcode.cancel")}</Button>
                </span>
              ) : (
                <Button busy={preview.isPending} onClick={() => preview.mutate(row.key)}>
                  {t("transcode.retryFailed")}
                </Button>
              )),
          },
        ]}
      />
    </Card>
  );
}

function Statistics({ summary }: { summary: components["schemas"]["TranscodeSummary"] }) {
  const labelOf = useCategoryLabel();
  return (
    <Card title={t("transcode.statistics")} help={t("transcode.statisticsHelp")}>
      <DataTable
        name="transcode-savings"
        searchPrefix="savings_"
        rows={[{ id: 0, name: t("transcode.allLibraries"), savings: summary.totals }, ...summary.libraries.map((library) => ({ id: library.category_id, name: labelOf(library.category_id, library.name), savings: library.savings }))]}
        rowKey={(row) => row.id}
        rowClassName={(row) => (row.id === 0 ? "font-medium" : "")}
        columns={[
          { key: "name", header: "", width: 180, sortValue: (row) => row.name, render: (row) => row.name },
          { key: "files", header: t("transcode.files"), align: "right", sortValue: (row) => row.savings.files, render: (row) => row.savings.files.toLocaleString() },
          { key: "original", header: t("transcode.original"), align: "right", sortValue: (row) => row.savings.original_bytes, render: (row) => formatBytes(row.savings.original_bytes) },
          { key: "result", header: t("transcode.result"), align: "right", sortValue: (row) => row.savings.result_bytes, render: (row) => formatBytes(row.savings.result_bytes) },
          { key: "saved", header: t("transcode.saved"), align: "right", sortValue: (row) => row.savings.saved_bytes, render: (row) => `${formatBytes(row.savings.saved_bytes)} (${row.savings.saved_pct} %)` },
        ]}
      />
    </Card>
  );
}

function LibrariesCard({ libraries }: { libraries: Library[] }) {
  return (
    <Card title={t("transcode.libraries")} help={t("transcode.librariesHelp")}>
      <div className="flex flex-col divide-y divide-border-subtle">
        {libraries.map((library) => (
          <LibraryRow key={library.category_id} library={library} />
        ))}
      </div>
    </Card>
  );
}

function LibraryRow({ library }: { library: Library }) {
  const labelOf = useCategoryLabel();
  const queryClient = useQueryClient();
  const [priority, setPriority] = useState(String(library.priority));
  useWhenChanged([library.priority], () => setPriority(String(library.priority)));
  const save = useMutation({
    mutationFn: (row: components["schemas"]["TranscodeLibraryRow"]) =>
      ok(api.PUT("/settings/transcode/libraries/{category_id}", { params: { path: { category_id: library.category_id } }, body: row })),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["transcode-settings"] });
      void queryClient.invalidateQueries({ queryKey: ["transcode-summary"] });
    },
  });
  const row = { enabled: library.enabled, priority: library.priority, order: library.order };
  return (
    <div className={`flex flex-wrap items-end gap-4 py-2 ${library.supported ? "" : "opacity-60"}`}>
      <div className="flex min-w-40 flex-1 flex-col">
        <span className="text-sm font-medium">{labelOf(library.category_id, library.name)}</span>
        <span className="text-xs text-ink-muted">
          {library.supported && library.target_kind === "comic" ? (
            t("transcode.comicTarget")
          ) : library.supported && library.target_id != null ? (
            <>
              {t("transcode.target")}:{" "}
              <Link to="/settings/quality" search={{ page: "targets", target: library.target_id }} className="text-accent hover:underline" title={library.target_label ? `${library.target_name ?? ""}. ${t("transcode.setupLives")}` : t("transcode.setupLives")}>
                {library.target_label || library.target_name || ""}
              </Link>
            </>
          ) : (
            t("transcode.unsupported")
          )}
        </span>
      </div>
      <Toggle label={t("transcode.libraryOn")} checked={library.enabled} disabled={!library.supported || save.isPending} onChange={(enabled) => save.mutate({ ...row, enabled })} />
      <label className={labelStyle}>
        {t("transcode.priority")}
        <input
          type="number"
          min={-100}
          max={100}
          className={`${inputStyle} w-20`}
          disabled={!library.supported}
          value={priority}
          onChange={(event) => setPriority(event.target.value)}
          onBlur={() => priority !== String(library.priority) && Number.isFinite(Number(priority)) && save.mutate({ ...row, priority: Number(priority) })}
        />
      </label>
      <label className={labelStyle}>
        {t("transcode.order")}
        <select
          className={inputStyle}
          disabled={!library.supported}
          value={library.order}
          onChange={(event) => save.mutate({ ...row, order: event.target.value as (typeof ORDERS)[number] })}
        >
          {ORDERS.map((order) => (
            <option key={order} value={order}>
              {t(`transcode.order.${order}`)}
            </option>
          ))}
        </select>
      </label>
      {library.supported && library.target_kind === "video" && (
        <div className="flex basis-full flex-wrap gap-6">
          <LanguagePicker label={t("transcode.keepAudio")} help={t("transcode.keepAudioHelp")} value={library.keep_audio} onChange={(keep_audio) => save.mutate({ ...row, keep_audio })} />
          <LanguagePicker label={t("transcode.keepSubtitles")} help={t("transcode.keepSubtitlesHelp")} value={library.keep_subtitles} onChange={(keep_subtitles) => save.mutate({ ...row, keep_subtitles })} />
        </div>
      )}
    </div>
  );
}

function LaneInputs({
  label, value, onChange, auto, onManual, onAuto,
}: { label: string; value: LaneLimits; onChange: (next: LaneLimits) => void; auto: boolean; onManual: () => void; onAuto: () => void }) {
  return (
    <div className="flex flex-wrap items-end gap-4">
      <span className="w-48 text-sm">{label}</span>
      {LANES.map((lane) => (
        <label key={lane} className={labelStyle} title={t(`transcode.lane.${lane}.help`)}>
          {t(`transcode.lane.${lane}`)}
          {auto ? (
            <input type="text" readOnly className={`${inputStyle} w-24`} value={t("transcode.auto", { count: value[lane] })} onFocus={onManual} />
          ) : (
            <input
              type="number"
              min={0}
              max={16}
              className={`${inputStyle} w-24`}
              value={value[lane]}
              onChange={(event) => onChange({ ...value, [lane]: Math.max(0, Math.min(16, Number(event.target.value) || 0)) })}
            />
          )}
        </label>
      ))}
      {!auto && (
        <button type="button" className="text-xs text-accent underline" onClick={onAuto}>
          {t("transcode.followHardware")}
        </button>
      )}
    </div>
  );
}

function ParallelCard({ global, onSave, busy }: { global: Global; onSave: (next: Global) => void; busy: boolean }) {
  const [parallel, setParallel] = useState(global.parallel);
  const [playing, setPlaying] = useState(global.playback_parallel);
  const [parallelAuto, setParallelAuto] = useState(global.parallel_auto);
  const [playingAuto, setPlayingAuto] = useState(global.playback_parallel_auto);
  useWhenChanged([global.parallel, global.playback_parallel, global.parallel_auto, global.playback_parallel_auto], () => {
    setParallel(global.parallel);
    setPlaying(global.playback_parallel);
    setParallelAuto(global.parallel_auto);
    setPlayingAuto(global.playback_parallel_auto);
  });
  return (
    <Card title={t("transcode.parallel")} help={t("transcode.parallelHelp")}>
      <LaneInputs
        label={t("transcode.normally")} value={parallel} onChange={setParallel} auto={parallelAuto}
        onManual={() => setParallelAuto(false)} onAuto={() => { setParallelAuto(true); setParallel(global.parallel); }}
      />
      <LaneInputs
        label={t("transcode.whileWatching")} value={playing} onChange={setPlaying} auto={playingAuto}
        onManual={() => setPlayingAuto(false)} onAuto={() => { setPlayingAuto(true); setPlaying(global.playback_parallel); }}
      />
      <div>
        <Button
          variant="primary"
          busy={busy}
          onClick={() => onSave({ ...global, parallel, playback_parallel: playing, parallel_auto: parallelAuto, playback_parallel_auto: playingAuto })}
        >
          {t("transcode.save")}
        </Button>
      </div>
    </Card>
  );
}

function OriginalsCard({ global, held, count, nextExpiry, onSave, busy }: { global: Global; held: number; count: number; nextExpiry: string | undefined; onSave: (next: Global) => void; busy: boolean }) {
  const [days, setDays] = useState(String(global.originals_retain_days));
  const [cap, setCap] = useState(String(global.originals_cap_gb));
  useWhenChanged([global.originals_retain_days, global.originals_cap_gb], () => {
    setDays(String(global.originals_retain_days));
    setCap(String(global.originals_cap_gb));
  });
  return (
    <Card title={t("transcode.originals")} help={[t("transcode.originalsHelp", { size: formatBytes(held) }), nextExpiry ? t("transcode.originalsNext", { count, date: new Date(nextExpiry).toLocaleDateString() }) : ""].filter(Boolean).join(" ")}>
      <div className="flex flex-wrap items-end gap-4">
        <label className={labelStyle}>
          {t("transcode.retainDays")}
          <input type="number" min={0} max={3650} className={`${inputStyle} w-28`} value={days} onChange={(event) => setDays(event.target.value)} />
        </label>
        <label className={labelStyle}>
          {t("transcode.capGb")}
          <input type="number" min={0} className={`${inputStyle} w-28`} value={cap} onChange={(event) => setCap(event.target.value)} />
        </label>
        <Button
          variant="primary"
          busy={busy}
          onClick={() => onSave({ ...global, originals_retain_days: Math.max(0, Math.round(Number(days) || 0)), originals_cap_gb: Math.max(0, Math.round(Number(cap) || 0)) })}
        >
          {t("transcode.save")}
        </Button>
      </div>
    </Card>
  );
}

function HardwareCard() {
  const queryClient = useQueryClient();
  const hardware = useQuery({ queryKey: ["transcode-hardware"], queryFn: () => ok(api.GET("/transcode/hardware")) });
  const detect = useMutation({
    mutationFn: () => ok(api.POST("/transcode/hardware/detect")),
    onSuccess: (data) => queryClient.setQueryData(["transcode-hardware"], data),
  });
  const data = hardware.data;
  const row = (engine: (typeof ENGINES)[number], codec: (typeof CODECS)[number]) => data?.encoders.find((one) => one.engine === engine && one.codec === codec);
  return (
    <Card title={t("transcode.hardware")} help={t("transcode.hardwareHelp")}>
      {hardware.isError && <ReadFailed error={hardware.error} />}
      {data && !data.ffmpeg_available && <p className="text-sm text-danger">{t("transcode.noFfmpeg")}</p>}
      {data?.ffmpeg_available && <p className="text-xs text-ink-muted">{t("transcode.ffmpeg", { version: data.ffmpeg_version })}</p>}
      {data && <p className="text-xs text-ink-muted">{t("transcode.cores", { count: data.cpu_cores })}</p>}
      {data?.capabilities
        .filter((capability) => capability.accel !== "software")
        .map((capability) => (
          <p key={capability.accel} className="text-xs text-ink-muted">
            {capability.accel.toUpperCase()}: {capability.model ?? capability.name ?? ""} {capability.device ?? ""} {capability.working ? "" : `(${capability.detail ?? t("transcode.unavailable")})`}
            {capability.working && (
              <>
                {" "}
                {capability.encode_engines !== undefined ? t("transcode.engines", { encode: capability.encode_engines, decode: capability.decode_engines ?? 0 }) : t("transcode.enginesUnknown")}
              </>
            )}
          </p>
        ))}
      <DataTable
        name="transcode-hardware"
        searchPrefix="hardware_"
        rows={[...ENGINES]}
        rowKey={(engine) => engine}
        columns={[
          { key: "engine", header: t("transcode.engine"), sortValue: (engine) => engine, render: (engine) => engine },
          ...CODECS.map((codec) => ({
            key: codec,
            header: codec.toUpperCase(),
            render: (engine: (typeof ENGINES)[number]) => {
              const support = row(engine, codec);
              return support?.working ? (
                <span className="text-xs text-ok">
                  ✓ {support.ten_bit ? t("transcode.tenBit") : ""} {support.lookahead ? t("transcode.lookahead") : ""}
                </span>
              ) : (
                <span className="text-xs text-ink-muted">{support?.detail ?? t("transcode.unavailable")}</span>
              );
            },
          })),
        ]}
      />
      <div>
        <Button busy={detect.isPending} onClick={() => detect.mutate()}>
          {t("transcode.detect")}
        </Button>
      </div>
    </Card>
  );
}
