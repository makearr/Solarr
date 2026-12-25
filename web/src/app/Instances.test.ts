import { describe, expect, it } from "vitest";

import { insecureAddress, peerStateKey } from "./Instances";

describe("insecureAddress", () => {
  it("warns only about plain HTTP beyond the own network", () => {
    expect(insecureAddress("http://solarr.example.org:5454")).toBe(true);
    expect(insecureAddress("solarr.example.org")).toBe(true);
    for (const address of ["https://solarr.example.org", "http://192.168.1.4:5454", "http://nas:5454", "http://box.lan", "http://localhost", ""]) {
      expect(insecureAddress(address), address).toBe(false);
    }
  });
});

describe("peerStateKey", () => {
  const base = { state: "active" as const, online: true, incompatible: false, refused: false };
  it("names what is wrong before online or offline", () => {
    expect(peerStateKey(base)).toBe("instances.state.online");
    expect(peerStateKey({ ...base, online: false })).toBe("instances.state.offline");
    expect(peerStateKey({ ...base, refused: true })).toBe("instances.state.refused");
    expect(peerStateKey({ ...base, incompatible: true })).toBe("instances.state.incompatible");
    expect(peerStateKey({ ...base, state: "offered", online: false })).toBe("instances.state.offered");
  });
});
