import { useSearch } from "@tanstack/react-router";
import { t } from "@/lib/i18n";
import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Plus } from "lucide-react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { TARGET_FAMILIES, targetSpecs, targetTitle } from "@/lib/targetDisplay";
import { Button } from "@/ui/Button";
import { ReadFailed } from "@/ui/Failed";
import { RemoveButton } from "@/ui/RemoveButton";
import { ReplaceOnRemove } from "@/ui/ReplaceOnRemove";
import { inputStyle } from "@/ui/form";

import { applyProfile } from "@/lib/targetProfile";

import { LanguagePicker } from "./LanguagePicker";
import { TranscodeSetupForm } from "./TranscodeSetupForm";
import { Card } from "./SettingsCard";

type QualityTarget = components["schemas"]["QualityTarget"];

const smallButton = "rounded-md border border-border-subtle px-2.5 py-1 text-xs text-ink-muted hover:text-ink";

const AUDIO_MEDIA = new Set(["music", "spoken"]);

// ffprobe's own codec names, which is what the probe measures files by.
export const AUDIO_CODECS = ["aac", "mp3", "opus", "vorbis", "flac", "alac"] as const;
const LOSSLESS = new Set(["flac", "alac"]);
const AUDIO_FILE_TYPES: [string, string][] = [["m4a", ".m4a"], ["m4b", ".m4b"], ["mp3", ".mp3"], ["opus", ".opus"], ["ogg", ".ogg"], ["flac", ".flac"]];
const DOCUMENT_FILE_TYPES: [string, string][] = [["epub", "EPUB (.epub)"], ["pdf", "PDF (.pdf)"], ["azw3", "Kindle (.azw3)"], ["mobi", "Mobi (.mobi)"], ["cbz", t("qualityTargets.comicArchiveCbz")], ["cbr", t("qualityTargets.comicArchiveCbr")], ["cb7", t("qualityTargets.comicArchiveCb7")], ["cbt", t("qualityTargets.comicArchiveCbt")]];
const COMIC_CONTAINERS = new Set(["cbz", "cbr", "cb7", "cbt"]);
const PAGE_FORMATS = ["jpg", "png", "webp", "avif"];

/** "3056 x 1988" in either order as long and short edge; undefined when it is not two numbers. */
export function parsePageSize(text: string): { long: number; short: number } | undefined {
  const match = /^\s*(\d{2,5})\s*[x\u00d7*]\s*(\d{2,5})\s*$/i.exec(text);
  if (!match) return undefined;
  const [a, b] = [Number(match[1]), Number(match[2])];
  return { long: Math.max(a, b), short: Math.min(a, b) };
}
const DOCUMENT_MEDIA = new Set(["book"]);
export const ENCODER_PRESETS = ["ultrafast", "superfast", "veryfast", "faster", "fast", "medium", "slow", "slower", "veryslow"] as const;
export const ENCODER_TUNES = ["animation", "grain", "film", "stillimage", "fastdecode", "zerolatency"] as const;
const AUDIO_CHANNEL_LAYOUTS = ["1.0", "2.0"] as const;
const SAMPLE_RATES: [number, string][] = [[44100, "44.1 kHz"], [48000, "48 kHz"], [88200, "88.2 kHz"], [96000, "96 kHz"], [192000, "192 kHz"]];

const CODEC_LABEL: Record<string, string> = { aac: t("qualityProfileEditor.aac"), ac3: "AC3", eac3: "E-AC3", mp3: "MP3", flac: t("qualityProfileEditor.flac"), vorbis: t("qualityProfileEditor.vorbis"), opus: t("qualityProfileEditor.opus"), alac: t("qualityProfileEditor.alac"), dts: t("qualityProfileEditor.dts"), truehd: t("qualityProfileEditor.truehd") };
const CHANNEL_WORD: Record<string, string> = { "1.0": t("qualityTargets.mono"), "2.0": t("qualityTargets.stereo") };
const VIDEO_CODEC_LABEL: Record<string, string> = { h265: "H.265", h264: "H.264", av1: "AV1", vp9: "VP9", mpeg2: "MPEG-2" };

