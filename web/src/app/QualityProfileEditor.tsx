import { t, tOr } from "@/lib/i18n";
import { PageHeader } from "@/ui/PageHeader";
import { SubTabs } from "@/ui/SubTabs";
import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ArrowDown, ArrowUp, Plus, X } from "lucide-react";

import { api, ok } from "@/api/client";
import { LanguageProfiles } from "./LanguageProfiles";
import { QualityTypeDefaults } from "./TypeDefaults";
import { Card } from "./SettingsCard";
import { QualityTargetsSection } from "./QualityTargets";
import { TargetProfilesSection } from "./TargetProfiles";
import type { components } from "@/api/schema";
import { mediaTypeName } from "@/lib/mediaTypeIcon";
import { GROUP_PICKS } from "@/lib/releasePicks";
import { useMediaTypes } from "@/lib/useMediaTypes";
import {
  buildAudioRules, buildVideoRules, containerOf, parseAudioRules, parseVideoRules, summarise, SUGGESTED_SIZES, type AudioRules, type Range, type SizeRange, type VideoRules,
} from "@/lib/qualityRules";
import { useQualityProfiles } from "@/lib/resources";
import { isTierVisible, useTier } from "@/lib/useTier";
import { labelStyle } from "@/ui/form";
import { ReadFailed } from "@/ui/Failed";
import { RemoveButton } from "@/ui/RemoveButton";
import { Button } from "@/ui/Button";
import { ReplaceOnRemove } from "@/ui/ReplaceOnRemove";

import { LanguagePicker } from "./LanguagePicker";

type QualityProfile = components["schemas"]["QualityProfile"];

// Every media type a stored profile may carry, for grouping; a new profile picks from the registered ones.
const MEDIA_TYPES = ["music", "audiobook", "podcast", "tv", "movie", "youtube", "news", "book", "comic", "rom", "adult"];
const AUDIO = new Set(["music", "audiobook", "podcast"]);
const VIDEO = new Set(["tv", "movie"]);

const RESOLUTIONS: Record<string, string> = {
  "2160p": "2160p (4K)", "1080p": "1080p", "1080i": "1080i", "720p": "720p", "576p": "576p", "480p": "480p", "360p": "360p",
};
const SOURCES: Record<string, string> = {
  remux: t("release.claim.remux"), bluray: "Blu-ray", webdl: "WEB-DL", webrip: t("qualityProfileEditor.webrip"), hdtv: t("qualityProfileEditor.hdtv"), dvd: t("qualityProfileEditor.dvd"), sdtv: t("qualityProfileEditor.sdtv"),
};
const ACCEPT_KINDS: Record<string, string> = {
  fake: t("qualityProfileEditor.acceptFake"), group: t("qualityProfileEditor.acceptGroup"), version: t("qualityProfileEditor.acceptVersion"), junk: t("qualityProfileEditor.acceptJunk"),
};
// The block list's built-in entries a video profile is likely to take, by their value or name.
const ACCEPT_VIDEO: Record<string, string> = {
  cam: t("qualityProfileEditor.sourceCam"), telesync: t("qualityProfileEditor.sourceTelesync"), telecine: t("qualityProfileEditor.sourceTelecine"), workprint: t("qualityProfileEditor.sourceWorkprint"),
  screener: t("qualityProfileEditor.sourceScreener"), regional: t("qualityProfileEditor.sourceRegional"), brdisk: t("qualityProfileEditor.sourceBrdisk"), dvdr: t("qualityProfileEditor.sourceDvdr"),
  "3d": t("qualityProfileEditor.accept3d"), upscaled: t("qualityProfileEditor.acceptUpscaled"), "hardcoded subtitles": t("qualityProfileEditor.acceptHardsubs"),
  ...ACCEPT_KINDS,
};
const VIDEO_CODECS: Record<string, string> = { h265: "H.265 (HEVC)", av1: "AV1", h264: "H.264 (AVC)", vp9: "VP9", mpeg2: "MPEG-2", xvid: t("qualityProfileEditor.xvid"), divx: t("qualityProfileEditor.divx") };
const HDR_KINDS: Record<string, string> = {
  "dolby-vision": t("qualityProfileEditor.dolbyVision"), hdr10plus: "HDR10+", hdr10: "HDR10", hdr: t("release.claim.hdr"), hlg: t("qualityProfileEditor.hlg"),
};
const VIDEO_AUDIO_CODECS: Record<string, string> = {
  truehd: t("qualityProfileEditor.truehd"), dts: t("qualityProfileEditor.dts"), eac3: "E-AC-3 (Dolby Digital Plus)", ac3: "AC-3 (Dolby Digital)", aac: t("qualityProfileEditor.aac"), opus: t("qualityProfileEditor.opus"), mp3: "MP3",
};
const VIDEO_CHANNELS: Record<string, string> = { "7.1": "7.1", "5.1": t("qualityProfileEditor.surround51"), "2.0": t("qualityProfileEditor.stereo20"), "1.0": t("qualityProfileEditor.mono10") };
// File types by the container format they stand for (an .m4v is MP4, a .wmv is ASF).
const VIDEO_CONTAINERS: Record<string, string> = {
  matroska: t("qualityProfileEditor.matroskaMkvWebm"), mp4: "MP4 (.mp4, .m4v, .mov)", avi: t("qualityProfileEditor.aviAvi"), asf: t("qualityProfileEditor.windowsMediaWmv"), mpeg: t("qualityProfileEditor.mpegMpgMpegVob"),
  mpegts: t("qualityProfileEditor.transportStreamTsM2ts"), flv: t("qualityProfileEditor.flashVideoFlv"), ogg: t("qualityProfileEditor.oggOgm"),
};

