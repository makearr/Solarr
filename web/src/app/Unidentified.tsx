import { Timestamp } from "@/ui/Timestamp";
import { useState, useMemo } from "react";
import { Link, useParams, useSearch } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { t } from "@/lib/i18n";

import { api, ok } from "@/api/client";
import { invalidateWorkLists } from "@/lib/resources";
import { ListTable, type Column } from "@/list/ListTable";
import { useLibraryList } from "@/list/useLibraryList";
import { useRouteView } from "@/list/useRouteView";
import { useLibrary } from "@/lib/useLibrary";
import { useMediaType } from "@/lib/useMediaTypes";
import type { components } from "@/api/schema";
import { PageHeader } from "@/ui/PageHeader";
import { CheckCircle2 } from "lucide-react";
import { EmptyState } from "@/ui/EmptyState";
import { PageMessage } from "@/ui/Message";

type UnidentifiedFile = components["schemas"]["UnidentifiedFile"];

// F29: what a scan could not confidently resolve. Confirm takes the best candidate here; the
// Review page picks another, searches for the album by hand, or marks the file not media.
const FILTER_KEYS: readonly string[] = ["category_id"];

export function Unidentified() {
  const queryClient = useQueryClient();
  // A library's own page names it in the path; Review narrows by the search filter, none meaning the whole queue.
  const { categoryId: libraryId } = useParams({ strict: false }) as { categoryId?: string };
  const { category_id: chosen } = useSearch({ strict: false }) as { category_id?: string | number };
  const categoryId = libraryId ?? chosen;
  const routeView = useRouteView(FILTER_KEYS);
  const view = useMemo(
    () => (libraryId ? { ...routeView, query: { ...routeView.query, filters: { ...routeView.query.filters, category_id: libraryId } } } : routeView),
    [routeView, libraryId],
  );
  // A type whose providers can be asked again names the schedule that does it; here it runs for this library alone.
  const canRetry = useMediaType(useLibrary(String(categoryId ?? ""))?.media_type)?.unidentified_retry != null;
  const retry = useMutation({
    mutationFn: () => ok(api.POST("/libraries/{id}/identify-again", { params: { path: { id: Number(categoryId) } } })),
    onSuccess: () => {
      // The sweep runs in the background; look again once it has had a moment.
      window.setTimeout(() => {
        void queryClient.invalidateQueries({ queryKey: ["unidentified"] });
        void queryClient.invalidateQueries({ queryKey: ["import-sessions"] });
      }, 8000);
    },
  });
  const list = useLibraryList<UnidentifiedFile>(
    {
      name: "unidentified",
      idOf: (file) => file.media_object_id,
      fetchPage: async ({ cursor, query, signal }) => {
        const categoryId = query.filters.category_id;
        return ok(api.GET("/library/unidentified", {
          params: {
            query: {
              cursor,
              limit: 100,
              category_id: categoryId ? Number(categoryId) : undefined,
            },
          },
          signal,
        }));
      },
    },
    view,
  );

  const resolve = useMutation({
    mutationFn: async (file: UnidentifiedFile) => {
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

  const columns: readonly Column<UnidentifiedFile>[] = [
    {
      key: "rel_path",
      header: t("diskSettings.path"),
      render: (file) => (
        <Link
          to="/review/unidentified/$mediaObjectId"
          params={{ mediaObjectId: String(file.media_object_id) }}
          className="hover:underline"
        >
          {file.rel_path}
        </Link>
      ),
    },
    {
      key: "candidates",
      header: t("unidentified.bestGuess"),
      render: (file) => (file.candidates.length > 0 ? describeBest(file) : t("unidentified.noMatchFound")),
    },
    { key: "first_seen_at", header: t("unidentified.firstSeen"), width: "12rem", render: (file) => <Timestamp value={file.first_seen_at} /> },
    {
      key: "next_try_at",
      header: t("unidentified.nextAutomaticTry"),
      width: "12rem",
      render: (file) => (file.next_try_at ? <Timestamp value={file.next_try_at} /> : t("unidentified.nextDailyRun")),
    },
    {
      key: "actions",
      header: "",
      width: "13rem",
      render: (file) => (
        <span className="flex items-center gap-1">
          <Link
            to="/review/unidentified/$mediaObjectId"
            params={{ mediaObjectId: String(file.media_object_id) }}
            className="rounded-md border border-border-subtle px-2 py-0.5 text-xs text-ink-muted hover:text-ink
                       focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
          >
            {t("setup.step.review")}
          </Link>
          <ResolveAction file={file} onConfirm={() => resolve.mutate(file)} />
        </span>
      ),
    },
  ];

  return (
    <div className="flex h-full flex-col">
      <div className="shrink-0 border-b border-border-subtle px-6 py-2">
        <PageHeader
          title={t("files.tab.unidentified")}
          subtitle={t("unidentified.filesAScanCould")}
          actions={
        canRetry && categoryId ? (
        <button
          type="button"
          disabled={retry.isPending}
          onClick={() => retry.mutate()}
          title={t("unidentified.askTheProvidersAbout")}
          className="rounded-md border border-border-subtle px-2 py-1 text-xs text-ink-muted hover:text-ink disabled:opacity-50"
        >
          {retry.isSuccess ? t("unidentified.foldersQueuedItRunsInThe", { folders: retry.data.folders }) : t("unidentified.identifyAgain")}
        </button>
        ) : undefined
          }
        />
      </div>

      <HeldImports categoryId={categoryId === undefined ? undefined : Number(categoryId)} />

      <div className="min-h-0 flex-1">
        {list.isLoading && <PageMessage>{t("unidentified.loadingTheQueue")}</PageMessage>}
        {list.error !== null && <PageMessage>{t("unidentified.theQueueCouldNot")}</PageMessage>}
        {!list.isLoading && list.error === null && list.items.length === 0 && (
          <div className="p-6">
            <EmptyState icon={<CheckCircle2 aria-hidden className="size-6" />} title={t("unidentified.nothingHereEveryScanned")} />
          </div>
        )}

        {list.items.length > 0 && (
          <ListTable list={list} columns={columns} idOf={(file) => file.media_object_id} />
        )}
      </div>
    </div>
  );
}

/** Import units held below the threshold wait in their session; they are the other half of this queue. */
function HeldImports({ categoryId }: { categoryId?: number }) {
  const sessions = useQuery({
    queryKey: ["import-sessions"],
    queryFn: () => ok(api.GET("/import/sessions", { params: { query: { attention: true, limit: 200 } } })),
    refetchInterval: 15000,
  });
  const held = (sessions.data ?? []).filter(
    (session) => session.units_queued > 0 && (categoryId === undefined || session.category_id === categoryId),
  );
  if (held.length === 0) return null;
  return (
    <section className="flex shrink-0 flex-col gap-1 border-b border-border-subtle bg-surface px-4 py-2" aria-label={t("unidentified.heldImports")}>
      <h2 className="text-xs font-medium">{t("unidentified.heldInImports")}</h2>
      <ul className="flex flex-col gap-1">
        {held.map((session) => (
          <li key={session.id} className="flex items-center gap-2 text-xs">
            <span className="min-w-0 flex-1 truncate font-mono text-ink-muted" title={session.source_path}>
              {session.source_path}
            </span>
            <span>{t("unidentified.held", { units_queued: session.units_queued })}</span>
            <Link
              to="/files"
              search={{ session: session.id }}
              className="rounded-md border border-border-subtle px-2 py-0.5 text-ink-muted hover:text-ink"
            >
              {t("setup.step.review")}
            </Link>
          </li>
        ))}
      </ul>
    </section>
  );
}

/** Only a musicbrainz:release-group candidate can be confirmed today
 *  (internal/media/music.ErrUnsupportedProvider) -- other strategies (hash,
 *  fingerprint) do not carry a provider id the resolve action can look a
 *  title up from. */
function ResolveAction({ file, onConfirm }: { file: UnidentifiedFile; onConfirm: () => void }) {
  const [confirming, setConfirming] = useState(false);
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
        {t("similarVideos.confirm")}
      </button>
    );
  }
  return (
    <span className="flex items-center gap-1 text-xs">
      <button
        type="button"
        onClick={() => {
          setConfirming(false);
          onConfirm();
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

// The ranked candidates are best-first (model.RunChain, ADR-24); the manual
// queue only needs the strongest guess at a glance, not the full list --
// that depth belongs to the full item page (§21.3), not this row.
function describeBest(file: UnidentifiedFile): string {
  const best = file.candidates[0];
  if (best === undefined) return t("unidentified.noMatchFound");
  const confidence = Math.round(best.confidence * 100);
  if (best.title) {
    const facts = [best.date && t("identify.dated", { date: best.date }), best.studio].filter(Boolean).join(", ");
    return `${best.title}${facts ? ` - ${facts}` : ""} (${confidence}%)`;
  }
  return `${best.provider ?? best.strategy} (${confidence}%)`;
}

