import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { t } from "@/lib/i18n";

import { api, ok } from "@/api/client";
import { useDebouncedValue } from "./useDebouncedValue";
import { PageHeader } from "@/ui/PageHeader";
import { ScrollText } from "lucide-react";
import { EmptyState } from "@/ui/EmptyState";
import { LogDiagnostics } from "./LogDiagnostics";
import { LogProblems } from "./LogProblems";

const LEVELS = ["", "debug", "info", "warn", "error"] as const;
type Level = (typeof LEVELS)[number];

/** What this process has logged since it started (revision 7.16). A bounded
 *  in-memory buffer, not a log file: nothing survives a restart, and raising
 *  the configured log level quiets this too. */
export function Logs() {
  const [level, setLevel] = useState<Level>("");
  const [query, setQuery] = useState("");
  const [tab, setTab] = useState<"lines" | "problems" | "diagnostics">("lines");
  const debounced = useDebouncedValue(query.trim(), 250);

  const records = useQuery({
    queryKey: ["logs", level, debounced],
    queryFn: () => ok(api.GET("/system/logs", {
      params: {
        query: {
          ...(level === "" ? {} : { level }),
          ...(debounced === "" ? {} : { q: debounced }),
          limit: 500,
        },
      },
    })),
    refetchInterval: 5000,
  });

  return (
    <div className="page-body flex h-full flex-col gap-3">
      <PageHeader
        title={t("logs.logs")}
        facts={
      <div className="flex flex-wrap items-center gap-3">
        <div className="flex gap-1" role="tablist">
          {(["lines", "problems", "diagnostics"] as const).map((option) => (
            <button
              key={option}
              type="button"
              role="tab"
              aria-selected={tab === option}
              onClick={() => setTab(option)}
              className={`rounded-md border px-2 py-1 text-xs ${
                tab === option ? "border-accent bg-active text-active-ink" : "border-border-subtle text-ink-muted hover:text-ink"
              }`}
            >
              {t(`logs.${option}`)}
            </button>
          ))}
        </div>
        {tab === "lines" && <><div className="flex gap-1">
          {LEVELS.map((option) => (
            <button
              key={option || "all"}
              type="button"
              aria-pressed={level === option}
              onClick={() => setLevel(option)}
              className={`rounded-md border px-2 py-1 text-xs capitalize ${
                level === option
                  ? "border-accent bg-active text-active-ink"
                  : "border-border-subtle text-ink-muted hover:text-ink"
              }`}
            >
              {option || t("logs.all")}
            </button>
          ))}
        </div>
        <input
          type="search"
          value={query}
          placeholder={t("logs.filter")}
          onChange={(event) => setQuery(event.target.value)}
          className="w-48 rounded-md border border-border-subtle bg-surface px-2 py-1 text-sm"
        />
        </>}
      </div>
        }
      />
      <p className="text-xs text-ink-muted">
        {t("logs.keptInMemorySinceThis")}
      </p>

      {tab === "problems" && (
        <LogProblems
          onShowLines={(wanted) => {
            setLevel("");
            setQuery(wanted);
            setTab("lines");
          }}
        />
      )}
      {tab === "diagnostics" && <LogDiagnostics />}
      {tab === "lines" && <>

      {records.isLoading && <p className="text-sm text-ink-muted">{t("mediaServers.loading")}</p>}
      {records.error !== null && <p className="text-sm text-ink-muted">{t("logs.readFailed")}</p>}
      {records.data && records.data.length === 0 && (
        <EmptyState icon={<ScrollText aria-hidden className="size-6" />} title={t("logs.nothingMatches")} />
      )}

      {records.data && records.data.length > 0 && (
        <ul className="flex min-h-0 flex-1 flex-col overflow-y-auto rounded-md border border-border-subtle bg-surface">
          {records.data.map((record, index) => (
            <li
              key={`${record.time}:${index}`}
              className="flex gap-3 border-b border-border-subtle px-3 py-1.5 font-mono text-xs last:border-b-0"
            >
              <span className="shrink-0 text-ink-muted">
                {new Date(record.time).toLocaleTimeString()}
              </span>
              <span className={`w-12 shrink-0 ${levelClass(record.level)}`}>{record.level}</span>
              <span className="min-w-0 flex-1">
                {record.message}
                {record.attrs != null && record.attrs.length > 0 && (
                  <span className="pl-2 text-ink-muted">{record.attrs.join(" ")}</span>
                )}
              </span>
            </li>
          ))}
        </ul>
      )}
      </>}
    </div>
  );
}

function levelClass(level: string): string {
  if (level === "ERROR") return "text-danger";
  if (level === "WARN") return "text-ink";
  return "text-ink-muted";
}
