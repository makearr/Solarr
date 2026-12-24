import { describe, expect, it } from "vitest";

import { setupSteps, shownSteps, type SetupState } from "./setupSteps";

const empty: SetupState = { libraries: 0, rootFolders: 0, indexers: 0, downloaders: 0, providers: [], mediaServers: 0, notifications: 0, backups: 0, arrApps: 0 };
const answering = { enabled: true, needs_key: false, status: "answering" };
const done = (state: SetupState) => setupSteps(state).filter((step) => step.done).map((step) => step.key);

describe("setupSteps", () => {
  it("ticks what the configuration holds", () => {
    expect(done(empty)).toEqual([]);
    expect(done({ ...empty, libraries: 1 })).toEqual([]);
    expect(done({ libraries: 1, rootFolders: 1, indexers: 1, downloaders: 1, providers: [answering], mediaServers: 1, notifications: 1, backups: 1, arrApps: 1 }))
      .toEqual(["library", "metadata", "indexer", "downloader", "mediaServer", "notification", "backup", "arr"]);
  });

  it("does not call metadata reachable while a source waits for a key or none answers", () => {
    expect(done({ ...empty, providers: [answering, { enabled: true, needs_key: true, status: "answering" }] })).toEqual([]);
    expect(done({ ...empty, providers: [answering, { enabled: true, needs_key: false, status: "key_rejected" }] })).toEqual([]);
    expect(done({ ...empty, providers: [{ enabled: true, needs_key: false, status: "failing" }] })).toEqual([]);
    expect(done({ ...empty, providers: [answering, { enabled: false, needs_key: true, status: "answering" }] })).toEqual(["metadata"]);
  });

  it("drops hidden steps and goes away when the rest is done", () => {
    const steps = setupSteps({ ...empty, libraries: 1, rootFolders: 1 });
    expect(shownSteps(steps, ["arr"]).map((step) => step.key)).toEqual(["library", "metadata", "indexer", "downloader", "mediaServer", "notification", "backup"]);
    expect(shownSteps(steps, steps.filter((step) => !step.done).map((step) => step.key))).toEqual([]);
  });
});
