import { expect, it } from "vitest";

import { nodeQueues, nodeStatus, otherWork, withLane } from "./Nodes";

const work = (lane?: "cpu" | "gpu" | "audio") => ({ kind: "transcode.produce", group: "transcode", file: "a.mkv", done: 0, total: 0, lane });

it("counts what runs in each queue against that queue's own limit", () => {
  expect(nodeQueues({ lanes: { cpu: 1, gpu: 2 }, running: [work("gpu"), work("gpu"), work("audio"), work()] })).toEqual([
    { lane: "cpu", running: 0, limit: 1 },
    { lane: "gpu", running: 2, limit: 2 },
    { lane: "audio", running: 1, limit: 0 },
  ]);
});

it("counts conversions apart from other work", () => {
  expect(otherWork({ running: [work("gpu"), { ...work(), kind: "tags.read", group: "scan" }] })).toBe(1);
});

it("keeps only typed limits, so an emptied field follows the hardware", () => {
  expect(withLane({ gpu: 3 }, "cpu", "0")).toEqual({ gpu: 3, cpu: 0 });
  expect(withLane({ gpu: 3, cpu: 0 }, "gpu", "")).toEqual({ cpu: 0 });
});

it("names the worst news about a node first", () => {
  expect(nodeStatus({ state: "enabled", presence: "offline", paused: true })).toBe("nodes.statusOffline");
  expect(nodeStatus({ state: "enabled", presence: "online", paused: true })).toBe("nodes.statusPaused");
});
