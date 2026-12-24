import { describe, expect, it } from "vitest";

import { bitsApart, closestToTarget, namesOtherEpisodes } from "./SimilarVideos";

describe("bitsApart", () => {
  it("counts the differing bits of two 64-bit hashes", () => {
    expect(bitsApart("0000000000000000", "0000000000000000")).toBe(0);
    expect(bitsApart("ffffffffffffffff", "0000000000000000")).toBe(64);
    expect(bitsApart("00000000000000f0", "000000000000000f")).toBe(8);
  });
});

describe("closestToTarget", () => {
  const video = (id: number, size: number, off?: number) => ({ media_object_id: id, size_bytes: size, file: { target_size_pct: off } }) as Parameters<typeof closestToTarget>[0][number];
  it("keeps the file nearest its target, the larger on a tie, and the largest when no target judges", () => {
    expect(closestToTarget([video(1, 900, 180), video(2, 500, 102), video(3, 700)]).media_object_id).toBe(2);
    expect(closestToTarget([video(1, 500, 110), video(2, 600, 110)]).media_object_id).toBe(2);
    expect(closestToTarget([video(1, 500), video(2, 900), video(3, 700)]).media_object_id).toBe(2);
  });
});

describe("namesOtherEpisodes", () => {
  it("flags two episode numbers of one series, not one broadcast filed under two series", () => {
    const oneSeries = [
      { path: "Invented Show/Season 1/Invented Show - S01E02.mkv", work_id: 7 },
      { path: "Invented Show/Season 1/Invented Show - S01E05.mkv", work_id: 7 },
    ];
    const twoSeries = [
      { path: "Invented Show/Season 1/Invented Show - S01E02.mkv", work_id: 7 },
      { path: "Other Show/Season 2023/Other Show - S2023E45.mkv", work_id: 8 },
    ];
    const sameEpisode = [
      { path: "Invented Show/Season 1/Invented Show - S01E02.mkv", work_id: 7 },
      { path: "Invented Show/Season 1/Invented Show - s01e02 - Copy.mkv", work_id: 7 },
    ];
    expect([namesOtherEpisodes(oneSeries), namesOtherEpisodes(twoSeries), namesOtherEpisodes(sameEpisode)]).toEqual([true, false, false]);
  });
});
