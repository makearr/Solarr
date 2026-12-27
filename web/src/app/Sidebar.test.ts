import { describe, expect, it } from "vitest";

import type { components } from "@/api/schema";

import { libraryEntries } from "./Sidebar";

type Library = components["schemas"]["Library"];
type Level = Library["levels"][number];

const level = (key: string, label: string, entity: Level["entity"]): Level => ({ key, label, entity, default_sort: "name" });
const library = (id: number, mediaType: string, kind: string | undefined, levels: Level[]): Library =>
  ({ id, name: "Lib", media_type: mediaType, kind, permission: "manage", levels });

const options = {
  showCollections: true,
  withDiscover: true,
  typeName: (entry: Library) => ({ tv: "Series", movie: "Movies", adult: "Scenes", music: "Albums" })[entry.media_type] ?? entry.media_type,
  kindLabel: (entry: Library) => ({ scenes: "Scenes", movies: "Movies", jav: "JAV", anime: "Series" })[entry.kind ?? ""],
};
const labels = (rows: ReturnType<typeof libraryEntries>) => rows.map((row) => (row.discover ? "Discover" : row.label));
const places = (rows: ReturnType<typeof libraryEntries>) => rows.map((row) => (row.discover ? "discover" : `${row.id}:${row.key}`));

const collections = level("collections", "Collections", "franchise");

describe("libraryEntries", () => {
  it("lists an anime-like library's works, then what spans it", () => {
    const head = library(4, "tv", "anime", [level("series", "Series", "work"), collections, level("cast", "Cast", "person"), level("networks", "Studios", "organisation")]);
    const films = library(5, "movie", undefined, [level("movies", "Movies", "work"), collections, level("cast", "Cast", "person"), level("studios", "Studios", "organisation")]);
    const rows = libraryEntries(head, [films], options);

    expect(labels(rows)).toEqual(["Series", "Movies", "Discover", "Collections", "Cast", "Studios"]);
    expect(places(rows)).toEqual(["4:series", "5:movies", "discover", "4:collections", "4:cast", "4:networks"]);
  });

  it("names an adult-like library's sections by kind and a further type's works by type", () => {
    const levels = [level("scenes", "Scenes", "work"), collections, level("performers", "Performers", "person"), level("studios", "Studios", "organisation")];
    const rows = libraryEntries(
      library(6, "adult", "scenes", levels),
      [library(7, "movie", undefined, [level("movies", "Movies", "work"), collections]), library(8, "adult", "jav", levels)],
      options,
    );

    expect(labels(rows)).toEqual(["Scenes", "Movies", "JAV", "Discover", "Collections", "Performers", "Studios"]);
  });

  it("keeps the levels ahead of the works there, as in a music library", () => {
    const rows = libraryEntries(
      library(1, "music", undefined, [
        level("artists", "Artists", "person"), level("albums", "Albums", "work"), level("tracks", "Tracks", "work_part"),
        level("videos", "Videos", "work"), collections, level("labels", "Labels", "organisation"),
      ]),
      [],
      options,
    );

    expect(labels(rows)).toEqual(["Artists", "Albums", "Tracks", "Videos", "Discover", "Collections", "Labels"]);
  });

  it("keeps crossovers reachable: under Collections while collections are not listed, beside them while they are", () => {
    const head = library(2, "tv", undefined, [level("series", "Series", "work"), collections, level("crossovers", "Crossovers", "collection")]);

    const hidden = libraryEntries(head, [], { ...options, showCollections: false, withDiscover: false });
    expect(labels(hidden)).toEqual(["Series", "Collections"]);
    expect(places(hidden)).toEqual(["2:series", "2:crossovers"]);
    expect(places(libraryEntries(head, [], { ...options, withDiscover: false }))).toEqual(["2:series", "2:collections", "2:crossovers"]);
  });

  it("says the type where two label the same, and leaves out what is switched off", () => {
    const rows = libraryEntries(
      library(2, "tv", undefined, [level("series", "Films", "work"), collections]),
      [library(3, "movie", undefined, [level("movies", "Films", "work")])],
      { ...options, showCollections: false, withDiscover: false },
    );

    expect(labels(rows)).toEqual(["Films", "Films \u00b7 Movies"]);
  });
});
