import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useVirtualizer } from "@tanstack/react-virtual";
import { useRef } from "react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import { Button } from "@/ui/Button";
import { EmptyState } from "@/ui/EmptyState";
import { ReadFailed } from "@/ui/Failed";

type Problem = components["schemas"]["LogProblem"];

/** The search that finds a problem's lines: its job or request when it has one, else its message. */
export function linesOf(problem: Problem): string {
  const id = problem.latest.attrs?.find((attr) => attr.startsWith("job_id=") || attr.startsWith("request_id="));
  return id ?? problem.message;
}

/** Warnings and errors since the start, one row per kind; a reviewed one is dimmed until it happens again. */
export function LogProblems({ onShowLines }: { onShowLines: (query: string) => void }) {
  const queryClient = useQueryClient();
  const problems = useQuery({ queryKey: ["logs", "problems"], queryFn: () => ok(api.GET("/system/logs/problems")), refetchInterval: 5000 });
  const review = useMutation({
    mutationFn: (id: string) => ok(api.POST("/system/logs/problems/{id}/reviewed", { params: { path: { id } } })),
    onSettled: () => void queryClient.invalidateQueries({ queryKey: ["logs", "problems"] }),
  });
  const scrollRef = useRef<HTMLDivElement>(null);
  const rows = problems.data ?? [];
  const virtualizer = useVirtualizer({
    count: rows.length,
    getScrollElement: () => scrollRef.current,
    getItemKey: (index) => rows[index]?.id ?? index,
    estimateSize: () => 72,
    overscan: 6,
  });
  if (problems.isError) return <ReadFailed error={problems.error} />;
  if (problems.data && rows.length === 0) return <EmptyState title={t("logs.noProblems")} />;
  return (
    <div ref={scrollRef} className="min-h-0 flex-1 overflow-y-auto rounded-md border border-border-subtle bg-surface">
      <div className="relative" style={{ height: virtualizer.getTotalSize() }}>
        {virtualizer.getVirtualItems().map((item) => {
          const problem = rows[item.index];
          if (!problem) return null;
          return (
            <div
              key={item.key}
              ref={virtualizer.measureElement}
              data-index={item.index}
              className={`absolute inset-x-0 flex gap-3 border-b border-border-subtle px-3 py-2 text-xs ${problem.reviewed ? "opacity-60" : ""}`}
              style={{ transform: `translateY(${item.start}px)` }}
            >
              <span className={`w-12 shrink-0 font-mono ${problem.level === "ERROR" ? "text-danger" : "text-warn"}`}>{problem.level}</span>
              <span className="min-w-0 flex-1 break-words">
                <span className="font-medium">{problem.message}</span>
                {problem.shape && <span className="block font-mono text-ink-muted">{problem.shape}</span>}
                <span className="block text-ink-muted">
                  {t("logs.problemSeen", {
                    count: problem.count,
                    first: new Date(problem.first).toLocaleString(),
                    last: new Date(problem.latest.time).toLocaleString(),
                  })}
                </span>
                <details>
                  <summary className="cursor-pointer text-ink-muted">{t("logs.latestLine")}</summary>
                  <pre className="whitespace-pre-wrap font-mono">{problem.latest.attrs?.join("\n")}</pre>
                </details>
              </span>
              <span className="flex shrink-0 items-start gap-2">
                <Button onClick={() => onShowLines(linesOf(problem))}>{t("logs.showLines")}</Button>
                <Button disabled={problem.reviewed || review.isPending} onClick={() => review.mutate(problem.id)}>
                  {problem.reviewed ? t("logs.reviewed") : t("logs.markReviewed")}
                </Button>
              </span>
            </div>
          );
        })}
      </div>
    </div>
  );
}
