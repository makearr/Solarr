import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import { invalidateWorkLists } from "@/lib/resources";

/** Only a musicbrainz:release-group candidate can be confirmed today
 *  (internal/media/music.ErrUnsupportedProvider) -- other strategies (hash,
 *  fingerprint) do not carry a provider id the resolve action can look a
 *  title up from. */
export function ResolveAction({ file, label = t("similarVideos.confirm") }: { file: components["schemas"]["UnidentifiedFile"]; label?: string }) {
  const queryClient = useQueryClient();
  const [confirming, setConfirming] = useState(false);
  const resolve = useMutation({
    mutationFn: async () => {
      const best = file.candidates[0];
      if (best?.provider === undefined || best.external_id === undefined) return;
      await ok(api.POST("/library/unidentified/{mediaObjectId}/resolve", {
        params: { path: { mediaObjectId: file.media_object_id } },
        body: { provider: best.provider, external_id: best.external_id },
      }));
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["unidentified"] });
      // A placed file adds to a work, or adds the work.
      invalidateWorkLists(queryClient);
    },
  });
  const best = file.candidates[0];
  if (best?.provider !== "musicbrainz:release-group" || best.external_id === undefined) return null;

  if (!confirming) {
    return (
      <button
        type="button"
        onClick={() => setConfirming(true)}
        className="rounded-md border border-border-subtle px-2 py-0.5 text-xs text-ink-muted
                   hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2
                   focus-visible:outline-accent"
      >
        {label}
      </button>
    );
  }
  return (
    <span className="flex items-center gap-1 text-xs">
      <button
        type="button"
        onClick={() => {
          setConfirming(false);
          resolve.mutate();
        }}
        className="rounded-md bg-accent-fill px-2 py-0.5 text-accent-ink focus-visible:outline-2
                   focus-visible:outline-offset-2 focus-visible:outline-accent"
      >
        {t("unidentified.yesThisOne")}
      </button>
      <button
        type="button"
        onClick={() => setConfirming(false)}
        className="rounded-md border border-border-subtle px-2 py-0.5 text-ink-muted hover:text-ink"
      >
        {t("mediaServers.cancel")}
      </button>
    </span>
  );
}