/** A name from the specs, the way the shipped presets are named, so a changed number can be renamed in one click. */
export function nameFromSpecs(target: QualityTarget): string {
  const sound = (): string => {
    const codec = CODEC_LABEL[target.audio_codec] ?? target.audio_codec.toUpperCase();
    const channels = target.audio_channels ? (CHANNEL_WORD[target.audio_channels] ?? target.audio_channels) : "";
    return [codec, channels].filter(Boolean).join(" ");
  };
  if (DOCUMENT_MEDIA.has(target.media_type ?? "")) {
    const pages = target.page_long && target.page_short ? ` (${target.page_long} x ${target.page_short})` : "";
    return `${(target.container ?? "").toUpperCase()}${pages}`;
  }
  if (AUDIO_MEDIA.has(target.media_type ?? "")) {
    const rate = target.sample_rate_hz ? `${target.sample_rate_hz / 1000} kHz` : "";
    const depth = target.bit_depth ? `${target.bit_depth}-bit` : "";
    const rateOfBits = target.bitrate_kbps ? `${target.bitrate_kbps} kbit/s` : "";
    return [sound(), rate, depth, rateOfBits, (target.container ?? "").toUpperCase(), target.chapters ? "chapters" : ""].filter(Boolean).join(", ");
  }
  const fps = target.frame_rate ? `${target.frame_rate} fps` : target.max_frame_rate ? `source fps (max ${target.max_frame_rate})` : "source fps";
  const codec = [VIDEO_CODEC_LABEL[target.video_codec ?? ""] ?? target.video_codec?.toUpperCase(), target.bit_depth === 10 ? "10-bit" : ""].filter(Boolean).join(" ");
  const rate = [target.video_bitrate_kbps ? `${target.video_bitrate_kbps.toLocaleString("en-US")} kbit/s` : "", target.crf ? `CRF ${target.crf}` : ""].filter(Boolean).join(" or ");
  const audio = [sound(), target.audio_bitrate_kbps ? `${target.audio_bitrate_kbps} kbit/s` : ""].filter(Boolean).join(" ");
  return [target.resolution, fps, codec, (target.container ?? "").toUpperCase(), audio, rate, target.encoder_preset].filter(Boolean).join(", ");
}
const VIDEO_FILE_TYPES: [string, string][] = [
  ["mkv", "Matroska (.mkv)"], ["mp4", "MP4 (.mp4, .m4v)"], ["avi", "AVI (.avi)"], ["wmv", "Windows Media (.wmv)"], ["mpeg", "MPEG (.mpg, .mpeg)"],
  ["mov", "QuickTime (.mov)"], ["ts", t("qualityTargets.transportStreamTsM2ts")], ["webm", "WebM (.webm)"], ["flv", t("qualityTargets.flashVideoFlv")], ["ogm", t("qualityTargets.oggMediaOgm")],
];
export const RESOLUTIONS = ["2160p", "1080p", "720p", "576p", "480p"] as const;
export const VIDEO_CODECS = ["h265", "h264", "av1", "vp9", "mpeg2"] as const;
const HDR_FORMATS = ["sdr", "hdr10", "hdr10plus", "dolby-vision", "hlg"] as const;
export const VIDEO_AUDIO = ["aac", "eac3", "ac3", "dts", "truehd", "flac", "opus"] as const;
const CHANNEL_LAYOUTS = ["1.0", "2.0", "2.1", "5.1", "7.1"] as const;
const FRAME_RATES: [number, string][] = [[24, "24 (23.976)"], [25, "25"], [30, "30 (29.97)"], [50, "50"], [60, "60 (59.94)"]];

