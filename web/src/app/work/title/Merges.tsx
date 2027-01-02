import { Link, useNavigate } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t, type Vocabulary } from "@/lib/i18n";
import { invalidateWorkLists } from "@/lib/resources";
import { useIsAdministrator } from "@/lib/useAdministrator";
import { Button } from "@/ui/Button";
import { Failed } from "@/ui/Failed";

type Work = components["schemas"]["WorkDetail"];

/** The works merged into this one, each with an Undo: the merged work comes back with what it held. */
export function AbsorbedMerges({ workId }: { workId: number }) {
  const administrator = useIsAdministrator();
  const queryClient = useQueryClient();
  const merges = useQuery({
    queryKey: ["work-merges", workId],
    enabled: administrator,
    queryFn: () => ok(api.GET("/works/{id}/merges", { params: { path: { id: workId } } })),
  });
  const undo = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (mergeId: number) => ok(api.POST("/works/{id}/merges/{merge_id}/undo", { params: { path: { id: workId, merge_id: mergeId } } })),
    onSuccess: () => {
      invalidateWorkLists(queryClient, workId);
      void queryClient.invalidateQueries({ queryKey: ["work-merges", workId] });
    },
  });
  if (!merges.data || merges.data.length === 0) return null;
  return (
    <div className="flex flex-col gap-2 rounded-md border border-border-subtle p-3 text-sm">
      {merges.data.map((merge) => (
        <div key={merge.id} className="flex flex-wrap items-center gap-2">
          <span>{t("work.merge.absorbed", { title: merge.title, reason: merge.reason })}</span>
          <Button busy={undo.isPending} onClick={() => undo.mutate(merge.id)}>{t("work.merge.undo")}</Button>
        </div>
      ))}
      {undo.isError && <Failed error={undo.error} inline>{t("work.merge.undoFailed")}</Failed>}
    </div>
  );
}

// An album held twice (enrichment found its release is another album's): an administrator previews and merges it.
export function MergeSuggestion({ work, words, categoryId }: { work: Work; words: Vocabulary; categoryId: string | undefined }) {
  const administrator = useIsAdministrator();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const suggestion = useQuery({
    queryKey: ["work-merge", work.id],
    enabled: administrator,
    queryFn: async () => {
      const { data, error, response } = await api.GET("/works/{id}/merge-suggestion", { params: { path: { id: work.id } } });
      if (error) throw error;
      return response.status === 204 ? null : (data ?? null);
    },
  });
  const merge = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (preview: boolean) => {
      const into = suggestion.data?.into_work_id ?? 0;
      return ok(api.POST("/works/{id}/merge", { params: { path: { id: work.id } }, body: { into, preview } }));
    },
    onSuccess: (result, preview) => {
      if (preview || !result) return;
      invalidateWorkLists(queryClient, result.keep_id);
      void navigate(
        categoryId
          ? { to: "/library/$categoryId/works/$workId/$tab", params: { categoryId, workId: String(result.keep_id), tab: "overview" } }
          : { to: "/works/$id/$tab", params: { id: String(result.keep_id), tab: "overview" } },
      );
    },
  });
  const separate = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (into: number) => ok(api.POST("/duplicate-works/resolve", { body: { action: "separate", pairs: [{ work_id: work.id, into_work_id: into }] } })),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["work-merge", work.id] });
      void queryClient.invalidateQueries({ queryKey: ["duplicate-works"] });
    },
  });
  const other = suggestion.data;
  if (!other) return null;
  const otherName = other.lead_name ? `${other.title} (${other.lead_name})` : other.title;
  const otherLink = categoryId
    ? ({ to: "/library/$categoryId/works/$workId/$tab", params: { categoryId, workId: String(other.into_work_id), tab: "overview" } } as const)
    : ({ to: "/works/$id/$tab", params: { id: String(other.into_work_id), tab: "overview" } } as const);
  const preview = merge.variables === true ? merge.data : undefined;
  return (
    <div role="alert" className="flex flex-col gap-2 rounded-md border border-warn/40 bg-warn/10 p-3 text-sm">
      <p>
        {t("work.merge.heldTwice", words)}{" "}
        <Link {...otherLink} className="font-medium underline">
          {otherName}
        </Link>{" "}
        {t("work.merge.sameRelease")}
      </p>
      {preview && (
        <p className="text-ink-muted">
          {t("work.merge.preview", { ...words, files: preview.files, downloads: preview.acquisitions, other: otherName })}
        </p>
      )}
      <div className="flex flex-wrap items-center gap-2">
        {preview ? (
          <Button variant="danger" busy={merge.isPending} onClick={() => merge.mutate(false)}>
            {t("work.merge.confirm")}
          </Button>
        ) : (
          <Button busy={merge.isPending} onClick={() => merge.mutate(true)}>
            {t("work.merge.review")}
          </Button>
        )}
        <Button variant="ghost" busy={separate.isPending} onClick={() => separate.mutate(other.into_work_id)}>
          {t("duplicateWorks.separate")}
        </Button>
        {merge.isError && <Failed error={merge.error} inline>{t("work.merge.failed")}</Failed>}
      </div>
    </div>
  );
}
