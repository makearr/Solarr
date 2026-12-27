import { describe, expect, it } from "vitest";

import type { MediaTypeInfo } from "@/lib/useMediaTypes";

import { leadRoles } from "./PeopleIndex";

const type = (key: string, image: string, roles: { key: string; lead?: boolean; character?: boolean }[]) =>
  ({ key, work_image: image, roles }) as unknown as MediaTypeInfo;

describe("the roles a library's people page opens on", () => {
  const types = [
    type("tv", "poster", [{ key: "creator", lead: true }, { key: "actor", character: true }]),
    type("movie", "poster", [{ key: "director", lead: true }, { key: "actor", character: true }]),
    type("music", "cover", [{ key: "artist", lead: true }, { key: "composer" }]),
  ];

  it("is every member's, each once", () => {
    expect([leadRoles(types, ["tv", "movie"]), leadRoles(types, ["music", "tv"]), leadRoles(types, [])]).toEqual([["actor"], ["actor", "artist"], []]);
  });
});
