import { useEffect } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { subscribe } from "@/lib/eventStream";
import { useIsAdministrator } from "@/lib/useAdministrator";

export type RunningConversion = components["schemas"]["RunningConversion"];

const KEY = ["transcode-running"] as const;
const PREFIX = "transcode_progress:";

interface ProgressEvent {
  readonly topic: string;
  readonly entity: string;
  readonly kind: string;
  readonly data?: RunningConversion;
}

/** The new list after one live event: a finished conversion leaves it, any other replaces its own row or joins. */
export function applyProgress(held: readonly RunningConversion[], event: ProgressEvent): RunningConversion[] {
  const id = Number(event.entity.slice(PREFIX.length));
  const rest = held.filter((one) => one.media_object_id !== id);
  if (event.kind === "finished" || !event.data) return rest;
  const row = event.data;
  const at = held.findIndex((one) => one.media_object_id === id);
  return at < 0 ? [...rest, row] : [...held.slice(0, at), row, ...held.slice(at + 1).filter((one) => one.media_object_id !== id)];
}

/** The conversions running now: read once, then kept current by the live stream, never by polling. Administrators only. */
export function useRunningConversions(): RunningConversion[] {
  const administrator = useIsAdministrator();
  const queryClient = useQueryClient();
  const running = useQuery({ queryKey: KEY, enabled: administrator, retry: false, queryFn: async () => (await ok(api.GET("/transcode/running"))).items });
  useEffect(() => {
    if (!administrator) return;
    return subscribe<ProgressEvent>({
      topics: ["library"],
      onEvents: (events) => {
        const mine = events.filter((event) => event.entity.startsWith(PREFIX));
        if (mine.length === 0) return;
        queryClient.setQueryData<RunningConversion[]>(KEY, (held) => mine.reduce(applyProgress, held ?? []));
      },
      // Events were missed: read the list again.
      onResync: () => void queryClient.invalidateQueries({ queryKey: KEY }),
    });
  }, [administrator, queryClient]);
  return running.data ?? [];
}
