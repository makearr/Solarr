import { useMutation, useQueries, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useSearch } from "@tanstack/react-router";
import { CheckCircle2 } from "lucide-react";
import { useState, type ReactNode } from "react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t, type MessageKey } from "@/lib/i18n";
import { invalidateWorkLists, useCategories } from "@/lib/resources";
import { Button } from "@/ui/Button";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { EmptyState } from "@/ui/EmptyState";

import { describeBest } from "./describeBest";
import { useReviewCounts } from "./navBadges";
import { ResolveAction } from "./ResolveAction";
import { useFreshDuplicateFigure } from "./useFreshDuplicateFigure";
import { useViewer } from "./useViewer";
import { isTierVisible } from "@/lib/useTier";

const SHOWN = 5;

type Finding = components["schemas"]["Finding"];

/** Everything that waits for a decision: the kinds one below another, each its count, first rows and the way to all of them. */
export function ReviewAll() {
  const { category_id: selected } = useSearch({ strict: false }) as { category_id?: string | number };
  const categoryId = selected === undefined ? undefined : Number(selected);
  const viewer = useViewer();
  const { byPath, more } = useReviewCounts(viewer, selected);
  const queryClient = useQueryClient();
  const categories = useCategories();
  const heads = (categories.data ?? []).filter((category) => category.library_id == null && (categoryId === undefined || category.id === categoryId));

  const unidentified = useQuery({
    queryKey: ["unidentified", "first", categoryId ?? "all"],
    queryFn: () => ok(api.GET("/library/unidentified", { params: { query: { category_id: categoryId, limit: SHOWN } } })),
  });
  // Duplicates are an advanced matter: the normal tier has no page for them.
  const duplicatesShown = isTierVisible(viewer.tier, "advanced");
  const duplicates = useQueries({
    queries: (duplicatesShown ? heads : []).map((category) => ({
      queryKey: ["duplicates", "first", category.id],
      queryFn: () => ok(api.GET("/categories/{id}/duplicates", { params: { path: { id: category.id }, query: { limit: SHOWN } } })),
      refetchInterval: (query: { state: { data?: { checking: boolean } } }) => (query.state.data?.checking ? 4000 : false),
    })),
  });
  useFreshDuplicateFigure(duplicates.map((report) => report.data?.checked_at).join("|"));
  const checks = useQueries({
    queries: heads.map((category) => ({
      queryKey: ["library-check", category.id],
      queryFn: () => ok(api.GET("/categories/{id}/check", { params: { path: { id: category.id } } })),
    })),
  });
  const defects = useQuery({
    queryKey: ["defects", "first", categoryId ?? "all"],
    queryFn: () => ok(api.GET("/library/defects", { params: { query: { category_id: categoryId, limit: SHOWN } } })),
  });
  const findings = useQuery({
    queryKey: ["findings", "first", categoryId ?? "all"],
    enabled: viewer.administrator,
    queryFn: () => ok(api.GET("/library/findings", { params: { query: { category_id: categoryId, state: "open", limit: 100 } } })),
  });
  const requests = useQuery({
    queryKey: ["requests", "first"],
    enabled: viewer.administrator,
    queryFn: () => ok(api.GET("/requests", { params: { query: { state: "PENDING", limit: SHOWN } } })),
  });

  const counted = () => void queryClient.invalidateQueries({ queryKey: ["files-counts"] });
  const keep = useMutation({
    mutationFn: ({ library, work }: { library: number; work: number }) => ok(api.POST("/categories/{id}/check/keep", { params: { path: { id: library } }, body: { work_ids: [work] } })),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["library-check"] });
      void queryClient.invalidateQueries({ queryKey: ["library-kept"] });
      counted();
    },
  });
  const [asking, setAsking] = useState<{ library: number; file: number }>();
  const rerequest = useMutation({
    mutationFn: ({ library, file }: { library: number; file: number }) =>
      ok(api.POST("/categories/{id}/defects/resolve", { params: { path: { id: library } }, body: { action: "rerequest", ids: [file] } })),
    onSuccess: (result) => {
      setAsking(undefined);
      void queryClient.invalidateQueries({ queryKey: ["defects"] });
      counted();
      invalidateWorkLists(queryClient);
      for (const id of result.work_ids) void api.POST("/works/{id}/grab", { params: { path: { id } } });
    },
  });
  const dismiss = useMutation({
    mutationFn: (ids: number[]) => ok(api.POST("/library/findings/dismiss", { body: { ids } })),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["findings"] }),
  });
  const approve = useMutation({
    mutationFn: (id: number) => ok(api.POST("/requests/{id}/approve", { params: { path: { id } } })),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["requests"] });
      invalidateWorkLists(queryClient);
    },
  });

  const link = "min-w-0 flex-1 truncate font-medium hover:text-accent";
  const note = "shrink-0 text-xs text-ink-muted";
  const sections: Section[] = [
    {
      path: "/review/unidentified", title: t("files.tab.unidentified"),
      rows: (unidentified.data?.items ?? []).map((file) => ({
        key: String(file.media_object_id),
        body: (
          <>
            <Link to="/review/unidentified/$mediaObjectId" params={{ mediaObjectId: String(file.media_object_id) }} className={link}>{file.rel_path}</Link>
            <span className={`${note} max-w-80 truncate max-md:hidden`}>{describeBest(file)}</span>
            {isSure(file) ? <ResolveAction file={file} label={t("reviewAll.accept")} /> : (
              <Link to="/review/unidentified/$mediaObjectId" params={{ mediaObjectId: String(file.media_object_id) }} className={action}>{t("reviewAll.choose")}</Link>
            )}
          </>
        ),
      })),
    },
    {
      path: "/review/duplicates", title: t("files.tab.duplicates"),
      rows: duplicates.flatMap((report, index) => (report.data?.groups ?? []).map((group) => ({
        key: `${heads[index]!.id}|${group.artist}|${group.title}|${group.copies[0]?.media_object_id}`,
        body: (
          <>
            <span className="min-w-0 flex-1 truncate font-medium">{[group.artist, group.title].filter(Boolean).join(" - ")}</span>
            <span className={note}>{t("reviewAll.copies", { count: group.copies.length })}</span>
            <Link to="/review/duplicates" search={{ category_id: heads[index]!.id } as never} className={action}>{t("reviewAll.choose")}</Link>
          </>
        ),
      }))).slice(0, SHOWN),
    },
    {
      path: "/review/wrong-library", title: t("nav.wrongLibrary"),
      rows: checks.flatMap((check) => check.data?.misplaced ?? []).slice(0, SHOWN).map((work) => ({
        key: String(work.work_id),
        body: (
          <>
            <Link to="/works/$id" params={{ id: String(work.work_id) }} className={link}>{work.title}</Link>
            <span className={`${note} max-w-80 truncate max-md:hidden`}>{work.suggestion.reason}</span>
            <Button disabled={keep.isPending} onClick={() => keep.mutate({ library: work.from_category_id, work: work.work_id })}>{t("libraryCheck.rightLibrary")}</Button>
          </>
        ),
      })),
    },
    {
      path: "/review/defective", title: t("files.tab.defective"),
      rows: (defects.data?.items ?? []).map((defect) => {
        const library = defect.category_id ?? categoryId;
        return {
          key: String(defect.media_object_id),
          body: (
            <>
              <span className="min-w-0 flex-1 truncate font-medium" title={defect.path}>{defect.work_title || defect.path}</span>
              <span className={note}>{t(`defects.reason.${defect.reason}` as MessageKey)}</span>
              {library !== undefined && <Button onClick={() => setAsking({ library, file: defect.media_object_id })}>{t("reviewAll.rerequest")}</Button>}
            </>
          ),
        };
      }),
    },
    {
      path: "/review/problems", title: t("nav.problems"),
      rows: byFile(findings.data?.items ?? []).slice(0, SHOWN).map((problems) => {
        const first = problems[0]!;
        return {
          key: String(first.id),
          body: (
            <>
              <span className="min-w-0 flex-1">
                <span className="block truncate font-medium" title={first.path}>{first.path}</span>
                <span className="block truncate text-xs text-ink-muted">{problems.map((finding) => t(`finding.${finding.check}.label` as MessageKey)).join(", ")}</span>
              </span>
              {first.work_id !== undefined
                ? <Link to="/works/$id" params={{ id: String(first.work_id) }} className={action}>{t("reviewAll.details")}</Link>
                : <Link to="/review/problems" search={{ category_id: selected } as never} className={action}>{t("reviewAll.details")}</Link>}
              <Button disabled={dismiss.isPending} onClick={() => dismiss.mutate(problems.map((finding) => finding.id))}>{t("reviewAll.dismiss")}</Button>
            </>
          ),
        };
      }),
    },
    {
      path: "/review/requests", title: t("sections.requests"),
      rows: (requests.data?.items ?? []).map((request) => ({
        key: String(request.id),
        body: (
          <>
            <span className="min-w-0 flex-1 truncate font-medium">{request.title}</span>
            <span className={note}>{request.username}</span>
            <Button disabled={approve.isPending} onClick={() => approve.mutate(request.id)}>{t("requests.approve")}</Button>
          </>
        ),
      })),
    },
  ];
  const shown = sections.filter((section) => (duplicatesShown || section.path !== "/review/duplicates")).filter((section) => (byPath[section.path] ?? 0) > 0 || section.rows.length > 0);
  const loading = unidentified.isPending || defects.isPending;

  return (
    <div className="page-body flex flex-col gap-3">
      {!loading && shown.length === 0 && <EmptyState icon={<CheckCircle2 aria-hidden className="size-6" />} title={t("reviewAll.nothing")} />}
      {shown.map((section) => (
        <section key={section.path} className="rounded-lg border border-border-subtle bg-surface">
          <header className="flex items-center gap-2 border-b border-border-subtle px-4 py-2">
            <h2 className="text-sm font-medium">{section.title}</h2>
            {/* A check not counted yet has no figure; the rows below are only its first. */}
            {byPath[section.path] !== undefined && (
              <span className="rounded-full bg-active px-2 text-xs tabular-nums text-active-ink">
                {byPath[section.path]!.toLocaleString()}{section.path === "/review/requests" && more ? "+" : ""}
              </span>
            )}
            <Link to={section.path as never} search={{ category_id: selected } as never} className="ml-auto text-xs text-accent hover:underline">
              {t("reviewAll.showAll")}
            </Link>
          </header>
          <ul>
            {section.rows.map((row) => (
              <li key={row.key} className="flex items-center gap-3 border-b border-border-subtle/60 px-4 py-2 text-sm last:border-b-0">{row.body}</li>
            ))}
          </ul>
        </section>
      ))}
      {asking && (
        <ConfirmDialog
          title={t("defects.confirmRerequest", { count: 1 })}
          consequence={t("defects.rerequestConsequence")}
          confirmLabel={t("defects.rerequest", { count: 1 })}
          busy={rerequest.isPending}
          onConfirm={() => rerequest.mutate(asking)}
          onCancel={() => setAsking(undefined)}
        />
      )}
    </div>
  );
}

/** A candidate the app can confirm itself and is confident of. */
function isSure(file: components["schemas"]["UnidentifiedFile"]): boolean {
  const best = file.candidates[0];
  return best?.provider === "musicbrainz:release-group" && best.external_id !== undefined && best.confidence >= 0.9;
}

/** Problems of one file together, in the order the files first appear. */
function byFile(findings: readonly Finding[]): Finding[][] {
  const files = new Map<string, Finding[]>();
  for (const finding of findings) {
    const key = finding.media_object_id !== undefined ? String(finding.media_object_id) : finding.path;
    files.set(key, [...(files.get(key) ?? []), finding]);
  }
  return [...files.values()];
}

interface Section {
  path: string;
  title: string;
  rows: { key: string; body: ReactNode }[];
}

const action = "shrink-0 rounded-md border border-border-subtle px-2 py-1 text-xs text-ink-muted hover:text-ink";
