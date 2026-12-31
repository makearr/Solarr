import { expect, it } from "vitest";

import { switchesOf } from "./PeerDetail";

it("offers the switches the direction of a link allows", () => {
  expect(switchesOf({ direction: "off" })).toEqual(["sync_watch"]);
  expect(switchesOf({ direction: "pull" })).toEqual(["sync_removals", "accept_new", "sync_watch"]);
  expect(switchesOf({ direction: "serve" })).toEqual(["send_new", "keep_removals", "sync_watch"]);
  expect(switchesOf({ direction: "both" })).toHaveLength(5);
});
