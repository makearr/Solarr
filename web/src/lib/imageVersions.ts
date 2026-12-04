import type { QueryClient } from "@tanstack/react-query";

import { api, ok } from "@/api/client";

import { setImageVersions } from "./remoteImage";

export const IMAGE_VERSIONS_KEY = ["image-versions"] as const;

/** Reads the versions of the cropped pictures and hands them to the address builders. */
export async function loadImageVersions() {
  const versions = await ok(api.GET("/images/versions"));
  setImageVersions(versions);
  return versions;
}

/** Asks again after a crop or its removal, so the next address built carries the new version. */
export function refreshImageVersions(queryClient: QueryClient) {
  return queryClient.fetchQuery({ queryKey: IMAGE_VERSIONS_KEY, queryFn: loadImageVersions, staleTime: 0 });
}
