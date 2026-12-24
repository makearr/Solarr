import { useQuery } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t, type MessageKey } from "@/lib/i18n";
import { useDebouncedValue } from "./useDebouncedValue";

const WARNINGS: Record<components["schemas"]["RootFolderWarning"]["code"], MessageKey> = {
  inside_root: "pathWarnings.inside_root",
  holds_root: "pathWarnings.holds_root",
  overlaps_download: "pathWarnings.overlaps_download",
  container_layer: "pathWarnings.container_layer",
};

/** What is wrong or doubtful about a folder before it becomes a library root (administrators). */
export function PathWarnings({ path, hideProblem }: { path: string; hideProblem?: boolean }) {
  const debounced = useDebouncedValue(path.trim(), 400);
  const check = useQuery({
    queryKey: ["rootfolder-check", debounced],
    queryFn: () => ok(api.GET("/rootfolders/check", { params: { query: { path: debounced } } })),
    enabled: debounced !== "",
  });
  if (!check.data || debounced !== path.trim()) return null;
  return (
    <div className="flex flex-col gap-0.5 text-xs">
      {check.data.problem && !hideProblem && <span className="text-danger">{check.data.problem}</span>}
      {check.data.warnings.map((warning) => (
        <span key={`${warning.code} ${warning.path ?? ""}`} className="text-warn">
          {t(WARNINGS[warning.code], { path: warning.path ?? "" })}
        </span>
      ))}
    </div>
  );
}
