import { describe, expect, it } from "vitest";

import { folderOf } from "./TakeBackMatch";

const roots = [{ id: 1, path: "/media/films" }, { id: 2, path: "/media/films/archive" }];

describe("folderOf", () => {
  it("names the deepest root folder holding the file and the folder below it", () => {
    const work = ["/media/films/archive/Some Film (2001)/a.mkv"];
    expect(folderOf(work, roots)).toEqual({ rootFolderId: 2, directory: "Some Film (2001)" });
  });

  it("answers the root itself for a file directly in it, and nothing for a file outside every root", () => {
    expect(folderOf(["/media/films/a.mkv"], roots)).toEqual({ rootFolderId: 1, directory: "" });
    expect(folderOf(["/elsewhere/a.mkv"], roots)).toBeUndefined();
  });
});
