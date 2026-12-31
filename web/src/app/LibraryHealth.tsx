import { ItemPath } from "./ItemPath";
import { Link } from "@tanstack/react-router";
import { PageHeader } from "@/ui/PageHeader";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import { formatBytes } from "@/lib/format";
import { healthMessage } from "@/lib/healthMessage";
import { useLibraries } from "@/lib/resources";
import { Card } from "@/ui/Card";
import { ReadFailed } from "@/ui/Failed";
import { CheckCircle2, TriangleAlert, XCircle } from "lucide-react";

type UnprobedFile = components["schemas"]["UnprobedFile"];
type IncompleteWork = components["schemas"]["IncompleteWork"];
type RootNearReserve = components["schemas"]["RootNearReserve"];
type BlockedPresent = components["schemas"]["BlockedPresent"];
type CategoryOfflineFiles = components["schemas"]["CategoryOfflineFiles"];

/** How many entries a card lists before its full page. */
const SHOWN = 5;

/** Todo 4.8: probe coverage, unmatched files, incomplete works, roots near
 *  their own reserve, and blocked hashes still sitting in the library
 *  (ADR-53, Invariant 83 -- "reported, never touched", so nothing here
 *  removes anything). Every count is exact; every list beside one is a
 *  bounded sample (the first 20), not a second paginated browser -- "every
 *  figure a link" means a concrete instance, not that this page replaces
 *  the identification queue or the blocklist screens. */
export function LibraryHealth() {
  const libraries = useLibraries();
  const health = useQuery({
    queryKey: ["library-health"],
    queryFn: () => ok(api.GET("/library/health")),
  });

  if (health.isLoading) return <Placeholder>{t("mediaServers.loading")}</Placeholder>;
  if (health.error !== null || !health.data) {
    return <Placeholder>{t("libraryHealth.libraryHealthCouldNot")}</Placeholder>;
  }
  const report = health.data;
  const incompleteAt = libraries.data?.some((library) => library.media_type === "music") ? "/wanted/incomplete" : "/wanted";

  return (
    <div className="h-full overflow-y-auto">
      <div className="flex flex-col gap-6 p-6">
        <PageHeader title={t("nav.status")} />
        <HealthChecks />
        <p className="max-w-[70ch] text-xs text-ink-muted">{t("libraryHealth.aBlockedHashFoundHereWas")}</p>
        <div className="grid gap-4 [grid-template-columns:repeat(auto-fill,minmax(min(100%,380px),1fr))]">
        <Section title={t("libraryHealth.unprobedFiles")} count={report.unprobed_count}>
          {report.unprobed_count === 0 ? (
            <Note>{t("libraryHealth.everyFileHasMeasured")}</Note>
          ) : (
            <FileList files={report.unprobed_files.slice(0, SHOWN)} />
          )}
        </Section>

        <Section title={t("libraryHealth.unmatchedFiles")} count={report.unmatched_count} to="/review/unidentified">
          {report.unmatched_count === 0 ? (
            <Note>{t("libraryHealth.nothingIsWaitingFor")}</Note>
          ) : (
            <UnmatchedList />
          )}
        </Section>

        <Section title={t("libraryHealth.incompleteWorks")} count={report.incomplete_count} to={incompleteAt}>
          {report.incomplete_count === 0 ? (
            <Note>{t("libraryHealth.everyMonitoredWorkHas")}</Note>
          ) : (
            <IncompleteWorkList works={report.incomplete_works.slice(0, SHOWN)} />
          )}
        </Section>

        <Section title={t("libraryHealth.rootsNearReserve")} count={report.roots_near_reserve.length} to="/storage">
          {report.roots_near_reserve.length === 0 ? (
            <Note>{t("libraryHealth.noRootIsClose")}</Note>
          ) : (
            <RootList roots={report.roots_near_reserve} />
          )}
        </Section>

        <Section title={t("libraryHealth.blockedHashesPresent")} count={report.blocked_present.length} to="/settings/blocklists">
          {report.blocked_present.length === 0 ? (
            <Note>{t("libraryHealth.noBlockedHashWas")}</Note>
          ) : (
            <BlockedList entries={report.blocked_present} />
          )}
        </Section>

        <Section title={t("libraryHealth.categoriesAffectedByAn")} count={report.categories_offline_files.length} to="/storage">
          {report.categories_offline_files.length === 0 ? (
            <Note>{t("libraryHealth.noCategoryCurrentlyHas")}</Note>
          ) : (
            <CategoryOfflineList categories={report.categories_offline_files} />
          )}
        </Section>
        </div>
      </div>
    </div>
  );
}

/** What is wrong with this instance now, each line with the page that fixes it. */
function HealthChecks() {
  const health = useQuery({ queryKey: ["system-health"], queryFn: () => ok(api.GET("/system/health")) });
  const queryClient = useQueryClient();
  const dismiss = useMutation({
    mutationFn: async ({ id, hide }: { id: string; hide: boolean }) => {
      const path = "/system/health/{checkId}/dismissal";
      const params = { params: { path: { checkId: id } } };
      const { error } = hide ? await api.PUT(path, params) : await api.DELETE(path, params);
      if (error) throw error;
    },
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ["system-health"] }),
  });
  if (!health.data) return health.isError ? <ReadFailed error={health.error} /> : null;
  return (
    <ul className="divide-y divide-border-subtle rounded-lg border border-border-subtle bg-surface text-sm">
      {health.data.length === 0 && (
        <li className="flex items-center gap-2 px-4 py-2 text-ok">
          <CheckCircle2 aria-hidden className="size-4" />
          {t("dashboard.nothingNeedsAttention")}
        </li>
      )}
      {health.data.map((check) => (
        <li key={`${check.id}:${check.message}`} className="flex items-start gap-2 px-4 py-2">
          {check.severity === "error" ? <XCircle aria-hidden className="mt-0.5 size-4 shrink-0 text-danger" /> : <TriangleAlert aria-hidden className="mt-0.5 size-4 shrink-0 text-warn" />}
          <span className={check.dismissed ? "min-w-0 flex-1 text-ink-muted" : "min-w-0 flex-1"}>{healthMessage(check)}</span>
          {check.link != null && <Link to={check.link} className="shrink-0 text-xs text-accent hover:underline">{t("dashboard.fix")}</Link>}
          {check.dismissible && (
            <button type="button" disabled={dismiss.isPending} onClick={() => dismiss.mutate({ id: check.id, hide: !check.dismissed })} className="shrink-0 text-xs text-ink-muted hover:text-ink">
              {check.dismissed ? t("health.showAgain") : t("health.dismiss")}
            </button>
          )}
        </li>
      ))}
    </ul>
  );
}

