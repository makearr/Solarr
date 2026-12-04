import { describe, expect, it } from "vitest";

import { remoteImage, setImageVersions, subjectImageVersion } from "./remoteImage";

describe("remoteImage versions", () => {
  it("changes a cropped picture's address with every crop and removal, and leaves the others alone", () => {
    const address = "https://image.tmdb.org/t/p/original/a.jpg";
    setImageVersions({ addresses: {}, works: {}, people: {} });
    const plain = remoteImage(address, "small");
    expect(plain).not.toContain("&v=");
    setImageVersions({ addresses: { [address]: 100 }, works: { "4": 100 }, people: {} });
    const cropped = remoteImage(address, "small");
    expect(cropped).toBe(`${plain}&v=100`);
    setImageVersions({ addresses: { [address]: 200 }, works: { "4": 200 }, people: {} });
    expect(remoteImage(address, "small")).toBe(`${plain}&v=200`);
    expect(remoteImage("https://image.tmdb.org/t/p/original/other.jpg", "small")).not.toContain("&v=");
    expect(subjectImageVersion("works", 4)).toBe(200);
    expect(subjectImageVersion("people", 4)).toBe(0);
    setImageVersions({ addresses: {}, works: {}, people: {} });
  });
});
