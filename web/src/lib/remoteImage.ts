export type RemoteImageSize = "thumb" | "small" | "full";

// A cropped picture keeps its address and the browser keeps the old bytes for a day: the server's version of it (it
// moves on with every crop and removal) is added to the address, so a changed picture is asked for afresh.
interface Versions {
  addresses: Record<string, number>;
  works: Record<string, number>;
  people: Record<string, number>;
}

let versions: Versions = { addresses: {}, works: {}, people: {} };

/** Takes the versions the server answered; every address built from now on carries them. */
export function setImageVersions(next: Versions) {
  versions = next;
}

/** The version of the work's or person's own picture, 0 while it was never cropped. */
export function subjectImageVersion(subject: "works" | "people", id: number): number {
  return (subject === "works" ? versions.works : versions.people)[String(id)] ?? 0;
}

/** A provider's picture as Solarr serves it from its own cache, so the browser never asks the provider's CDN. */
export function remoteImage(address: string, size: RemoteImageSize = "small"): string {
  const version = versions.addresses[address];
  const bust = version ? `&v=${version}` : "";
  return `/api/v1/images/remote?url=${encodeURIComponent(address)}&size=${size}${bust}`;
}