/** A new target's starting point: lossless audio, or a 1080p h265 picture. */
function blankTarget(mediaType: string): QualityTarget {
  const keepsQuality = { prefer_over: true, ignore_below: true };
  if (DOCUMENT_MEDIA.has(mediaType)) return { name: "", media_type: mediaType, audio_codec: "", container: "epub", tolerance_pct: 0, ...keepsQuality };
  return AUDIO_MEDIA.has(mediaType)
    ? { name: "", media_type: mediaType, audio_codec: "flac", container: "flac", tolerance_pct: 10, ...keepsQuality }
    : { name: "", media_type: mediaType, audio_codec: "", container: "", tolerance_pct: 0, resolution: "1080p", video_codec: "h265", ...keepsQuality };
}

export function Pick({
  label, value, options, onChange, any = "any",
}: {
  label: string;
  value: string | undefined;
  options: readonly (string | [string, string])[];
  onChange: (value: string) => void;
  any?: string | null;
}) {
  return (
    <label className="flex flex-col gap-1 text-ink-muted">
      {label}
      <select value={value ?? ""} onChange={(event) => onChange(event.target.value)} className={inputStyle}>
        {any !== null && <option value="">{any}</option>}
        {options.map((option) => {
          const [key, text] = typeof option === "string" ? [option, option] : option;
          return (
            <option key={key} value={key}>
              {text}
            </option>
          );
        })}
      </select>
    </label>
  );
}

export function Num({
  label, value, onChange, hint, width = "w-28", step,
}: {
  label: string;
  value: number | undefined;
  onChange: (value: number | undefined) => void;
  hint?: string;
  width?: string;
  step?: number;
}) {
  return (
    <label className="flex flex-col gap-1 text-ink-muted" title={hint}>
      {label}
      <input
        type="number"
        min={0}
        step={step}
        value={value ?? ""}
        placeholder={t("qualityTargets.any")}
        onChange={(event) => onChange(event.target.value === "" ? undefined : Number(event.target.value))}
        className={`${inputStyle} ${width}`}
      />
    </label>
  );
}

function Group({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <fieldset className="flex flex-col gap-2 rounded-md border border-border-subtle p-3">
      <legend className="px-1 text-xs font-medium text-ink">{title}</legend>
      <div className="flex flex-wrap items-end gap-3 text-xs">{children}</div>
    </fieldset>
  );
}

/** A comic target's pages: the size the median page must reach and the image format wanted. */
function PageFields({ target, set }: { target: QualityTarget; set: (change: Partial<QualityTarget>) => void }) {
  const [text, setText] = useState(target.page_long && target.page_short ? `${target.page_long} x ${target.page_short}` : "");
  return (
    <Group title={t("qualityTargets.pages")}>
      <label className="flex flex-col gap-1 text-ink-muted" title={t("qualityTargets.pageSizeHelp")}>
        {t("qualityTargets.pageSize")}
        <input
          value={text}
          placeholder={t("qualityTargets.any")}
          className="w-40 rounded border border-line bg-surface px-2 py-1 text-ink"
          onChange={(event) => {
            setText(event.target.value);
            const size = parsePageSize(event.target.value);
            if (size) set({ page_long: size.long, page_short: size.short });
            else if (event.target.value.trim() === "") set({ page_long: undefined, page_short: undefined });
          }}
        />
      </label>
      <Pick label={t("qualityTargets.imageFormat")} value={target.image_format ?? ""} options={PAGE_FORMATS} onChange={(image_format) => set({ image_format })} />
    </Group>
  );
}

