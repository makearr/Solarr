import { describe, expect, it } from "vitest";

import { cardsOf, changedValues, shownSettings, type Definition } from "./librarySettingsForm";

const definition = (key: string, extra: Partial<Definition>): Definition => ({
  key, name: key, help: "", section: "files", kind: "bool", tier: "normal", default: false, value: false, ...extra,
});

describe("shownSettings", () => {
  const list = [definition("switch", {}), definition("hidden", { show_when: "switch" }), definition("expert", { tier: "expert" })];

  it("leaves out a key whose switch is off and one above the tier", () => {
    expect(shownSettings(list, { switch: false }, "advanced").map((one) => one.key)).toEqual(["switch"]);
  });

  it("draws the hanging key once its switch is on in the draft", () => {
    expect(shownSettings(list, { switch: true }, "expert").map((one) => one.key)).toEqual(["switch", "hidden", "expert"]);
  });
});

describe("cardsOf", () => {
  it("groups by card in rank order and leaves a key without a card out", () => {
    const cards = cardsOf([definition("b", { card: "one", rank: 2 }), definition("a", { card: "one", rank: 1 }), definition("none", {})]);
    expect([...cards].map(([card, list]) => [card, list.map((one) => one.key)])).toEqual([["one", ["a", "b"]]]);
  });
});

describe("changedValues", () => {
  it("patches only what differs, lists compared by their words", () => {
    const list = [definition("same", { value: ["a"] }), definition("other", { value: false }), definition("undrafted", { value: true })];
    expect(changedValues(list, { same: ["a"], other: true })).toEqual({ other: true });
  });
});
