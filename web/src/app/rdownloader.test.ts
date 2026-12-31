import { describe, expect, it } from "vitest";

import type { components } from "@/api/schema";

import { twinOf, withoutTwins } from "./rdownloader";

const row = (id: number, impl: string, base_url: string) => ({ id, impl, base_url }) as components["schemas"]["Downloader"];

describe("the rDownloader pair", () => {
  it("shows one row for the two protocols at one address, and keeps a lone one", () => {
    const list = [row(1, "rdownloader", "http://a"), row(2, "rdownloader_torrent", "http://a"), row(3, "rdownloader_torrent", "http://b")];
    expect(withoutTwins(list).map((one) => one.id)).toEqual([1, 3]);
    expect(twinOf(list, list[0]!)?.id).toBe(2);
    expect(twinOf(list, list[2]!)).toBeUndefined();
  });
});