/** One target's fields in the order a file is read: its container, then the picture, then the sound, then subtitles. */
function TargetFields({ target, onChange }: { target: QualityTarget; onChange: (target: QualityTarget) => void }) {
  const set = (change: Partial<QualityTarget>) => onChange({ ...target, ...change });
  const audioOnly = AUDIO_MEDIA.has(target.media_type ?? "");
  const documentOnly = DOCUMENT_MEDIA.has(target.media_type ?? "");
  return (
    <div className="flex flex-col gap-3">
      <Group title={t("qualityTargets.container")}>
        <Pick
          label={t("qualityTargets.fileType")}
          value={target.container}
          options={documentOnly ? DOCUMENT_FILE_TYPES : audioOnly ? AUDIO_FILE_TYPES : VIDEO_FILE_TYPES}
          onChange={(container) => set({ container })}
          any={audioOnly || documentOnly ? null : "any"}
        />
      </Group>
      {documentOnly && COMIC_CONTAINERS.has(target.container ?? "") && <PageFields target={target} set={set} />}
      <Group title={t("qualityTargets.overAndUnderThe")}>
        <label className="flex items-start gap-2 text-sm" title={t("qualityTargets.whenUpgradingAFile")}>
          <input type="checkbox" className="mt-1" checked={target.prefer_over ?? false} onChange={(event) => set({ prefer_over: event.target.checked })} />
          <span>
            {t("qualityTargets.preferOver")}
            <span className="block text-xs text-ink-muted">{t("qualityTargets.aNewItemAlwaysPrefers")}</span>
          </span>
        </label>
        <label className="flex items-start gap-2 text-sm" title={t("qualityTargets.everythingBelowTheTarget")}>
          <input type="checkbox" className="mt-1" checked={target.ignore_below ?? false} onChange={(event) => set({ ignore_below: event.target.checked })} />
          <span>
            {t("qualityTargets.ignoreBelow")}
            <span className="block text-xs text-ink-muted">{t("qualityTargets.a720pReleaseIsChosen")}</span>
          </span>
        </label>
      </Group>
      {!audioOnly && !documentOnly && (
        <Group title={t("targetDisplay.video")}>
          <Pick label={t("release.claim.resolution")} value={target.resolution} options={RESOLUTIONS} onChange={(resolution) => set({ resolution })} />
          <Pick label={t("release.claim.video_codec")} value={target.video_codec} options={VIDEO_CODECS} onChange={(video_codec) => set({ video_codec })} />
          <Pick label={t("release.claim.hdr")} value={target.hdr} options={HDR_FORMATS} onChange={(hdr) => set({ hdr })} />
          <Pick
            label={t("qualityTargets.frameRate")}
            value={target.frame_rate === undefined ? "" : String(target.frame_rate)}
            options={FRAME_RATES.map(([rate, text]): [string, string] => [String(rate), text])}
            onChange={(rate) => set({ frame_rate: rate === "" ? undefined : Number(rate) })}
          />
          <Num label={t("qualityTargets.frameRateCap")} value={target.max_frame_rate || undefined} width="w-24" onChange={(max_frame_rate) => set({ max_frame_rate })} hint={t("qualityTargets.whenTheFrameRateFollows")} />
          <Pick label={t("qualityTargets.colourDepth")} value={target.bit_depth ? String(target.bit_depth) : ""} options={["8", "10"]} onChange={(depth) => set({ bit_depth: depth === "" ? undefined : Number(depth) })} />
          <Pick label={t("qualityTargets.encoderPreset")} value={target.encoder_preset} options={ENCODER_PRESETS} onChange={(encoder_preset) => set({ encoder_preset })} />
          <Pick label={t("qualityTargets.encoderTune")} value={target.encoder_tune} options={ENCODER_TUNES} onChange={(encoder_tune) => set({ encoder_tune })} />
          <label className="flex items-center gap-2 text-sm" title={t("qualityTargets.anEncodeOfThis")}>
            <input type="checkbox" checked={target.deinterlace ?? false} onChange={(event) => set({ deinterlace: event.target.checked })} />{t("transcode.setup.vf.deinterlace")}</label>
          <Num label={t("transcode.retryWith.bitrate")} value={target.video_bitrate_kbps} onChange={(video_bitrate_kbps) => set({ video_bitrate_kbps })} hint={t("qualityTargets.aReleaseSSizeOver")} />
          <Num
            label={t("qualityTargets.crf")}
            value={target.crf || undefined}
            step={0.5}
            width="w-20"
            onChange={(crf) => set({ crf })}
            hint={t("qualityTargets.theConstantRateFactor")}
          />
        </Group>
      )}
      {!documentOnly && (
      <Group title={t("transcode.lane.audio")}>
        {audioOnly ? (
          <Pick
            label={t("qualityTargets.codec")}
            value={target.audio_codec}
            options={AUDIO_CODECS}
            onChange={(codec) => set({ audio_codec: codec, bitrate_kbps: LOSSLESS.has(codec) ? undefined : (target.bitrate_kbps ?? 256) })}
            any={null}
          />
        ) : (
          <>
            <Pick label={t("qualityTargets.codec")} value={target.audio_codec} options={VIDEO_AUDIO} onChange={(audio_codec) => set({ audio_codec })} />
            <Pick label={t("release.claim.channels")} value={target.audio_channels} options={CHANNEL_LAYOUTS} onChange={(audio_channels) => set({ audio_channels })} />
            <Num label={t("qualityProfileEditor.audioBitrateKbitS")} value={target.audio_bitrate_kbps} onChange={(audio_bitrate_kbps) => set({ audio_bitrate_kbps })} hint={t("qualityTargets.withinTheToleranceOfThis")} />
          </>
        )}
        {audioOnly && <Pick label={t("release.claim.channels")} value={target.audio_channels} options={AUDIO_CHANNEL_LAYOUTS.map((layout): [string, string] => [layout, CHANNEL_WORD[layout] ?? layout])} onChange={(audio_channels) => set({ audio_channels })} />}
        {audioOnly && target.media_type === "music" && (
          <>
            <Pick
              label={t("release.claim.sample_rate")}
              value={target.sample_rate_hz ? String(target.sample_rate_hz) : ""}
              options={SAMPLE_RATES.map(([rate, text]): [string, string] => [String(rate), text])}
              onChange={(rate) => set({ sample_rate_hz: rate === "" ? undefined : Number(rate) })}
            />
            <Pick label={t("release.claim.bit_depth")} value={target.bit_depth ? String(target.bit_depth) : ""} options={["16", "24", "32"]} onChange={(depth) => set({ bit_depth: depth === "" ? undefined : Number(depth) })} />
          </>
        )}
        {target.media_type === "spoken" && (
          <label className="flex items-center gap-2 text-sm">
            <input type="checkbox" checked={target.chapters ?? false} onChange={(event) => set({ chapters: event.target.checked })} />{t("qualityTargets.chapterMarks")}</label>
        )}
        {audioOnly && !LOSSLESS.has(target.audio_codec) && (
          <Num label={t("qualityTargets.bitrateKbitS")} value={target.bitrate_kbps} onChange={(bitrate_kbps) => set({ bitrate_kbps })} />
        )}
        <Num
          label={t("qualityTargets.tolerance")}
          value={target.tolerance_pct || undefined}
          width="w-20"
          onChange={(tolerance_pct) => set({ tolerance_pct: tolerance_pct ?? 0 })}
          hint={t("qualityTargets.howFarABitrate")}
        />
        {!audioOnly && (
          <LanguagePicker
            label={t("qualityTargets.audioLanguageAnyOf")}
            help={t("qualityTargets.readFromTheFile")}
            value={target.audio_languages ?? []}
            onChange={(audio_languages) => set({ audio_languages })}
          />
        )}
      </Group>
      )}
      {!audioOnly && !documentOnly && (
        <Group title={t("player.subtitles")}>
          <Pick
            label={t("qualityProfileEditor.forcedSubtitles")}
            value={target.subtitle_forced ?? "keep"}
            options={[["keep", t("qualityProfileEditor.subtitlesKeep")], ["keep_search", t("qualityProfileEditor.subtitlesKeepSearch")], ["drop", t("qualityProfileEditor.subtitlesDrop")]]}
            onChange={(forced) => set({ subtitle_forced: forced as QualityTarget["subtitle_forced"] })}
            any={null}
          />
          <Pick
            label={t("qualityProfileEditor.hearingSubtitles")}
            value={target.subtitle_hearing_impaired ?? "fallback"}
            options={[["fallback", t("qualityProfileEditor.subtitlesFallback")], ["prefer", t("qualityProfileEditor.subtitlesPrefer")], ["keep", t("qualityProfileEditor.subtitlesKeep")], ["drop", t("qualityProfileEditor.subtitlesDrop")]]}
            onChange={(hearing) => set({ subtitle_hearing_impaired: hearing as QualityTarget["subtitle_hearing_impaired"] })}
            any={null}
          />
          <LanguagePicker
            label={t("qualityTargets.subtitleLanguageAnyOf")}
            help={t("qualityTargets.embeddedTracksAndSidecarFiles")}
            value={target.subtitle_languages ?? []}
            onChange={(subtitle_languages) => set({ subtitle_languages })}
          />
        </Group>
      )}
    </div>
  );
}

