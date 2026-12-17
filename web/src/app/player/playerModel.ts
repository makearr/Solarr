import { API_PREFIX } from "@/api/client";
import type { components } from "@/api/schema";

/** Where the player sits: a bar under the page, a small window in the lower right corner, a large window over the page
 *  (cinema), or the whole screen. */
export type PlayerMode = "bar" | "mini" | "cinema" | "full";

export const PLAYER_MODES: readonly PlayerMode[] = ["bar", "mini", "cinema", "full"];

/** One thing to play: a library file and the words to show for it. */
export type PlayerItem = {
  mediaObjectId: number;
  title: string;
  subtitle?: string;
  /** The catalogue's length, for a file the probe has not measured yet. */
  durationMs?: number;
  /** What the library knows of the file, shown as the same chips its work page shows. */
  file?: components["schemas"]["PartFile"];
  /** Nothing is searched for in its library, so the player shows no target chip. */
  unsearched?: boolean;
  /** The work page that launched it: only that page's own player card hosts it inline. */
  workId?: number;
  /** Where to start, in seconds: the caller's saved place. */
  startSecond?: number;
};

const MEDIA_EXTENSIONS = new Set([
  "mp3", "flac", "ogg", "oga", "opus", "m4a", "aac", "wav", "wma", "ape", "wv", "alac", "aiff", "aif", "dsf", "mka",
  "mkv", "mp4", "m4v", "avi", "mov", "webm", "wmv", "ts", "m2ts", "mpg", "mpeg", "flv", "ogv",
]);

/** Whether a file's type is one the player can be offered for; the server still has the last word. */
export function isPlayableExtension(extension: string | undefined): boolean {
  return extension !== undefined && MEDIA_EXTENSIONS.has(extension.toLowerCase().replace(/^\./, ""));
}

const VIDEO_EXTENSIONS = new Set(["mkv", "mp4", "m4v", "avi", "mov", "webm", "wmv", "ts", "m2ts", "mpg", "mpeg", "flv", "ogv"]);

/** Whether a file's type is a video, so it gets a picture frame rather than only controls. */
export function isVideoExtension(extension: string | undefined): boolean {
  return extension !== undefined && VIDEO_EXTENSIONS.has(extension.toLowerCase().replace(/^\./, ""));
}

/** The second a saved playback place resumes at; 0 for none, a finished file or a place that is not a number. */
export function resumeSecond(saved: { position: string; progress: number } | null | undefined): number {
  if (!saved || saved.progress >= 1) return 0;
  const second = Number(saved.position);
  return Number.isFinite(second) && second > 0 ? Math.floor(second) : 0;
}

/** Where Play on a work with several files carries on: the last file with a saved place (its second when unfinished, the
 *  next file when finished); the first file when nothing was played. */
export function resumePoint(saved: ({ position: string; progress: number } | null | undefined)[]): { index: number; second: number } {
  const last = saved.reduce((found, place, at) => (place && place.progress > 0 ? at : found), -1);
  if (last < 0) return { index: 0, second: 0 };
  const second = resumeSecond(saved[last]);
  if (second > 0) return { index: last, second };
  return { index: Math.min(last + 1, saved.length - 1), second: 0 };
}

/** The subtitle as WebVTT; a converted stream began at `startSecond`, so the cues move back by it. */
export function subtitleUrl(mediaObjectId: number, track: number, startSecond: number): string {
  return `${API_PREFIX}/files/${mediaObjectId}/subtitles/${track}?start=${Math.max(0, Math.floor(startSecond))}`;
}

/** "English" from a language code the track states, else the track's own title, else its number. */
export function subtitleLabel(track: { id: number; language?: string; title?: string }): string {
  let name = "";
  if (track.language) {
    try {
      name = new Intl.DisplayNames(["en"], { type: "language" }).of(track.language) ?? "";
    } catch {
      name = track.language;
    }
  }
  if (name === "" || name === track.language) name = track.language ?? "";
  return [name, track.title && track.title !== name ? track.title : ""].filter(Boolean).join(" · ") || `Subtitle ${track.id + 1}`;
}

export function streamUrl(mediaObjectId: number): string {
  return `${API_PREFIX}/files/${mediaObjectId}/stream`;
}

/** How much of the picture a viewer keeps: the file as it is, or scaled down with a lower bitrate. */
export type Quality = "original" | "1080p" | "720p" | "480p";

export const QUALITIES: readonly Quality[] = ["original", "1080p", "720p", "480p"];

