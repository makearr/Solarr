import { describe, expect, it } from "vitest";

import type { components } from "@/api/schema";

import { libraryEntries } from "./Sidebar";

type Library = components["schemas"]["Library"];

const level = (key: string, label: string, entity: "work" | "person" | "franchise" | "organisation") => ({ key, label, entity, default_sort: "name" });
const adultLevels = [level("scenes", "Scenes", "work"), level("collections", "Collections", "franchise"), level("performers", "Performers", "person"), level("studios", "Studios", "organisation")];
const section = (id: number, kind: string): Library => ({ id, name: "Porn", media_type: "adult", kind, permission: "manage", levels: adultLevels });
const options = {
  showCollections: true,
  withDiscover: true,
  typeName: (entry: Library) => entry.media_type,
  kindLabel: (entry: Library) => ({ scenes: "Scenes", movies: "Movies", jav: "JAV" })[entry.kind ?? ""],
};

describe("libraryEntries", () => {
  it("shows a library's sections as one row each, Discover above Collections, and people and studios once", () => {
    const head = section(1, "scenes");
    const rows = libraryEntries(head, [section(2, "movies"), section(3, "jav")], options);
    expect(rows.map((row) => (row.discover ? "discover" : `${row.id}:${row.key}:${row.label}`))).toEqual([
      "1:scenes:Scenes", "2:scenes:Movies", "3:scenes:JAV", "discover", "1:collections:Collections", "1:performers:Performers", "1:studios:Studios",
    ]);
  });

  it("keeps a library of one section as its levels", () => {
    const rows = libraryEntries(section(1, "scenes"), [], { ...options, withDiscover: false });
    expect(rows.map((row) => (row.discover ? "" : row.label))).toEqual(["Scenes", "Collections", "Performers", "Studios"]);
  });
});
