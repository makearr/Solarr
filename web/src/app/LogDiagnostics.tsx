import { useMutation } from "@tanstack/react-query";
import { useVirtualizer } from "@tanstack/react-virtual";
import { useRef, useState } from "react";

import { api, API_PREFIX, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import { Button } from "@/ui/Button";
import { Failed } from "@/ui/Failed";

type Bundle = components["schemas"]["Diagnostics"];

/** A redacted bundle to attach to a bug report: read line by line here, then downloaded. Nothing is uploaded. */
export function LogDiagnostics() {
  const [hidePaths, setHidePaths] = useState(false);
  const build = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (hide: boolean) => ok(api.POST("/system/diagnostics", { body: { hide_paths: hide } })),
  });
  return (
    <div className="flex min-h-0 flex-1 flex-col gap-2 text-xs">
      <p className="text-ink-muted">{t("diagnostics.explanation")}</p>
      <span className="flex flex-wrap items-center gap-3">
        <label className="flex items-center gap-2">
          <input type="checkbox" className="size-3.5" checked={hidePaths} onChange={(event) => { setHidePaths(event.target.checked); build.reset(); }} />
          <span>{t("diagnostics.hidePaths")}</span>
        </label>
        <Button busy={build.isPending} onClick={() => build.mutate(hidePaths)}>{t("diagnostics.prepare")}</Button>
        {build.data && (
          <a className="rounded-md border border-border-subtle px-2 py-1" href={`${API_PREFIX}/system/diagnostics/${build.data.id}`} download>
            {t("diagnostics.download")}
          </a>
        )}
        {build.isError && <Failed error={build.error} inline className="text-danger">{t("diagnostics.failed")}</Failed>}
      </span>
      {build.data && <Lines bundle={build.data} />}
    </div>
  );
}

function Lines({ bundle }: { bundle: Bundle }) {
  const lines = bundle.files.flatMap((file) => [
    { text: file.name, heading: true },
    ...file.text.split("\n").map((text) => ({ text, heading: false })),
  ]);
  const scrollRef = useRef<HTMLDivElement>(null);
  const virtualizer = useVirtualizer({ count: lines.length, getScrollElement: () => scrollRef.current, estimateSize: () => 18, overscan: 20 });
  return (
    <div ref={scrollRef} className="min-h-0 flex-1 overflow-auto rounded-md border border-border-subtle bg-surface font-mono">
      <div className="relative" style={{ height: virtualizer.getTotalSize() }}>
        {virtualizer.getVirtualItems().map((item) => {
          const line = lines[item.index];
          if (!line) return null;
          return (
            <div key={item.key} ref={virtualizer.measureElement} data-index={item.index}
              className={`absolute inset-x-0 whitespace-pre-wrap break-all px-3 ${line.heading ? "border-t border-border-subtle font-medium" : ""}`}
              style={{ transform: `translateY(${item.start}px)` }}>
              {line.text || " "}
            </div>
          );
        })}
      </div>
    </div>
  );
}