function TargetForm({ initial, onDone, onCancel }: { initial?: QualityTarget; onDone: () => void; onCancel: () => void }) {
  const [target, setTarget] = useState<QualityTarget>(initial ?? blankTarget("video"));
  const profiles = useQuery({ queryKey: ["targetProfiles"], queryFn: () => ok(api.GET("/targetprofiles")) });
  const targets = useQuery({ queryKey: ["qualityTargets"], queryFn: () => ok(api.GET("/qualitytargets")) });
  const fitting = (profiles.data ?? []).filter((profile) => profile.media_types.includes(target.media_type ?? ""));
  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async () => {
      const { error } = initial?.id
        ? await api.PUT("/qualitytargets/{id}", { params: { path: { id: initial.id } }, body: target })
        : await api.POST("/qualitytargets", { body: target });
      if (error) throw error;
    },
    onSuccess: onDone,
  });
  return (
    <div className="flex flex-col gap-3 rounded-lg border border-border-subtle bg-canvas p-3">
      {initial?.id !== undefined && initial.media_type !== undefined && !["comic"].includes(initial.media_type) && (
        <details open className="rounded-md border border-border-subtle p-2">
          <summary className="cursor-pointer text-sm font-medium">{t("transcode.setup.heading")}</summary>
          <div className="pt-3">
            <TranscodeSetupForm targetId={initial.id} />
          </div>
        </details>
      )}
      {initial?.id === undefined && <p className="text-xs text-ink-muted">{t("qualityTargets.saveFirstToConvert")}</p>}
      <div className="flex flex-wrap items-end gap-3 text-xs">
        <label className="flex flex-col gap-1 text-ink-muted">
          {t("qualityTargets.specificationName")}
          <input value={target.name ?? ""} onChange={(event) => setTarget({ ...target, name: event.target.value })} className={`${inputStyle} w-56`} />
        </label>
        <label className="flex flex-col gap-1 text-ink-muted">
          {t("qualityTargets.shortNameTheTitleIn")}
          <input value={target.label ?? ""} placeholder={t("qualityTargets.eGSpaceConscious")} onChange={(event) => setTarget({ ...target, label: event.target.value })} className={`${inputStyle} w-44`} />
        </label>
        <button type="button" onClick={() => setTarget({ ...target, name: nameFromSpecs(target) })} className={smallButton} title={t("qualityTargets.nameItAfterWhat")}>
          {t("qualityTargets.nameFromSpecs")}
        </button>
        {fitting.length > 0 && (
          <>
            <Pick
              label={t("qualityTargets.contentProfile")}
              value={target.profile_id === undefined ? "" : String(target.profile_id)}
              options={fitting.map((profile): [string, string] => [String(profile.id), profile.name])}
              onChange={(id) => setTarget({ ...target, profile_id: id === "" ? undefined : Number(id) })}
              any="none"
            />
            <button
              type="button"
              disabled={target.profile_id === undefined}
              onClick={() => {
                const profile = fitting.find((candidate) => candidate.id === target.profile_id);
                if (profile) setTarget(applyProfile(target, profile, targets.data ?? []));
              }}
              className={smallButton}
              title={t("qualityTargets.fillInTheSettings")}
            >
              {t("qualityTargets.applyItsRecommendedSettings")}
            </button>
          </>
        )}
        {!initial && (
          <Pick
            label={t("qualityTargets.for")}
            value={target.media_type}
            options={TARGET_FAMILIES.map((family): [string, string] => [family.key, family.label])}
            onChange={(type) => setTarget({ ...blankTarget(type), name: target.name, label: target.label })}
            any={null}
          />
        )}
      </div>
      <label className="flex flex-col gap-1 text-xs text-ink-muted">
        {t("qualityTargets.description")}
        <input value={target.description ?? ""} onChange={(event) => setTarget({ ...target, description: event.target.value })} className={inputStyle} />
      </label>
      <TargetFields target={target} onChange={setTarget} />
      <div className="flex items-center gap-2">
        <Button variant="primary" type="button" disabled={save.isPending} onClick={() => save.mutate()}>
          {save.isPending ? t("categories.saving") : t("mediaServers.save")}
        </Button>
        <button type="button" onClick={onCancel} className={smallButton}>{t("mediaServers.cancel")}</button>
        {save.isError && <span className="whitespace-pre-wrap text-xs text-danger">{(save.error as { detail?: string }).detail ?? t("qualityTargets.thatTargetCouldNotBe")}</span>}
      </div>
    </div>
  );
}

