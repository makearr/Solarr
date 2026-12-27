import { describe, expect, it } from "vitest";

import { isPlainClick, movedIndex, rowOfIndex, titleFolder, workOfPath } from "./panelSelection";

const click = { button: 0, ctrlKey: false, metaKey: false, shiftKey: false, altKey: false };

describe("the detail panel's selection", () => {
  it("reads a work only from a title page's address", () => {
    expect(["/library/4/works/12", "/library/4/works/12/search", "/library/4/people/12", "/works/12"].map(workOfPath))
      .toEqual([12, undefined, undefined, undefined]);
  });

  it("names the title's folder, not the root or a group inside it", () => {
    expect([
      titleFolder("Amber/Season 1/a.mkv", "/media/shows", true),
      titleFolder("Cedar/Birch (2001)/b.mkv", "/media/films", false),
      titleFolder("loose.mkv", "/media/films", true),
      titleFolder("Amber/a.mkv", undefined, false),
      titleFolder(undefined, "/media/films", false),
    ]).toEqual(["/media/shows/Amber", "/media/films/Cedar/Birch (2001)", "/media/films", "Amber", undefined]);
  });

  it("leaves modified and middle clicks to the browser", () => {
    expect([click, { ...click, button: 1 }, { ...click, ctrlKey: true }, { ...click, metaKey: true }, { ...click, shiftKey: true }].map(isPlainClick))
      .toEqual([true, false, false, false, false]);
  });

  it("moves by one sideways and by a row up and down, staying in the list", () => {
    const from = (index: number) => ["ArrowLeft", "ArrowRight", "ArrowUp", "ArrowDown"].map((key) => movedIndex(index, key, 10, 4, null));
    expect([from(0), from(5), from(9)]).toEqual([[0, 1, 0, 4], [4, 6, 1, 9], [8, 9, 5, 9]]);
  });

  it("keeps the column across group headers, or takes a short row's last", () => {
    // Two groups of 5 and 2 posters, four across: rows 0-3, 4, 5-6.
    const layout = [
      { kind: "group", label: "a" },
      { kind: "items", start: 0, end: 4 },
      { kind: "items", start: 4, end: 5 },
      { kind: "group", label: "b" },
      { kind: "items", start: 5, end: 7 },
    ] as const;
    expect([movedIndex(2, "ArrowDown", 7, 4, layout), movedIndex(4, "ArrowDown", 7, 4, layout), movedIndex(6, "ArrowUp", 7, 4, layout), movedIndex(6, "ArrowDown", 7, 4, layout)])
      .toEqual([4, 5, 4, 6]);
    expect([rowOfIndex(4, 4, layout), rowOfIndex(6, 4, layout), rowOfIndex(6, 4, null)]).toEqual([2, 4, 1]);
  });
});
