import { describe, expect, it } from "vitest";

import { audioTrackLabel, describeSource, firstRoute, remuxUrl, routeForAudioTrack, formatBitrate, formatClock, isPlayableExtension, isVideoExtension, resumePoint, resumeSecond, routeAfterFailure, storedVolume, transcodeUrl, VOLUME_KEY } from "./playerModel";

describe("playerModel", () => {
  it("offers the player for media types only", () => {
    expect(isPlayableExtension("FLAC")).toBe(true);
    expect(isPlayableExtension(".mkv")).toBe(true);
    expect(isPlayableExtension("jpg")).toBe(false);
    expect(isPlayableExtension(undefined)).toBe(false);
  });

  it("starts converted only when the file is unlikely to play and a conversion exists", () => {
    expect(firstRoute({ direct_play_likely: true, transcode_available: true })).toBe("direct");
    expect(firstRoute({ direct_play_likely: false, transcode_available: true })).toBe("transcode");
    expect(firstRoute({ direct_play_likely: false, transcode_available: false })).toBe("direct");
  });

  it("falls back to a conversion once, never back", () => {
    expect(routeAfterFailure("direct", { transcode_available: true })).toBe("transcode");
    expect(routeAfterFailure("direct", { transcode_available: false })).toBeNull();
    expect(routeAfterFailure("transcode", { transcode_available: true })).toBeNull();
    expect(routeAfterFailure("remux", { transcode_available: true })).toBe("transcode");
    expect(routeAfterFailure("remux", { transcode_available: false })).toBeNull();
  });

  it("formats clocks", () => {
    expect(formatClock(65)).toBe("1:05");
    expect(formatClock(3725)).toBe("1:02:05");
    expect(formatClock(Number.NaN)).toBe("0:00");
  });

  it("asks a conversion to begin at a whole second", () => {
    expect(transcodeUrl(7, 90.9)).toBe("/api/v1/files/7/transcode?start=90&quality=original");
    expect(transcodeUrl(7, 0, "480p")).toBe("/api/v1/files/7/transcode?start=0&quality=480p");
  });

  it("asks for another audio track by its place, with or without a conversion", () => {
    expect(transcodeUrl(7, 5, "original", 2)).toBe("/api/v1/files/7/transcode?start=5&quality=original&audio_track=2");
    expect(remuxUrl(7, 90.9, 1)).toBe("/api/v1/files/7/remux?start=90&audio_track=1");
    expect(routeForAudioTrack({ direct_play_likely: true, transcode_available: false })).toBe("remux");
    expect(routeForAudioTrack({ direct_play_likely: false, transcode_available: true })).toBe("transcode");
    expect(routeForAudioTrack({ direct_play_likely: false, transcode_available: false })).toBe("remux");
  });

  it("names an audio track by language, title and layout", () => {
    expect(audioTrackLabel({ id: 0, title: "Commentary", codec: "ac3", channels: 6 })).toBe("Commentary · AC3 5.1");
    expect(audioTrackLabel({ id: 1, codec: "aac", channels: 2 })).toBe("AAC stereo");
  });

  it("describes the original file by what was measured", () => {
    expect(describeSource({ width: 1920, height: 1036, video_codec: "h264", overall_bitrate_kbps: 6240 })).toBe("1920×1036 · H264 · 6.2 Mbit/s");
    expect(describeSource({})).toBe("");
    expect(formatBitrate(850)).toBe("850 kbit/s");
  });

  it("tells video files from audio files", () => {
    expect(isVideoExtension(".MKV")).toBe(true);
    expect(isVideoExtension("flac")).toBe(false);
    expect(isVideoExtension(undefined)).toBe(false);
  });

  it("resumes at the saved second unless there is none or the file was finished", () => {
    expect(resumeSecond({ position: "125", progress: 0.3 })).toBe(125);
    expect(resumeSecond({ position: "125", progress: 1 })).toBe(0);
    expect(resumeSecond({ position: "x", progress: 0.3 })).toBe(0);
    expect(resumeSecond(null)).toBe(0);
    expect(resumeSecond(undefined)).toBe(0);
  });
});

describe("storedVolume", () => {
  it("restores a volume of zero and falls back to full for none or nonsense", () => {
    localStorage.removeItem(VOLUME_KEY);
    expect(storedVolume()).toBe(1);
    for (const [kept, want] of [["0", 0], ["0.4", 0.4], ["1", 1], ["2", 1], ["loud", 1]] as const) {
      localStorage.setItem(VOLUME_KEY, kept);
      expect(storedVolume(), kept).toBe(want);
    }
  });
});

describe("resumePoint", () => {
  const at = (position: string, progress: number) => ({ position, progress });
  it("carries on in the last file with a place, at its second", () => {
    expect(resumePoint([at("0", 1), at("90", 0.4), null])).toEqual({ index: 1, second: 90 });
  });
  it("moves to the next file once the last played one is finished", () => {
    expect(resumePoint([at("0", 1), at("0", 1), null])).toEqual({ index: 2, second: 0 });
  });
  it("stays on the last file when it is finished and there is no next", () => {
    expect(resumePoint([at("0", 1)])).toEqual({ index: 0, second: 0 });
  });
  it("starts at the first file when nothing was played", () => {
    expect(resumePoint([null, undefined])).toEqual({ index: 0, second: 0 });
  });
});