/** What a target asks for, in a line. */
export function summariseTarget(target: QualityTarget): string {
  const parts = [
    target.container ? `.${target.container}` : "",
    target.resolution,
    target.video_codec?.toUpperCase(),
    target.hdr?.toUpperCase(),
    target.crf ? `CRF ${target.crf}` : "",
    target.audio_codec ? target.audio_codec.toUpperCase() : "",
    target.bitrate_kbps ? `${target.bitrate_kbps} kbit/s` : "",
    target.audio_channels,
    target.audio_languages?.length ? `audio ${target.audio_languages.join("/")}` : "",
  ];
  return parts.filter(Boolean).join(" · ") || t("qualityTargets.anything");
}

/** The shared target qualities: made here, picked by a library under its own Quality page. */
export function QualityTargetsSection() {
  const queryClient = useQueryClient();
  // A link from elsewhere (the Transcode page) opens the target it names.
  const linked = Number((useSearch({ strict: false }) as { target?: string | number }).target);
  const [editing, setEditing] = useState<number | "new" | null>(Number.isFinite(linked) && linked > 0 ? linked : null);
  const targets = useQuery({
    queryKey: ["qualityTargets"],
    queryFn: () => ok(api.GET("/qualitytargets")),
  });
  const [refused, setRefused] = useState<{ id: number; reason: string } | null>(null);
  const remove = useMutation({
    mutationFn: async ({ id, replaceWith }: { id: number; replaceWith?: number }) => {
      await ok(api.DELETE("/qualitytargets/{id}", { params: { path: { id }, query: { replace_with: replaceWith } } }));
    },
    onError: (error, { id }) => {
      const problem = error as { status?: number; detail?: string };
      if (problem.status === 409) setRefused({ id, reason: problem.detail ?? t("qualityTargets.somethingStillUsesThatTarget") });
    },
    onSuccess: () => {
      setRefused(null);
      void queryClient.invalidateQueries({ queryKey: ["qualityTargets"] });
    },
  });
  const done = () => {
    setEditing(null);
    void queryClient.invalidateQueries({ queryKey: ["qualityTargets"] });
    void queryClient.invalidateQueries({ queryKey: ["libraryQuality"] });
  };
  const groups = TARGET_FAMILIES.map((family) => ({ family, targets: (targets.data ?? []).filter((target) => target.media_type === family.key) })).filter(
    (group) => group.targets.length > 0,
  );
  return (
    <Card
      title={t("qualityTargets.targetQualities")}
      help={t("qualityTargets.theGoalOfALibraryAnd")}
      toggle={
        <button type="button" onClick={() => setEditing("new")} className="flex shrink-0 items-center gap-1 rounded-md border border-border-subtle px-3 py-1.5 text-sm text-ink-muted hover:text-ink">
          <Plus aria-hidden className="size-4" />{t("qualityTargets.newTarget")}</button>
      }
    >
      {remove.isError && !refused && <p className="text-xs text-danger">{(remove.error as { detail?: string }).detail ?? t("qualityTargets.thatTargetCouldNotBe2")}</p>}
      {editing === "new" && <TargetForm onDone={done} onCancel={() => setEditing(null)} />}
      {targets.isError && !targets.data && <ReadFailed error={targets.error} />}
      {targets.data && groups.length === 0 && editing !== "new" && <p className="text-xs text-ink-muted">{t("qualityTargets.noTargetsYet")}</p>}
      {groups.map((group) => (
        <details key={group.family.key} open className="group flex flex-col gap-2">
          <summary className="flex cursor-pointer select-none items-baseline gap-2 text-sm font-medium text-ink focus-visible:outline-2 focus-visible:outline-accent">
            {group.family.label}
            <span className="text-xs font-normal text-ink-muted">
              {group.family.holds} · {group.targets.length}
            </span>
          </summary>
          {refused && group.targets.some((target) => target.id === refused.id) && (
            <ReplaceOnRemove
              name={group.targets.find((target) => target.id === refused.id)?.name ?? "this target"}
              reason={refused.reason}
              choices={group.targets.flatMap((target) => (target.id !== undefined && target.id !== refused.id ? [{ id: target.id, name: target.name ?? String(target.id) }] : []))}
              pending={remove.isPending}
              onReplace={(replaceWith) => remove.mutate({ id: refused.id, replaceWith })}
              onCancel={() => setRefused(null)}
            />
          )}
          <ul className="mt-2 grid gap-2 sm:grid-cols-2">
            {group.targets.map((target) =>
              editing === target.id ? (
                <li key={target.id} className="sm:col-span-2">
                  <TargetForm initial={target} onDone={done} onCancel={() => setEditing(null)} />
                </li>
              ) : (
                <li key={target.id} className="flex items-start gap-2 rounded-lg border border-border-subtle bg-surface p-3">
                  <span className="min-w-0 flex-1">
                    <span className="block text-base font-semibold leading-snug">{targetTitle(target)}</span>
                    <span className="mt-1 block text-[0.6875rem] leading-snug text-ink-muted">{targetSpecs(target, summariseTarget(target))}</span>
                    {target.description && <span className="mt-1 block text-[0.6875rem] leading-snug text-ink-muted">{target.description}</span>}
                  </span>
                  <button type="button" onClick={() => setEditing(target.id ?? null)} className={smallButton}>{t("mediaServers.edit")}</button>
                  <RemoveButton
                    aria-label={t("qualityTargets.removeTarget", { target: targetTitle(target) })}
                    confirm={{ title: t("qualityTargets.removeThisQualityTarget"), body: t("qualityTargets.removesLibrariesThatUseItFall", { target: targetTitle(target) }) }}
                    disabled={remove.isPending}
                    onClick={() => target.id && remove.mutate({ id: target.id })}
                  />
                </li>
              ),
            )}
          </ul>
        </details>
      ))}
    </Card>
  );
}
