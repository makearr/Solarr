import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import { t } from "@/lib/i18n";
import { Button } from "@/ui/Button";
import { ReadFailed } from "@/ui/Failed";
import { Dialog } from "@/ui/Dialog";

/** Which narrators an audiobook is wanted by: picked from the recordings on sale, or typed. */
export function NarratorsDialog({ workId, title, onClose }: { workId: number; title: string; onClose: () => void }) {
  const queryClient = useQueryClient();
  const key = ["work-narrators", workId];
  const stored = useQuery({
    queryKey: key,
    queryFn: async () => {
      const { data, error } = await api.GET("/works/{id}/narrators", { params: { path: { id: workId } } });
      if (error) throw error;
      return data;
    },
  });
  const [edited, setEdited] = useState<string[]>();
  const [typed, setTyped] = useState("");
  const preferred = edited ?? stored.data?.preferred ?? [];
  const toggle = (names: string[], on: boolean) => setEdited(on ? [...new Set([...preferred, ...names])] : preferred.filter((name) => !names.includes(name)));
  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async () => {
      const added = typed.trim();
      await ok(api.PUT("/works/{id}/narrators", { params: { path: { id: workId } }, body: { preferred: added ? [...preferred, added] : preferred } }));
    },
    onSuccess: async () => {
      setEdited(undefined);
      setTyped("");
      await queryClient.invalidateQueries({ queryKey: key });
    },
  });
  return (
    <Dialog title={t("narrators.title")} description={title} width="wide" onClose={onClose}>
      <div className="flex flex-col gap-3 text-sm">
        <p className="text-xs text-ink-muted">{t("narrators.help")}</p>
        {stored.isError && <ReadFailed error={stored.error} />}
        {stored.data && stored.data.held.length > 0 && <p>{t("narrators.held", { names: stored.data.held.join(", ") })}</p>}
        <ul className="flex flex-col gap-2">
          {preferred.map((name) => (
            <li key={name}>
              <label className="flex items-center gap-2">
                <input type="checkbox" checked onChange={() => toggle([name], false)} />
                {name}
              </label>
            </li>
          ))}
        </ul>
        {stored.data && (
          <>
            <h3 className="font-medium">{t("narrators.readings")}</h3>
            {stored.data.readings.length === 0 && <p className="text-ink-muted">{t("narrators.noReadings")}</p>}
            <ul className="flex flex-col gap-2">
              {stored.data.readings.map((reading) => (
                <li key={reading.asin}>
                  <label className="flex items-start gap-2">
                    <input
                      type="checkbox"
                      disabled={reading.narrators.length === 0}
                      checked={reading.narrators.length > 0 && reading.narrators.every((name) => preferred.includes(name))}
                      onChange={(event) => toggle(reading.narrators, event.target.checked)}
                    />
                    <span>
                      {reading.narrators.join(", ") || t("narrators.unnamed")}
                      <span className="block text-xs text-ink-muted">
                        {[
                          reading.title,
                          reading.language.toUpperCase(),
                          reading.runtime_min > 0 ? t("narrators.runtime", { hours: Math.floor(reading.runtime_min / 60), minutes: reading.runtime_min % 60 }) : "",
                          reading.abridged ? t("narrators.abridged") : "",
                          reading.synthetic ? t("narrators.synthetic") : "",
                        ]
                          .filter(Boolean)
                          .join(" · ")}
                      </span>
                    </span>
                  </label>
                </li>
              ))}
            </ul>
          </>
        )}
        <label className="flex flex-col gap-1">
          {t("narrators.other")}
          <input className="rounded-md border border-border-subtle bg-canvas px-2 py-1.5 text-sm text-ink" value={typed} onChange={(event) => setTyped(event.target.value)} />
        </label>
        {save.isError && <p className="text-danger">{(save.error as { detail?: string }).detail ?? t("narrators.failed")}</p>}
        {save.isSuccess && edited === undefined && <p className="text-ok">{t("narrators.saved")}</p>}
        <div>
          <Button variant="primary" busy={save.isPending} disabled={!stored.data || (edited === undefined && typed.trim() === "")} onClick={() => save.mutate()}>
            {t("narrators.save")}
          </Button>
        </div>
      </div>
    </Dialog>
  );
}
