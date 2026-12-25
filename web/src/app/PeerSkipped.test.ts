import { describe, expect, it } from "vitest";

import { nextAfter } from "./PeerSkipped";

describe("nextAfter", () => {
  const page = { titles: [{ peer_work_id: 4, title: "b", year: 0, reason: "failed" as const, asked: false }], more: true, declined: 0, ambiguous: 0, no_ids: 0, failed: 1, files_pending: 0 };

  it("continues after the last title only where there is more", () => {
    expect(nextAfter(page)).toEqual({ title: "b", id: 4 });
    expect(nextAfter({ ...page, more: false })).toBeUndefined();
    expect(nextAfter({ ...page, titles: [] })).toBeUndefined();
  });
});