const CODECS: Record<string, string> = {
  flac: t("qualityProfileEditor.flac"), alac: t("qualityProfileEditor.alac"), wav: t("qualityProfileEditor.wav"), ape: t("qualityProfileEditor.ape"), opus: t("qualityProfileEditor.opus"), vorbis: t("qualityProfileEditor.vorbis"), ogg: t("qualityProfileEditor.ogg"),
  aac: t("qualityProfileEditor.aac"), mp3: "MP3",
};
const LOSSLESS = new Set(["flac", "alac", "wav", "ape"]);
const EXTENSIONS: Record<string, string> = {
  flac: ".flac", m4a: ".m4a", mp3: ".mp3", ogg: ".ogg", opus: ".opus", wav: ".wav", aac: ".aac", wma: ".wma", m4b: ".m4b",
};
// What the file holds, whatever it is called: an .m4a and an .mp4 are both MP4.
const CONTAINERS: Record<string, string> = {
  flac: t("qualityProfileEditor.flac"), mp4: "MP4 (.m4a, .m4b)", mp3: t("qualityProfileEditor.mpegAudioMp3"), ogg: t("qualityProfileEditor.oggOggOpus"), wav: t("qualityProfileEditor.wav"), asf: t("qualityProfileEditor.asfWma"), aac: t("qualityProfileEditor.aacStream"),
};
const CHANNELS: Record<string, string> = { "2.0": t("qualityProfileEditor.stereo20"), "5.1": t("qualityProfileEditor.surround51"), "1.0": t("qualityProfileEditor.mono10") };

// What migration 0012 ships every profile with.
const DEFAULT_UPGRADE = '{"min_delta":15,"min_file_age":"24h","max_per_window":3,"window":"168h"}';

const SAMPLE_RATE_FALLBACK = { min: "44100", ideal: "48000", max: "96000" };

/** Quality profiles, shared by every library of their media type (2026-09-25): a library only picks
 *  and orders them. Grouped by media type; audio profiles are built with a form. */
export function QualityProfilesPage() {
  const queryClient = useQueryClient();
  const tier = useTier();
  const [editing, setEditing] = useState<number | "new" | null>(null);
  const profiles = useQualityProfiles();
  const [refused, setRefused] = useState<{ id: number; reason: string } | null>(null);
  const remove = useMutation({
    mutationFn: async ({ id, replaceWith }: { id: number; replaceWith?: number }) => {
      await ok(api.DELETE("/qualityprofiles/{id}", { params: { path: { id }, query: { replace_with: replaceWith } } }));
    },
    onError: (error, { id }) => {
      const problem = error as { status?: number; detail?: string };
      if (problem.status === 409) setRefused({ id, reason: problem.detail ?? t("qualityProfileEditor.somethingStillUsesThatProfile") });
    },
    onSuccess: () => {
      setRefused(null);
      void queryClient.invalidateQueries({ queryKey: ["qualityProfiles"] });
      // A library's Quality page names its profiles and warns from them.
      void queryClient.invalidateQueries({ queryKey: ["libraryQuality"] });
    },
  });
  const done = () => {
    setEditing(null);
    void queryClient.invalidateQueries({ queryKey: ["qualityProfiles"] });
    void queryClient.invalidateQueries({ queryKey: ["libraryQuality"] });
  };

  const groups = MEDIA_TYPES.map((mediaType) => ({
    mediaType,
    profiles: (profiles.data ?? []).filter((profile) => profile.media_type === mediaType),
  })).filter((group) => group.profiles.length > 0);

  const profileCard = (
      <Card
        title={t("qualityProfileEditor.qualityProfiles")}
        help={t("qualityProfileEditor.forExpertsAndPeopleComingFrom")}
        toggle={
          <button
            type="button"
            onClick={() => setEditing("new")}
            className="flex shrink-0 items-center gap-1 rounded-md border border-border-subtle px-3 py-1.5 text-sm text-ink-muted hover:text-ink"
          >
            <Plus aria-hidden className="size-4" />{t("qualityProfileEditor.newProfile")}</button>
        }
      >
      {remove.isError && !refused && (
        <p className="text-xs text-danger">
          {(remove.error as { detail?: string }).detail ?? t("languageProfiles.thatProfileCouldNotBe")}
        </p>
      )}
      {editing === "new" && <ProfileForm onDone={done} onCancel={() => setEditing(null)} />}
      {profiles.isError && !profiles.data && <ReadFailed error={profiles.error} />}
      {profiles.isLoading && <p className="text-sm text-ink-muted">{t("mediaServers.loading")}</p>}

      {groups.map((group) => (
        <section key={group.mediaType} className="flex flex-col gap-2">
          <h3 className="text-xs font-medium text-ink-muted">{mediaTypeName(group.mediaType)}</h3>
          {refused && group.profiles.some((profile) => profile.id === refused.id) && (
            <ReplaceOnRemove
              name={group.profiles.find((profile) => profile.id === refused.id)?.name ?? "this profile"}
              reason={refused.reason}
              choices={group.profiles.filter((profile) => profile.id !== refused.id)}
              pending={remove.isPending}
              onReplace={(replaceWith) => remove.mutate({ id: refused.id, replaceWith })}
              onCancel={() => setRefused(null)}
            />
          )}
          <ul className="flex flex-col divide-y divide-border-subtle rounded-lg border border-border-subtle bg-surface">
            {group.profiles.map((profile) =>
              editing === profile.id ? (
                <li key={profile.id} className="p-3">
                  <ProfileForm initial={profile} onDone={done} onCancel={() => setEditing(null)} />
                </li>
              ) : (
                <li key={profile.id} className="flex items-center gap-3 px-3 py-2.5">
                  <span className="min-w-0 flex-1">
                    <span className="block truncate text-sm font-medium">{profile.name}</span>
                    <span className="block truncate text-xs text-ink-muted">{summarise(profile.rules)}</span>
                  </span>
                  <button type="button" onClick={() => setEditing(profile.id)} className={smallButton}>{t("mediaServers.edit")}</button>
                  <RemoveButton
                    aria-label={t("qualityProfileEditor.removeQualityProfile", { name: profile.name })}
                    confirm={{ title: t("qualityProfileEditor.removeThisQualityProfile"), body: t("qualityProfileEditor.removesLibrariesAndItemsThatUse", { name: profile.name }) }}
                    disabled={remove.isPending}
                    onClick={() => remove.mutate({ id: profile.id })}
                  />
                </li>
              ),
            )}
          </ul>
        </section>
      ))}
      </Card>
  );

  return (
    <div className="page-body flex flex-col gap-4">
      <PageHeader title={t("player.quality")} />
      <p className="max-w-[70ch] text-sm text-ink-muted">
        {t("qualityProfileEditor.aLibrarySGoalIs")}{" "}
        <strong className="font-medium text-ink">{t("qualityProfileEditor.targetQuality")}</strong>{t("qualityProfileEditor.pickOnePerLibraryAndThat")}
      </p>
      <SubTabs
        tabs={[
          { key: "targets", label: t("qualityTargets.targetQualities"), content: <QualityTargetsSection /> },
          { key: "content", label: t("targetProfiles.title"), hidden: !isTierVisible(tier, "advanced"), content: <TargetProfilesSection /> },
          { key: "languages", label: t("release.claim.languages"), content: <LanguageProfiles /> },
          { key: "profiles", label: t("qualityProfileEditor.qualityProfiles"), hidden: !isTierVisible(tier, "expert"), content: profileCard },
          { key: "defaults", label: t("qualityProfileEditor.defaultsByLibraryType"), content: <QualityTypeDefaults /> },
        ]}
      />
    </div>
  );
}

