import { afterEach, describe, expect, it, vi } from "vitest";

afterEach(() => {
  document.head.innerHTML = "";
  vi.resetModules();
  window.history.replaceState(null, "", "/");
});

async function loaded(meta: string) {
  document.head.innerHTML = meta;
  vi.resetModules();
  return import("./base");
}

describe("base path", () => {
  it("is nothing at the root", async () => {
    const base = await loaded("");
    expect(base.underBase("/about")).toBe("/about");
    window.history.replaceState(null, "", "/setup");
    expect(base.pagePath()).toBe("/setup");
  });

  it("comes from the page the server wrote", async () => {
    const base = await loaded('<meta name="solarr-base" content="/music/solarr">');
    expect(base.underBase("/about")).toBe("/music/solarr/about");
    window.history.replaceState(null, "", "/music/solarr/setup");
    expect(base.pagePath()).toBe("/setup");
    const { API_PREFIX } = await import("@/api/client");
    expect(API_PREFIX).toBe("/music/solarr/api/v1");
  });
});
