import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useVirtualizer } from "@tanstack/react-virtual";
import { useRef, useState } from "react";
import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { formatBytes } from "@/lib/format";
import { t, type MessageKey } from "@/lib/i18n";
import { Button } from "@/ui/Button";
import { Failed, ReadFailed } from "@/ui/Failed";

type Settings = components["schemas"]["OrphanCleanup"];
type Preview = components["schemas"]["OrphanPreview"];

const BLOCKED: Record<NonNullable<Preview["blocked"]>, MessageKey> = {
  client_unanswered: "orphans.clientUnanswered",
  mapping_unavailable: "orphans.mappingUnavailable",
  client_lists_nothing: "orphans.listsNothing",
};

const ROW_HEIGHT = 44;

const REASONS: Record<Preview["skipped"][number]["reason"], MessageKey> = {
  client_unsupported: "orphans.skip.client_unsupported",
  shared_name: "orphans.skip.shared_name",
  no_folder: "orphans.skip.no_folder",
  unmapped: "orphans.skip.unmapped",
  missing: "orphans.skip.missing",
  link: "orphans.skip.link",
  default_folder: "orphans.skip.default_folder",
  shared_folder: "orphans.skip.shared_folder",
  library_folder: "orphans.skip.library_folder",
  manual_folder: "orphans.skip.manual_folder",
};

/** The clean-up of files no download client claims in Solarr's own categories: a switch, what it leaves alone, a preview. */
export function OrphanCleanup() {
  const queryClient = useQueryClient();
  const saved = useQuery({ queryKey: ["orphan-cleanup"], queryFn: () => ok(api.GET("/settings/orphan-cleanup")) });
  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (body: Settings) => ok(api.PUT("/settings/orphan-cleanup", { body })),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["orphan-cleanup"] }),
  });
  const preview = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => ok(api.GET("/settings/orphan-cleanup/preview")),
  });
  const [draft, setDraft] = useState<string | null>(null);
  if (saved.isError) return <ReadFailed error={saved.error} />;
  if (!saved.data) return null;
  const current = saved.data;
  const text = draft ?? current.ignored.join("\n");
  const ignored = () => text.split("\n").map((line) => line.trim()).filter(Boolean);
  return (
    <section className="flex flex-col gap-2 rounded-lg border border-border-subtle bg-surface p-3 text-xs">
      <h2 className="text-sm font-medium">{t("orphans.title")}</h2>
      <p className="text-ink-muted">{t("orphans.explanation")}</p>
      <label className="flex items-center gap-2">
        <input
          type="checkbox"
          className="size-3.5"
          checked={current.enabled}
          disabled={save.isPending}
          onChange={(event) => save.mutate({ ...current, enabled: event.target.checked })}
        />
        <span>{t("orphans.enabled")}</span>
      </label>
      <label className="flex flex-col gap-1">
        <span className="text-ink-muted">{t("orphans.ignored")}</span>
        <textarea rows={3} value={text} onChange={(event) => setDraft(event.target.value)} className="rounded-md border border-border-subtle bg-canvas p-2 font-mono" />
      </label>
      <span className="flex flex-wrap items-center gap-2">
        <Button busy={save.isPending} disabled={draft === null} onClick={() => save.mutate({ ...current, ignored: ignored() }, { onSuccess: () => setDraft(null) })}>
          {t("orphans.saveIgnored")}
        </Button>
        <Button busy={preview.isPending} disabled={draft !== null} onClick={() => preview.mutate()}>{t("orphans.preview")}</Button>
        {save.isError && <Failed error={save.error} inline className="text-danger">{t("importLists.refused")}</Failed>}
        {preview.isError && <Failed error={preview.error} inline className="text-danger">{t("orphans.previewFailed")}</Failed>}
      </span>
      {preview.data && <Found preview={preview.data} />}
    </section>
  );
}

function Found({ preview }: { preview: Preview }) {
  const scrollRef = useRef<HTMLDivElement>(null);
  const entries = preview.entries;
  const virtualizer = useVirtualizer({ count: entries.length, getScrollElement: () => scrollRef.current, estimateSize: () => ROW_HEIGHT, overscan: 8 });
  if (preview.blocked) {
    return <p className="text-danger">{t(BLOCKED[preview.blocked], { client: preview.blocked_client ?? "" })}</p>;
  }
  return (
    <div className="flex flex-col gap-2">
      <p className={preview.checked === 0 ? "font-medium text-warn" : "font-medium"}>
        {preview.checked === 0
          ? t("orphans.cannot")
          : entries.length === 0
            ? t("orphans.nothing")
            : t("orphans.found", { count: entries.length, size: formatBytes(entries.reduce((sum, entry) => sum + entry.bytes, 0)) })}
      </p>
      {preview.skipped.some((skipped) => skipped.reason === "no_folder") && <p>{t("orphans.giveFolder")}</p>}
      {entries.length > 0 && <p className="text-ink-muted">{t("orphans.sabArchive")}</p>}
      {entries.length > 0 && (
        <div ref={scrollRef} className="max-h-80 overflow-y-auto rounded-md border border-border-subtle">
          <div className="relative" style={{ height: virtualizer.getTotalSize() }}>
            {virtualizer.getVirtualItems().map((item) => {
              const entry = entries[item.index];
              if (!entry) return null;
              return (
                <div key={item.key} className="absolute inset-x-0 flex items-center gap-3 border-b border-border-subtle px-3" style={{ height: item.size, transform: `translateY(${item.start}px)` }}>
                  <span className="min-w-0 flex-1">
                    <span className="block truncate font-mono" title={entry.path}>{entry.path}</span>
                    <span className="block truncate text-ink-muted">{`${entry.client} · ${entry.category}`}</span>
                  </span>
                  <span className="shrink-0 text-ink-muted">{formatBytes(entry.bytes)}</span>
                </div>
              );
            })}
          </div>
        </div>
      )}
      {preview.skipped.length > 0 && (
        <ul className="flex flex-col gap-0.5 text-ink-muted">
          {preview.skipped.map((skipped) => (
            <li key={`${skipped.client} ${skipped.category}`}>
              {t("orphans.skipped", { client: skipped.client, category: skipped.category, reason: t(REASONS[skipped.reason]) })}
              {skipped.folder && <span className="font-mono"> {skipped.folder}</span>}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