/** One profile's editor: the form for audio, the rules as JSON for the rest and at expert. */
export function ProfileForm({
  initial,
  onDone,
  onCancel,
}: {
  initial?: QualityProfile;
  onDone: () => void;
  onCancel: () => void;
}) {
  const tier = useTier();
  const [name, setName] = useState(initial?.name ?? "");
  const [mediaType, setMediaType] = useState(initial?.media_type ?? "music");
  // An existing profile keeps its own type even when this build has no module for it.
  const pickable = [...new Set([...useMediaTypes().map((type): string => type.key), mediaType])];
  // A new profile starts with the sample rate target on (asked 2026-09-30); an existing one keeps its own.
  const [rules, setRules] = useState<AudioRules>(() =>
    initial ? parseAudioRules(initial.rules) : { ...parseAudioRules(""), sampleRate: SAMPLE_RATE_FALLBACK },
  );
  const [video, setVideo] = useState<VideoRules>(() => parseVideoRules(initial && VIDEO.has(initial.media_type) ? initial.rules : ""));
  const [json, setJson] = useState(initial?.rules ?? "");
  const [asJSON, setAsJSON] = useState(false);
  const [jsonError, setJsonError] = useState<string>();
  const [upgrade, setUpgrade] = useState(initial?.upgrade ?? DEFAULT_UPGRADE);
  const [forcedSubtitles, setForcedSubtitles] = useState<QualityProfile["subtitle_forced"]>(initial?.subtitle_forced ?? "keep");
  const [hearingSubtitles, setHearingSubtitles] = useState<QualityProfile["subtitle_hearing_impaired"]>(initial?.subtitle_hearing_impaired ?? "fallback");
  const isVideo = VIDEO.has(mediaType);
  const hasForm = AUDIO.has(mediaType) || isVideo;
  const built = () => (isVideo ? buildVideoRules(initial?.rules ?? "", name, video) : buildAudioRules(initial?.rules ?? "", name, rules));

  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async () => {
      const body = {
        name,
        rules: hasForm && !asJSON ? built() : json,
        upgrade,
        media_type: mediaType,
        ...(isVideo && { subtitle_forced: forcedSubtitles, subtitle_hearing_impaired: hearingSubtitles }),
      };
      const { error } = initial
        ? await api.PATCH("/qualityprofiles/{id}", { params: { path: { id: initial.id } }, body })
        : await api.POST("/qualityprofiles", { body });
      if (error) throw error;
    },
    onSuccess: onDone,
  });

  // The same checks a save runs, without saving: a mistyped key or target is named before it is stored.
  const check = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async () => {
      const { data, error } = await api.POST("/qualityprofiles/validate", {
        body: { name, rules: hasForm && !asJSON ? built() : json, upgrade, media_type: mediaType },
      });
      if (error) throw error;
      return data.problems;
    },
  });

  return (
    <form
      onSubmit={(event) => {
        event.preventDefault();
        save.mutate();
      }}
      className="flex flex-col gap-4 rounded-lg border border-border-subtle bg-surface p-4 text-sm"
    >
      <div className="flex flex-wrap items-end gap-3">
        <label className="flex min-w-48 flex-1 flex-col gap-1 text-xs text-ink-muted">
          {t("mediaServers.name")}
          <input required value={name} onChange={(event) => setName(event.target.value)} className={input} />
        </label>
        <label className={labelStyle}>
          {t("libraryFolders.type")}
          <select
            value={mediaType}
            disabled={initial !== undefined}
            onChange={(event) => setMediaType(event.target.value)}
            className={input}
          >
            {pickable.map((type) => (
              <option key={type} value={type}>
                {mediaTypeName(type)}
              </option>
            ))}
          </select>
        </label>
      </div>

      {hasForm && !asJSON && !isVideo && <AudioRulesForm rules={rules} onChange={setRules} />}
      {hasForm && !asJSON && isVideo && <VideoRulesForm mediaType={mediaType} rules={video} onChange={setVideo} />}
      {isVideo && (
        <fieldset className="flex flex-col gap-1.5">
          <legend className="text-xs font-medium">{t("qualityProfileEditor.subtitles")}</legend>
          <p className="text-xs text-ink-muted">{t("qualityProfileEditor.subtitlesHelp")}</p>
          <div className="flex flex-wrap gap-3">
            <label className={labelStyle}>
              {t("qualityProfileEditor.forcedSubtitles")}
              <select className={input} value={forcedSubtitles} onChange={(event) => setForcedSubtitles(event.target.value as typeof forcedSubtitles)}>
                <option value="keep">{t("qualityProfileEditor.subtitlesKeep")}</option>
                <option value="keep_search">{t("qualityProfileEditor.subtitlesKeepSearch")}</option>
                <option value="drop">{t("qualityProfileEditor.subtitlesDrop")}</option>
              </select>
            </label>
            <label className={labelStyle}>
              {t("qualityProfileEditor.hearingSubtitles")}
              <select className={input} value={hearingSubtitles} onChange={(event) => setHearingSubtitles(event.target.value as typeof hearingSubtitles)}>
                <option value="fallback">{t("qualityProfileEditor.subtitlesFallback")}</option>
                <option value="prefer">{t("qualityProfileEditor.subtitlesPrefer")}</option>
                <option value="keep">{t("qualityProfileEditor.subtitlesKeep")}</option>
                <option value="drop">{t("qualityProfileEditor.subtitlesDrop")}</option>
              </select>
            </label>
          </div>
        </fieldset>
      )}
      {(!hasForm || asJSON) && (
        <label className={labelStyle}>
          {hasForm ? t("qualityProfileEditor.rulesJson") : t("qualityProfileEditor.isNotBuiltYetSoIts", { mediaType: mediaTypeName(mediaType) })}
          <textarea value={json} onChange={(event) => { setJson(event.target.value); setJsonError(undefined); }} className={`${input} h-40 font-mono`} />
          {jsonError && <span role="alert" className="text-xs text-danger">{jsonError}</span>}
        </label>
      )}
      {isTierVisible(tier, "expert") && (
        <details className="text-xs text-ink-muted">
          <summary className="cursor-pointer">{t("qualityProfileEditor.expert")}</summary>
          <div className="mt-2 flex flex-col gap-2">
            {hasForm && (
              <label className="flex items-center gap-2">
                <input
                  type="checkbox"
                  checked={asJSON}
                  onChange={(event) => {
                    if (event.target.checked) {
                      setJson(built());
                      setAsJSON(true);
                      return;
                    }
                    // Leaving with text the form cannot read would lose it, so the switch stays on and says why.
                    try {
                      if (isVideo) setVideo(parseVideoRules(json));
                      else setRules(parseAudioRules(json));
                    } catch (error) {
                      setJsonError(t("qualityProfileEditor.theseRulesAreNotValidJson", { value: error instanceof Error ? error.message : String(error) }));
                      return;
                    }
                    setJsonError(undefined);
                    setAsJSON(false);
                  }}
                />
                {t("qualityProfileEditor.editTheRulesAs")}
              </label>
            )}
            <label className="flex flex-col gap-1">
              {t("qualityProfileEditor.upgradesJson")}
              <textarea value={upgrade} onChange={(event) => setUpgrade(event.target.value)} className={`${input} h-16 font-mono`} />
            </label>
          </div>
        </details>
      )}

      {save.isError && (
        <p className="text-xs text-danger">{(save.error as { detail?: string }).detail ?? t("qualityProfileEditor.theProfileCouldNotBe")}</p>
      )}
      {check.isSuccess && (
        <div role="status" className="text-xs">
          {check.data.length === 0 ? (
            <p className="text-ink-muted">{t("profile.checkClean")}</p>
          ) : (
            <ul className="list-disc pl-5 text-danger">
              {check.data.map((problem, index) => (
                <li key={index}>
                  {t("profile.checkFound", { path: problem.path, expectation: problem.expectation })}
                  {problem.value ? t("profile.checkFoundValue", { value: problem.value }) : ""}
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
      {check.isError && <p className="text-xs text-danger">{(check.error as { detail?: string }).detail ?? t("profile.checkFailed")}</p>}
      <div className="flex gap-2">
        <button type="submit" disabled={save.isPending} className="rounded-md bg-accent-fill px-3 py-1.5 text-accent-ink disabled:opacity-50">{t("mediaServers.save")}</button>
        <button type="button" onClick={() => check.mutate()} disabled={check.isPending} className={smallButton}>
          {t("profile.check")}
        </button>
        <button type="button" onClick={onCancel} className={smallButton}>{t("mediaServers.cancel")}</button>
      </div>
    </form>
  );
}

/** A video profile's parts: what it prefers, in order, what it never accepts and which languages and groups it wants. */
function VideoRulesForm({ mediaType, rules, onChange }: { mediaType: string; rules: VideoRules; onChange: (rules: VideoRules) => void }) {
  const set = (patch: Partial<VideoRules>) => onChange({ ...rules, ...patch });
  const order = Object.keys(RESOLUTIONS);
  return (
    <div className="flex flex-col gap-4">
      <RankedList
        label={t("qualityProfileEditor.resolutionBestFirst")}
        help={t("qualityProfileEditor.equalTiersRankTogetherA")}
        options={RESOLUTIONS}
        value={rules.resolutions}
        onChange={(resolutions) => set({ resolutions })}
      />
      <fieldset className="flex flex-wrap items-end gap-3 text-xs">
        <legend className="mb-1 font-medium">{t("qualityProfileEditor.acceptOnlyResolutionsBetween")}</legend>
        <label className="flex flex-col gap-1 text-ink-muted">
          {t("qualityProfileEditor.lowest")}
          <select
            value={rules.minResolution}
            className={input}
            onChange={(event) => set({ minResolution: event.target.value, maxResolution: event.target.value && !rules.maxResolution ? order[0]! : rules.maxResolution })}
          >
            <option value="">{t("users.maxAgeNone")}</option>
            {[...order].reverse().map((name) => (
              <option key={name} value={name}>
                {RESOLUTIONS[name]}
              </option>
            ))}
          </select>
        </label>
        <label className="flex flex-col gap-1 text-ink-muted">
          {t("qualityProfileEditor.highest")}
          <select
            value={rules.maxResolution}
            className={input}
            onChange={(event) => set({ maxResolution: event.target.value, minResolution: event.target.value && !rules.minResolution ? order[order.length - 1]! : rules.minResolution })}
          >
            <option value="">{t("users.maxAgeNone")}</option>
            {order.map((name) => (
              <option key={name} value={name}>
                {RESOLUTIONS[name]}
              </option>
            ))}
          </select>
        </label>
        {(rules.minResolution || rules.maxResolution) && (
          <button type="button" className={smallButton} onClick={() => set({ minResolution: "", maxResolution: "" })}>{t("users.maxAgeNone")}</button>
        )}
      </fieldset>
      <RankedList label={t("qualityProfileEditor.sourceBestFirst")} options={SOURCES} value={rules.sources} onChange={(sources) => set({ sources })} />
      <AlsoAccept options={ACCEPT_VIDEO} value={rules.accept} onChange={(accept) => set({ accept })} />
      <RankedList label={t("qualityProfileEditor.videoCodecBestFirst")} options={VIDEO_CODECS} value={rules.videoCodecs} onChange={(videoCodecs) => set({ videoCodecs })} />
      <Chips label={t("qualityProfileEditor.neverAcceptTheseVideoCodecs")} options={VIDEO_CODECS} value={rules.rejectCodecs} onChange={(rejectCodecs) => set({ rejectCodecs })} />
      <RankedList label={t("qualityProfileEditor.hdrBestFirst")} options={HDR_KINDS} value={rules.hdr} onChange={(hdr) => set({ hdr })} />
      <RankedList label={t("qualityProfileEditor.audioCodecBestFirst")} options={VIDEO_AUDIO_CODECS} value={rules.audioCodecs} onChange={(audioCodecs) => set({ audioCodecs })} />
      <RankedList label={t("qualityProfileEditor.audioChannelsBestFirst")} options={VIDEO_CHANNELS} value={rules.audioChannels} onChange={(audioChannels) => set({ audioChannels })} />
      <RankedList
        label={t("qualityProfileEditor.fileTypeBestFirst")}
        help={t("qualityProfileEditor.whatTheFileHoldsWhatever")}
        options={VIDEO_CONTAINERS}
        value={rules.containers}
        onChange={(containers) => set({ containers })}
      />
      <fieldset className="flex flex-col gap-2">
        <legend className="mb-1 text-xs font-medium">{t("qualityProfileEditor.aimForTheNearestRanks")}</legend>
        <OptionalRange label={t("transcode.retryWith.bitrate")} value={rules.videoBitrate} fallback={{ min: "2000", ideal: "4000", max: "8000" }} onChange={(videoBitrate) => set({ videoBitrate })} />
        <OptionalRange label={t("qualityProfileEditor.audioBitrateKbitS")} value={rules.audioBitrate} fallback={{ min: "128", ideal: "384", max: "640" }} onChange={(audioBitrate) => set({ audioBitrate })} />
        <OptionalRange label={t("qualityProfileEditor.frameRateFramesASecond")} value={rules.frameRate} fallback={{ min: "", ideal: "24", max: "" }} onChange={(frameRate) => set({ frameRate })} />
        <p className="max-w-[70ch] text-xs text-ink-muted">
          {t("qualityProfileEditor.aReleaseShowsNoBitrateBefore")}
        </p>
      </fieldset>
      <SizeRanges rules={rules} onChange={(patch) => set(patch)} />
      <LanguagePicker
        label={t("qualityProfileEditor.preferFilesWithTheseAudio")}
        help={t("qualityProfileEditor.aTieBreakerBetweenEqual")}
        value={rules.languages.audio}
        onChange={(audio) => set({ languages: { ...rules.languages, audio } })}
      />
      <LanguagePicker
        label={t("qualityProfileEditor.preferFilesWithTheseSubtitle")}
        help={t("qualityProfileEditor.embeddedTracksAndSidecarFiles")}
        value={rules.languages.subtitle}
        onChange={(subtitle) => set({ languages: { ...rules.languages, subtitle } })}
      />
      <LanguagePicker
        label={t("qualityProfileEditor.acceptOnlyFilesWithOne")}
        help={t("qualityProfileEditor.readFromTheFile")}
        value={rules.audioLanguages}
        onChange={(audioLanguages) => set({ audioLanguages })}
      />
      <PreferredGroups value={rules.preferredGroups} onChange={(preferredGroups) => set({ preferredGroups })} />
      <GroupPicks mediaType={mediaType} value={rules.preferredGroups} onChange={(preferredGroups) => set({ preferredGroups })} />
      <label className="flex items-start gap-2 text-xs">
        <input type="checkbox" checked={rules.avoidX265} onChange={(event) => set({ avoidX265: event.target.checked })} />
        <span>
          <span className="font-medium">{t("qualityProfileEditor.avoidX265")}</span>
          <span className="block text-ink-muted">{t("qualityProfileEditor.avoidX265Help")}</span>
        </span>
      </label>
      <FreeleechScore value={rules.freeleech} onChange={(freeleech) => set({ freeleech })} />
    </div>
  );
}

/** An audio profile's parts: what it prefers, in order, and what it aims for. */
function AudioRulesForm({ rules, onChange }: { rules: AudioRules; onChange: (rules: AudioRules) => void }) {
  const set = (patch: Partial<AudioRules>) => onChange({ ...rules, ...patch });
  const lossyCodecs = Object.keys(CODECS).filter((codec) => !LOSSLESS.has(codec));
  return (
    <div className="flex flex-col gap-4">
      <RankedList
        label={t("qualityProfileEditor.codecsBestFirst")}
        help={t("qualityProfileEditor.codecsOnOneLineAre")}
        options={CODECS}
        value={rules.codecs}
        onChange={(codecs) => set({ codecs })}
      />
      <Chips
        label={t("qualityProfileEditor.neverAccept")}
        options={CODECS}
        value={rules.rejectCodecs}
        onChange={(rejectCodecs) => set({ rejectCodecs })}
      />
      <RankedList
        label={t("qualityProfileEditor.fileExtensionsBestFirst")}
        help={t("qualityProfileEditor.optionalRankByThe")}
        options={EXTENSIONS}
        value={rules.extensions}
        onChange={(extensions) => {
          // Linked: an extension brings its container along, which can be removed again.
          const known = new Set(rules.containers.flat());
          const added = extensions.flat().filter((name) => !rules.extensions.flat().includes(name));
          const linked = added.map(containerOf).filter((name, index, all) => !known.has(name) && all.indexOf(name) === index);
          set({ extensions, containers: linked.length > 0 ? [...rules.containers, ...linked.map((name) => [name])] : rules.containers });
        }}
      />
      <RankedList
        label={t("qualityProfileEditor.containersBestFirst")}
        help={t("qualityProfileEditor.optionalRankByThe2")}
        options={CONTAINERS}
        value={rules.containers}
        onChange={(containers) => set({ containers })}
      />
      <RankedList label={t("qualityProfileEditor.channelsBestFirst")} options={CHANNELS} value={rules.channels} onChange={(channels) => set({ channels })} />

      <fieldset className="flex flex-col gap-2">
        <legend className="text-xs font-medium">{t("qualityProfileEditor.bitrateTargetsKbps")}</legend>
        <p className="max-w-[70ch] text-xs text-ink-muted">
          {t("qualityProfileEditor.nearestToTheIdeal")}
        </p>
        {rules.bitrates.map((target, index) => (
          <div key={index} className="flex flex-wrap items-end gap-2 text-xs">
            <select
              value={target.codec}
              onChange={(event) =>
                set({ bitrates: rules.bitrates.map((old, i) => (i === index ? { ...old, codec: event.target.value } : old)) })
              }
              className={input}
            >
              <option value="">{t("qualityProfileEditor.anyCodec")}</option>
              {lossyCodecs.map((codec) => (
                <option key={codec} value={codec}>
                  {CODECS[codec]}
                </option>
              ))}
            </select>
            <RangeInputs
              value={target}
              onChange={(range) => set({ bitrates: rules.bitrates.map((old, i) => (i === index ? { ...old, ...range } : old)) })}
            />
            <button
              type="button"
              aria-label={t("qualityProfileEditor.removeThisBitrateTarget")}
              onClick={() => set({ bitrates: rules.bitrates.filter((_, i) => i !== index) })}
              className="rounded-md border border-border-subtle p-1 text-ink-muted hover:text-danger"
            >
              <X aria-hidden className="size-3.5" />
            </button>
          </div>
        ))}
        <button
          type="button"
          onClick={() => set({ bitrates: [...rules.bitrates, { codec: "mp3", min: "256", ideal: "320", max: "320" }] })}
          className={`${smallButton} w-fit`}
        >
          {t("qualityProfileEditor.addABitrateTarget")}
        </button>
      </fieldset>

      <OptionalRange
        label={t("qualityProfileEditor.sampleRateTargetHz")}
        value={rules.sampleRate}
        fallback={SAMPLE_RATE_FALLBACK}
        onChange={(sampleRate) => set({ sampleRate })}
      />
      <OptionalRange
        label={t("qualityProfileEditor.bitDepthTarget")}
        value={rules.bitDepth}
        fallback={{ min: "16", ideal: "16", max: "24" }}
        onChange={(bitDepth) => set({ bitDepth })}
      />

      <fieldset className="flex flex-col gap-2">
        <legend className="text-xs font-medium">{t("qualityProfileEditor.preferredLanguages")}</legend>
        <p className="max-w-[70ch] text-xs text-ink-muted">
          {t("qualityProfileEditor.aPreferenceOnlyBreaksATie")}
        </p>
        {(
          [
            ["audio", t("qualityProfileEditor.audioLanguage")],
            ["lyrics", t("qualityProfileEditor.lyricsLanguage")],
            ["subtitle", t("qualityProfileEditor.subtitleLanguage")],
          ] as const
        ).map(([key, label]) => (
          <LanguagePicker
            key={key}
            label={label}
            value={rules.languages[key]}
            onChange={(next) => set({ languages: { ...rules.languages, [key]: next } })}
          />
        ))}
      </fieldset>
      <AlsoAccept options={ACCEPT_KINDS} value={rules.accept} onChange={(accept) => set({ accept })} />
      <PreferredGroups value={rules.preferredGroups} onChange={(preferredGroups) => set({ preferredGroups })} />
      <FreeleechScore value={rules.freeleech} onChange={(freeleech) => set({ freeleech })} />
    </div>
  );
}

/** Radarr's size limits per quality: MB a minute, refused below the minimum or above the maximum. */
function SizeRanges({ rules, onChange }: { rules: VideoRules; onChange: (patch: Partial<VideoRules>) => void }) {
  const used = new Set(rules.sizes.map((size) => size.resolution));
  const change = (index: number, patch: Partial<SizeRange>) => onChange({ sizes: rules.sizes.map((size, at) => (at === index ? { ...size, ...patch } : size)) });
  const cell = `${input} w-20`;
  return (
    <fieldset className="flex flex-col gap-2 text-xs">
      <legend className="mb-1 font-medium">{t("qualityProfileEditor.sizeLimitsPerQualityMb")}</legend>
      {rules.sizes.length > 0 && (
        <table className="w-full max-w-md text-left">
          <thead className="text-ink-muted">
            <tr>
              <th className="pb-1 font-normal">{t("player.quality")}</th>
              <th className="pb-1 font-normal">{t("qualityProfileEditor.minimum")}</th>
              <th className="pb-1 font-normal">{t("qualityProfileEditor.preferred")}</th>
              <th className="pb-1 font-normal">{t("qualityProfileEditor.maximum")}</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {rules.sizes.map((size, index) => (
              <tr key={size.resolution}>
                <td className="pr-2">{RESOLUTIONS[size.resolution] ?? size.resolution}</td>
                {(["min", "preferred", "max"] as const).map((field) => (
                  <td key={field} className="pr-2 pb-1">
                    <input aria-label={`${size.resolution} ${field}`} type="number" min={0} value={size[field]} placeholder={t("qualityProfileEditor.none")} onChange={(event) => change(index, { [field]: event.target.value })} className={cell} />
                  </td>
                ))}
                <td>
                  <RemoveButton aria-label={t("qualityProfileEditor.removeTheSizeLimits", { resolution: size.resolution })} confirm={null} onClick={() => onChange({ sizes: rules.sizes.filter((_, at) => at !== index) })} />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      <div className="flex flex-wrap items-center gap-2">
        <select value="" aria-label={t("qualityProfileEditor.addAQuality")} onChange={(event) => event.target.value && onChange({ sizes: [...rules.sizes, { resolution: event.target.value, min: "", preferred: "", max: "" }] })} className={input}>
          <option value="">{t("qualityProfileEditor.addAQuality2")}</option>
          {Object.keys(RESOLUTIONS).filter((name) => !used.has(name) && name !== "1080i" && name !== "360p").map((name) => (
            <option key={name} value={name}>
              {RESOLUTIONS[name]}
            </option>
          ))}
        </select>
        <button type="button" className={smallButton} onClick={() => onChange({ sizes: SUGGESTED_SIZES.map((size) => ({ ...size })) })}>
          {t("qualityProfileEditor.useTheSuggestedLimits")}
        </button>
        {rules.sizes.length > 0 && (
          <label className="flex items-center gap-1 text-ink-muted">
            <input type="checkbox" checked={rules.rankBySize} onChange={(event) => onChange({ rankBySize: event.target.checked })} />
            {t("qualityProfileEditor.rankNearerThePreferred")}
          </label>
        )}
      </div>
      <p className="text-ink-muted">{t("qualityProfileEditor.aReleaseShowsItsSize")}</p>
    </fieldset>
  );
}

function FreeleechScore({ value, onChange }: { value: string; onChange: (weight: string) => void }) {
  return (
    <label className={labelStyle}>
      {t("qualityProfileEditor.freeleechScore")}
      <input type="number" min={0} max={1000} step="any" inputMode="decimal" placeholder="1" value={value} onChange={(event) => onChange(event.target.value)} className={`${input} w-24`} />
      <span className="text-xs text-ink-muted">{t("qualityProfileEditor.freeleechHelp")}</span>
    </label>
  );
}

/** Ready-made sets of preferred groups; picking one adds its groups to the chips above. */
function GroupPicks({ mediaType, value, onChange }: { mediaType: string; value: string[]; onChange: (groups: string[]) => void }) {
  const picks = Object.entries(GROUP_PICKS[mediaType] ?? {});
  if (picks.length === 0) return null;
  return (
    <div className="flex flex-wrap items-center gap-2 text-xs">
      <span className="text-ink-muted">{t("qualityProfileEditor.addTrashGroups")}</span>
      {picks.map(([kind, groups]) => (
        <Button key={kind} disabled={groups.every((group) => value.includes(group))} onClick={() => onChange([...new Set([...value, ...groups])])}>
          {tOr(`qualityProfileEditor.picks.${kind}`, kind)}
        </Button>
      ))}
    </div>
  );
}

/** Release groups a profile favours, as chips; typing several separated by commas adds them all. */
function PreferredGroups({ value, onChange }: { value: string[]; onChange: (groups: string[]) => void }) {
  const [typed, setTyped] = useState("");
  const addGroups = () => {
    const names = typed.split(",").map((name) => name.trim()).filter((name) => name !== "" && !value.includes(name));
    if (names.length > 0) onChange([...value, ...names]);
    setTyped("");
  };
  return (
    <fieldset className="flex flex-col gap-1.5">
      <legend className="text-xs font-medium">{t("qualityProfileEditor.preferredReleaseGroups")}</legend>
      <p className="text-xs text-ink-muted">{t("qualityProfileEditor.aReleaseFromOneOf")}</p>
      <div className="flex flex-wrap items-center gap-1 text-xs">
        {value.map((group) => (
          <span key={group} className="flex items-center gap-1 rounded-full border border-border-subtle px-2 py-0.5 text-ink">
            {group}
            <button
              type="button"
              aria-label={t("qualityProfileEditor.remove", { group })}
              onClick={() => onChange(value.filter((other) => other !== group))}
              className="text-ink-muted hover:text-ink"
            >
              <X aria-hidden className="size-3" />
            </button>
          </span>
        ))}
        <input
          value={typed}
          placeholder={t("qualityProfileEditor.groupNameEnterTo")}
          aria-label={t("qualityProfileEditor.addAPreferredRelease")}
          onChange={(event) => setTyped(event.target.value)}
          onKeyDown={(event) => {
            if (event.key === "Enter") {
              event.preventDefault();
              addGroups();
            }
          }}
          onBlur={addGroups}
          className={`${input} w-52 text-xs`}
        />
      </div>
    </fieldset>
  );
}

/** An order of preference: each entry below another ranks lower, unless tied with it. */
function RankedList({
  label,
  help,
  options,
  value,
  onChange,
}: {
  label: string;
  help?: string;
  options: Record<string, string>;
  value: string[][];
  onChange: (tiers: string[][]) => void;
}) {
  const items = value.flatMap((tier, tierIndex) => tier.map((item, i) => ({ item, tied: i > 0, tierIndex })));
  const rebuild = (next: { item: string; tied: boolean }[]) => {
    const tiers: string[][] = [];
    for (const entry of next) {
      if (entry.tied && tiers.length > 0) tiers[tiers.length - 1]!.push(entry.item);
      else tiers.push([entry.item]);
    }
    onChange(tiers);
  };
  const flat = items.map(({ item, tied }) => ({ item, tied }));
  const unused = Object.keys(options).filter((option) => !flat.some((entry) => entry.item === option));
  const move = (index: number, by: number) => {
    const next = [...flat];
    const [entry] = next.splice(index, 1);
    next.splice(index + by, 0, entry!);
    rebuild(next);
  };

  return (
    <fieldset className="flex flex-col gap-1.5">
      <legend className="text-xs font-medium">{label}</legend>
      {help && <p className="text-xs text-ink-muted">{help}</p>}
      <ol className="flex flex-col gap-1">
        {flat.map((entry, index) => (
          <li key={entry.item} className="flex items-center gap-2 text-sm">
            <span className="w-6 text-right text-xs text-ink-muted">{entry.tied ? "=" : `${items[index]!.tierIndex + 1}.`}</span>
            <span className="min-w-28">{options[entry.item] ?? entry.item}</span>
            {index > 0 && (
              <label className="flex items-center gap-1 text-xs text-ink-muted">
                <input
                  type="checkbox"
                  checked={entry.tied}
                  onChange={(event) => rebuild(flat.map((old, i) => (i === index ? { ...old, tied: event.target.checked } : old)))}
                />
                {t("qualityProfileEditor.asGoodAsTheOneAbove")}
              </label>
            )}
            <span className="ml-auto flex gap-1">
              <IconButton label={t("qualityProfileEditor.moveUp")} disabled={index === 0} onClick={() => move(index, -1)} icon={ArrowUp} />
              <IconButton label={t("qualityProfileEditor.moveDown")} disabled={index === flat.length - 1} onClick={() => move(index, 1)} icon={ArrowDown} />
              <IconButton label={t("mediaServers.removePair")} onClick={() => rebuild(flat.filter((_, i) => i !== index))} icon={X} />
            </span>
          </li>
        ))}
      </ol>
      {unused.length > 0 && (
        <select
          value=""
          onChange={(event) => rebuild([...flat, { item: event.target.value, tied: false }])}
          className={`${input} w-fit text-xs`}
          aria-label={t("qualityProfileEditor.addTo", { label })}
        >
          <option value="">{t("languagePicker.add")}</option>
          {unused.map((option) => (
            <option key={option} value={option}>
              {options[option]}
            </option>
          ))}
        </select>
      )}
    </fieldset>
  );
}

/** What the block lists refuse and this profile takes: the usual ones to tick, any other entry or group by name. */
function AlsoAccept({ options, value, onChange }: { options: Record<string, string>; value: string[]; onChange: (value: string[]) => void }) {
  const ticked = value.filter((item) => item in options);
  const other = value.filter((item) => !(item in options));
  const [text, setText] = useState(other.join(", "));
  return (
    <div className="flex flex-col gap-1.5">
      <Chips label={t("qualityProfileEditor.alsoAccept")} options={options} value={ticked} onChange={(next) => onChange([...next, ...other])} />
      <label className={labelStyle}>
        {t("qualityProfileEditor.acceptOther")}
        <input
          className={input}
          value={text}
          onChange={(event) => {
            setText(event.target.value);
            onChange([...ticked, ...event.target.value.split(",").map((item) => item.trim()).filter(Boolean)]);
          }}
        />
      </label>
      <p className="max-w-[70ch] text-xs text-ink-muted">{t("qualityProfileEditor.alsoAcceptHelp")}</p>
    </div>
  );
}

function Chips({
  label,
  options,
  value,
  onChange,
}: {
  label: string;
  options: Record<string, string>;
  value: string[];
  onChange: (value: string[]) => void;
}) {
  return (
    <fieldset className="flex flex-col gap-1.5">
      <legend className="text-xs font-medium">{label}</legend>
      <div className="flex flex-wrap gap-2 text-xs">
        {Object.entries(options).map(([option, text]) => (
          <label key={option} className="flex items-center gap-1">
            <input
              type="checkbox"
              checked={value.includes(option)}
              onChange={(event) => onChange(event.target.checked ? [...value, option] : value.filter((item) => item !== option))}
            />
            {text}
          </label>
        ))}
      </div>
    </fieldset>
  );
}

function RangeInputs({ value, onChange }: { value: Range; onChange: (range: Range) => void }) {
  return (
    <>
      {(["min", "ideal", "max"] as const).map((key) => (
        <label key={key} className={labelStyle}>
          {key === "min" ? t("qualityProfileEditor.lowest") : key === "ideal" ? t("qualityProfileEditor.ideal") : t("qualityProfileEditor.highest")}
          <input
            inputMode="numeric"
            required={key === "ideal"}
            value={value[key]}
            onChange={(event) => onChange({ ...value, [key]: event.target.value.replace(/[^\d.]/g, "") })}
            className={`${input} w-24`}
          />
        </label>
      ))}
    </>
  );
}

function OptionalRange({
  label,
  value,
  fallback,
  onChange,
}: {
  label: string;
  value: Range | null;
  fallback: Range;
  onChange: (range: Range | null) => void;
}) {
  return (
    <fieldset className="flex flex-col gap-1.5">
      <label className="flex items-center gap-2 text-xs font-medium">
        <input type="checkbox" checked={value !== null} onChange={(event) => onChange(event.target.checked ? fallback : null)} />
        {label}
      </label>
      {value && (
        <div className="flex flex-wrap items-end gap-2">
          <RangeInputs value={value} onChange={onChange} />
        </div>
      )}
    </fieldset>
  );
}

function IconButton({
  label,
  icon: Icon,
  disabled,
  onClick,
}: {
  label: string;
  icon: typeof ArrowUp;
  disabled?: boolean;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      aria-label={label}
      disabled={disabled}
      onClick={onClick}
      className="rounded-md border border-border-subtle p-1 text-ink-muted hover:text-ink disabled:opacity-40"
    >
      <Icon aria-hidden className="size-3.5" />
    </button>
  );
}

const input = "rounded-md border border-border-subtle bg-canvas px-2 py-1 text-sm text-ink";
const smallButton = "rounded-md border border-border-subtle px-2 py-1 text-xs text-ink-muted hover:text-ink";