function FileList({ files }: { files: UnprobedFile[] }) {
  return (
    <ul className="divide-y divide-border-subtle text-xs">
      {files.map((file) => (
        <li key={`${file.root_folder_id}:${file.rel_path}`} className="py-2">
          <div className="truncate font-mono"><ItemPath workId={file.work_id} path={file.rel_path} /></div>
          {file.ffprobe_output !== "" && (
            <details className="mt-1">
              <summary className="cursor-pointer text-ink-muted">{t("health.ffprobeOutput")}</summary>
              <pre className="mt-1 max-h-48 overflow-auto whitespace-pre-wrap font-mono text-ink-muted">{file.ffprobe_output}</pre>
            </details>
          )}
        </li>
      ))}
    </ul>
  );
}

function IncompleteWorkList({ works }: { works: IncompleteWork[] }) {
  return (
    <ul className="divide-y divide-border-subtle text-xs">
      {works.map((work) => (
        <li key={work.work_id} className="flex items-center gap-2 py-2">
          <Link
            to="/works/$id"
            params={{ id: String(work.work_id) }}
            className="truncate text-accent underline underline-offset-2"
          >
            {work.title}
          </Link>
          <span className="ml-auto shrink-0 font-mono text-ink-muted">
            {t("libraryHealth.of", { present_count: work.present_count, required_count: work.required_count ?? "?" })}
          </span>
        </li>
      ))}
    </ul>
  );
}

function RootList({ roots }: { roots: RootNearReserve[] }) {
  return (
    <ul className="divide-y divide-border-subtle text-xs">
      {roots.map((root) => (
        <li key={root.root_folder_id} className="flex items-center gap-2 py-2">
          <span className="truncate font-mono">{root.path}</span>
          <span className="ml-auto shrink-0 text-warn">
            {t("libraryHealth.freeReserve", { free_bytes: formatBytes(root.free_bytes), min_free_bytes: formatBytes(root.min_free_bytes) })}
          </span>
        </li>
      ))}
    </ul>
  );
}

function CategoryOfflineList({ categories }: { categories: CategoryOfflineFiles[] }) {
  return (
    <ul className="divide-y divide-border-subtle text-xs">
      {categories.map((category) => (
        <li key={category.category_id} className="flex items-center gap-2 py-2">
          <span className="truncate font-medium">{category.name}</span>
          <span className="ml-auto shrink-0 text-warn">
            {t("libraryHealth.ofFilesUnreachableRootOffline", { offline_files: category.offline_files.toLocaleString(), total_files: category.total_files.toLocaleString() })}
          </span>
        </li>
      ))}
    </ul>
  );
}

function BlockedList({ entries }: { entries: BlockedPresent[] }) {
  return (
    <ul className="divide-y divide-border-subtle text-xs">
      {entries.map((entry) => (
        <li key={`${entry.blocked_content_id}:${entry.media_object_id}`} className="flex flex-col gap-0.5 py-2">
          <span className="flex items-center gap-2">
            <span className="font-medium">{entry.title || t("libraryHealth.untitled")}</span>
            <span className="ml-auto shrink-0 text-danger">{entry.reason}</span>
          </span>
          <span className="truncate font-mono text-ink-muted">{entry.rel_path}</span>
        </li>
      ))}
    </ul>
  );
}

function Section({ title, count, to, children }: { title: string; count: number; to?: string; children: React.ReactNode }) {
  return (
    <Card
      title={<>{title}<span className={`font-mono font-normal ${count > 0 ? "text-ink" : "text-ink-muted"}`}>{count.toLocaleString()}</span></>}
      aside={to && count > 0 && <Link to={to} className="text-accent hover:underline">{t("libraryHealth.fullList")}</Link>}
    >
      {children}
    </Card>
  );
}

function UnmatchedList() {
  const first = useQuery({ queryKey: ["unidentified", "health"], queryFn: () => ok(api.GET("/library/unidentified", { params: { query: { limit: SHOWN } } })) });
  return (
    <ul className="divide-y divide-border-subtle text-xs">
      {(first.data?.items ?? []).map((file) => (
        <li key={file.media_object_id} className="truncate py-2">
          <Link to="/review/unidentified/$mediaObjectId" params={{ mediaObjectId: String(file.media_object_id) }} className="font-mono text-accent hover:underline">{file.rel_path}</Link>
        </li>
      ))}
    </ul>
  );
}

function Note({ children }: { children: React.ReactNode }) {
  return <p className="text-xs text-ink-muted">{children}</p>;
}

function Placeholder({ children }: { children: React.ReactNode }) {
  return <p className="p-6 text-sm text-ink-muted">{children}</p>;
}
