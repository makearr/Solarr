export type RemoteImageSize = "thumb" | "small" | "full";

// A cropped picture keeps its address and the browser keeps the old bytes for a day: the version is the cache buster.
let version = 0;

/** Pictures asked for from now on are asked for again, so a new crop shows. */
export function bumpRemoteImages() {
  version += 1;
}

/** A provider's picture as Solarr serves it from its own cache, so the browser never asks the provider's CDN. */
export function remoteImage(address: string, size: RemoteImageSize = "small"): string {
  const bust = version > 0 ? `&v=${version}` : "";
  return `/api/v1/images/remote?url=${encodeURIComponent(address)}&size=${size}${bust}`;
}
