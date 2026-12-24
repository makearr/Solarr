import { expect, test } from "vitest";

import type { components } from "@/api/schema";

import { externalLinks, fileChips, fileTagChips, partState, sceneNumber } from "./workFormat";
import { formatBytes } from "@/lib/format";

type Part = components["schemas"]["WorkPart"];

const part = (over: Partial<Part>): Part => ({ id: 1, media_ref: "s01:e01", sort_key: "1", monitored: true, external_ids: [], ...over });

test("an episode shows the scene's number only where TheXEM gives one of its own", () => {
  expect([
    sceneNumber(part({ media_ref: "s01:e25", alt_numbers: { scene: "s02:e05" } })),
    sceneNumber(part({ media_ref: "s01:e01", alt_numbers: { scene: "s01:e01" } })),
    sceneNumber(part({ alt_numbers: { absolute: "1" } })),
  ]).toEqual(["S02E05", undefined, undefined]);
});

test("a part is on disk, missing once it is out, not out yet before, or not wanted", () => {
  const now = Date.parse("2026-10-09T12:00:00Z");
  const file = { media_object_id: 1, bitrate_kbps: 0, lossless: false };
  expect([
    partState(part({ file }), now),
    partState(part({ available_at: "2026-10-01T20:00:00Z" }), now),
    partState(part({ available_at: "2026-10-20T20:00:00Z" }), now),
    partState(part({ available_basis: "unannounced" }), now),
    partState(part({}), now),
    partState(part({}), now, "2026-10-20T00:00:00Z"),
    partState(part({ monitored: false, date: "2020-01-01" }), now),
  ]).toEqual(["present", "missing", "upcoming", "upcoming", "missing", "upcoming", "unmonitored"]);
});

test("a video's chips name its picture and sound; an audio file's its format", () => {
  expect(
    fileChips({
      media_object_id: 1, bitrate_kbps: 0, lossless: false, video_codec: "hevc", resolution: "1080p", hdr: "hdr10",
      audio_codec: "eac3", audio_channels: "5.1", audio_languages: ["en", "und"], subtitles: ["und"], size_bytes: 1_200_000_000,
    }),
  ).toEqual(["1080p", "HEVC", "HDR10", "EAC3 5.1", "audio: en", "subs", "1.1 GB"]);
  expect(fileChips({ media_object_id: 3, bitrate_kbps: 0, lossless: false, extension: "cbz", size_bytes: 40_000_000, pages: 22, page_short: 1988, page_long: 3056, image_format: "jpg" })).toEqual([
    "CBZ", "22 pages", "1988 x 3056 px", "jpg", "38 MB",
  ]);
  expect(fileChips({ media_object_id: 2, bitrate_kbps: 320, lossless: false, extension: "mp3", size_bytes: 9_000_000 })).toEqual(["MP3", "320 kbps", "8.6 MB"]);
  expect(formatBytes(950)).toBe("950 B");
});

test("a work links each provider's page once, and leaves out ids nobody browses", () => {
  expect(
    externalLinks([
      { provider: "tvdb", external_id: "40404" },
      { provider: "tvdb", external_id: "99" },
      { provider: "local:folder", external_id: "x" },
    ]),
  ).toEqual([{ label: "TheTVDB", href: "https://thetvdb.com/dereferrer/series/40404" }]);
});

test("a work with a Wikidata item links its English Wikipedia article", () => {
  expect(externalLinks([{ provider: "wikidata", external_id: "Q42" }])).toEqual([
    { label: "Wikipedia", href: "https://www.wikidata.org/wiki/Special:GoToLinkedPage/enwiki/Q42" },
  ]);
});

test("every file chip names the column that hides it", () => {
  const chips = fileTagChips({ media_object_id: 1, bitrate_kbps: 0, lossless: false, size_bytes: 9_000_000, video_codec: "h264", resolution: "720p", audio_codec: "aac", subtitles: ["en"], release_group: "GRP" });
  expect(chips.map((chip) => chip.column)).toEqual(["quality", "codec", "audio", "subtitles", "group", "size"]);
});