/** The converted stream from `startSecond`; a transcode has no length of its own, so a seek asks again from the new place. */
export function transcodeUrl(mediaObjectId: number, startSecond: number, quality: Quality = "original", audioTrack = 0): string {
  const track = audioTrack > 0 ? `&audio_track=${audioTrack}` : "";
  return `${API_PREFIX}/files/${mediaObjectId}/transcode?start=${Math.max(0, Math.floor(startSecond))}&quality=${quality}${track}`;
}

/** The picture as it is with another audio track, from `startSecond`: ffmpeg copies the video, so it works with transcoding off. */
export function remuxUrl(mediaObjectId: number, startSecond: number, audioTrack: number): string {
  return `${API_PREFIX}/files/${mediaObjectId}/remux?start=${Math.max(0, Math.floor(startSecond))}&audio_track=${audioTrack}`;
}

/** "English · Surround · 5.1" for an audio track menu entry. */
export function audioTrackLabel(track: { id: number; language?: string; title?: string; codec: string; channels: number }): string {
  let name = track.language ?? "";
  if (name) {
    try {
      name = new Intl.DisplayNames(["en"], { type: "language" }).of(name) ?? name;
    } catch {
      // an unknown code stays as written
    }
  }
  const layout = track.channels > 0 ? ` ${track.channels === 6 ? "5.1" : track.channels === 8 ? "7.1" : track.channels === 2 ? "stereo" : `${track.channels} ch`}` : "";
  return [name, track.title && track.title !== name ? track.title : "", `${track.codec.toUpperCase()}${layout}`].filter(Boolean).join(" · ") || `Audio ${track.id + 1}`;
}

/** "6.2 Mbit/s" from kbit/s; "" when unknown. */
export function formatBitrate(kbps: number | undefined): string {
  if (!kbps || kbps <= 0) return "";
  return kbps >= 1000 ? `${(kbps / 1000).toFixed(1)} Mbit/s` : `${Math.round(kbps)} kbit/s`;
}

/** The original file in a line: picture size, codec and bitrate, whichever the probe measured. */
export function describeSource(facts: {
  width?: number;
  height?: number;
  video_codec?: string;
  overall_bitrate_kbps?: number;
  video_bitrate_kbps?: number;
}): string {
  const size = facts.width && facts.height ? `${facts.width}×${facts.height}` : "";
  const bitrate = formatBitrate(facts.overall_bitrate_kbps ?? facts.video_bitrate_kbps);
  return [size, facts.video_codec?.toUpperCase(), bitrate].filter(Boolean).join(" · ");
}

/** m:ss, or h:mm:ss from an hour. */
export function formatClock(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds < 0) return "0:00";
  const whole = Math.floor(seconds);
  const hours = Math.floor(whole / 3600);
  const minutes = Math.floor((whole % 3600) / 60);
  const rest = String(whole % 60).padStart(2, "0");
  return hours > 0 ? `${hours}:${String(minutes).padStart(2, "0")}:${rest}` : `${minutes}:${rest}`;
}

/** How the file reaches the browser: as it is, or converted by the server. */
export type PlaybackRoute = "direct" | "transcode" | "remux";

/** Whether the server produces the stream as it is read, so it has no length of its own and a seek asks again from the new place. */
export function isProduced(route: PlaybackRoute | null): boolean {
  return route === "transcode" || route === "remux";
}

/** The route for another audio track: the picture copied when a browser plays it, else converted when it can be, else copied anyway. */
export function routeForAudioTrack(info: { direct_play_likely: boolean; transcode_available: boolean }): PlaybackRoute {
  return info.direct_play_likely || !info.transcode_available ? "remux" : "transcode";
}

/** The route to start with: the file as it is when a browser likely plays it, else the conversion if there is one. */
export function firstRoute(info: { direct_play_likely: boolean; transcode_available: boolean }): PlaybackRoute {
  return info.direct_play_likely || !info.transcode_available ? "direct" : "transcode";
}

/** Whether a failed route has another to try: the direct and the copied-picture ones have the conversion, when one exists. */
export function routeAfterFailure(
  route: PlaybackRoute,
  info: { transcode_available: boolean },
): PlaybackRoute | null {
  return route !== "transcode" && info.transcode_available ? "transcode" : null;
}

export const VOLUME_KEY = "solarr.player.volume";

/** The volume last chosen, 0 (muted) included; full when none was kept or the kept value is not a volume. */
export function storedVolume(): number {
  try {
    const raw = localStorage.getItem(VOLUME_KEY);
    if (raw === null) return 1;
    const stored = Number(raw);
    return Number.isFinite(stored) && stored >= 0 && stored <= 1 ? stored : 1;
  } catch {
    return 1;
  }
}
