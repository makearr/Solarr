import { useState } from "react";
import { Link, useNavigate, useParams } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { t } from "@/lib/i18n";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { vocabularyOf } from "@/lib/i18n";
import { attemptLabel, outcomeLabel, passLabel } from "@/lib/identificationEvidence";
import { invalidateWorkLists, useLibraries, useRootFolders } from "@/lib/resources";
import { useMediaTypes } from "@/lib/useMediaTypes";

import { IdentificationCandidates, type IdentificationCandidateView } from "./IdentificationCandidates";
import { remoteImage } from "@/lib/remoteImage";
import { IdentifyAs, type IdentityChoice, queryFromPath } from "./IdentifyAs";
import { PageHeader } from "@/ui/PageHeader";

type IdentificationAttempt = components["schemas"]["IdentificationAttempt"];

/** One queued file's manual decision: every recent identification run, pass by pass, with the
 *  albums each pass weighed and why, so the user chooses from evidence rather than a bare guess. */
export function UnidentifiedReview() {
  const { mediaObjectId: raw } = useParams({ strict: false }) as { mediaObjectId?: string };
  const mediaObjectId = raw !== undefined ? Number(raw) : undefined;
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const [wholeFolder, setWholeFolder] = useState(false);
  const [confirmingNotMedia, setConfirmingNotMedia] = useState(false);

  // The file is placed in its root folder's first library, as that library's type places files.
  const roots = useRootFolders();
  const libraries = useLibraries();

  const review = useQuery({
    queryKey: ["unidentified", mediaObjectId, "attempts"],
    enabled: mediaObjectId !== undefined,
    queryFn: () => ok(api.GET("/library/unidentified/{mediaObjectId}/attempts", {
      params: { path: { mediaObjectId: mediaObjectId as number } },
    })),
  });

  const mediaTypes = useMediaTypes();
  const rootLibraries = (roots.data ?? []).find((root) => root.id === review.data?.file.root_folder_id)?.categories ?? [];
  const library = (libraries.data ?? []).find((candidate) => candidate.id === rootLibraries[0]?.id);
  const words = vocabularyOf(mediaTypes.find((type) => type.key === library?.media_type));
  const choose = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (candidate: Partial<IdentityChoice>) => {
      if (candidate.provider === undefined || candidate.external_id === undefined) return;
      await ok(api.POST("/library/unidentified/{mediaObjectId}/resolve", {
        params: { path: { mediaObjectId: mediaObjectId as number } },
        body: {
          ...(library ? { category_id: library.id } : {}),
          provider: candidate.provider,
          external_id: candidate.external_id,
          group: candidate.group,
          parts: candidate.parts,
          whole_folder: wholeFolder,
        },
      }));
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["unidentified"] });
      invalidateWorkLists(queryClient);
      void navigate({ to: "/unidentified" });
    },
  });

  const notMedia = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async () => {
      await ok(api.POST("/library/unidentified/{mediaObjectId}/not-media", {
        params: { path: { mediaObjectId: mediaObjectId as number } },
      }));
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["unidentified"] });
      invalidateWorkLists(queryClient);
      void navigate({ to: "/unidentified" });
    },
  });

  if (review.isLoading) return <Message>{t("mediaServers.loading")}</Message>;
  if (review.error !== null || !review.data) {
    return <Message>{t("unidentifiedReview.thisFileIsNot")}</Message>;
  }

  const [latest, ...older] = review.data.items;
  // What the scan offered for this file, named well enough to be chosen from here.
  const suggestions = (review.data.file.candidates ?? []).filter((candidate) => candidate.title && candidate.provider && candidate.external_id).slice(0, 5);
  return (
    <div className="h-full overflow-y-auto">
      <div className="mx-auto flex max-w-6xl flex-col gap-5 p-6">
        <PageHeader
          breadcrumbs={[
            <Link key="unidentified" to="/unidentified" className="hover:text-ink hover:underline">{t("files.tab.unidentified")}</Link>,
            <span key="file" aria-current="page" className="break-all font-mono">{review.data.file.rel_path}</span>,
          ]}
          title={<span className="break-all font-mono text-sm">{review.data.file.rel_path}</span>}
          subtitle={`Pick the ${words.work} this file belongs to. Each pass below shows what it looked at and why it did not decide on its own.`}
        />

        <div className="flex flex-wrap items-center gap-3 text-xs">
          <label className="flex items-center gap-1.5 text-ink">
            <input type="checkbox" checked={wholeFolder} onChange={(event) => setWholeFolder(event.target.checked)} />
            {t("unidentifiedReview.alsoPlace", { work: words.work ?? "" })}
          </label>
          <span className="ml-auto flex items-center gap-1.5">
            {confirmingNotMedia ? (
              <>
                <span className="text-ink-muted">{t("unidentifiedReview.neverAskAboutThisFile")}</span>
                <button
                  type="button"
                  disabled={notMedia.isPending}
                  onClick={() => notMedia.mutate()}
                  className="rounded-md bg-accent px-2 py-0.5 text-accent-ink disabled:opacity-50"
                >
                  {t("unidentifiedReview.notMedia")}
                </button>
                <button
                  type="button"
                  onClick={() => setConfirmingNotMedia(false)}
                  className="rounded-md border border-border-subtle px-2 py-0.5 text-ink-muted hover:text-ink"
                >
                  {t("mediaServers.cancel")}
                </button>
              </>
            ) : (
              <button
                type="button"
                onClick={() => setConfirmingNotMedia(true)}
                title={t("unidentifiedReview.aCoverScanABooklet")}
                className="rounded-md border border-border-subtle px-2 py-0.5 text-ink-muted hover:text-ink"
              >
                {t("unidentifiedReview.thisIsNotMedia")}
              </button>
            )}
          </span>
        </div>

        {choose.isError && <p className="text-xs text-danger">{t("unidentifiedReview.thatWorkCouldNotBe", { work: words.work ?? "" })}</p>}
        {notMedia.isError && <p className="text-xs text-danger">{t("unidentifiedReview.theFileCouldNot")}</p>}

        {suggestions.length > 0 && (
          <section aria-label={t("unidentifiedReview.suggested")} className="flex flex-col gap-1.5 rounded-lg border border-border-subtle bg-surface p-3 text-xs">
            <h2 className="font-medium text-ink">{t("unidentifiedReview.suggested")}</h2>
            {suggestions.map((candidate) => (
              <div key={`${candidate.provider}:${candidate.external_id}`} className="flex items-center gap-3">
                {candidate.picture_url && <img src={remoteImage(candidate.picture_url, "thumb")} alt="" className="h-12 w-8 rounded object-cover" />}
                <span className="min-w-0 flex-1 text-ink">
                  {candidate.title}
                  {(candidate.date || candidate.studio) && (
                    <span className="block text-xs text-ink-muted">{[candidate.date && t("identify.dated", { date: candidate.date }), candidate.studio].filter(Boolean).join(", ")}</span>
                  )}
                  {candidate.strategy === "phash" && <span className="block text-xs text-ink-muted">{t("unidentifiedReview.byPhash")}</span>}
                </span>
                <button
                  type="button"
                  disabled={choose.isPending}
                  onClick={() => choose.mutate({ provider: candidate.provider, external_id: candidate.external_id })}
                  className="rounded-md border border-border-subtle px-2 py-0.5 text-ink-muted hover:text-ink disabled:opacity-50"
                >
                  {t("unidentifiedReview.useThis")}
                </button>
              </div>
            ))}
          </section>
        )}

        {library && (
          <div className="rounded-lg border border-border-subtle bg-surface p-3">
            <IdentifyAs
              categoryId={library.id}
              guess={queryFromPath(review.data.file.rel_path)}
              busy={choose.isPending}
              failed={choose.isError ? ((choose.error as { detail?: string }).detail ?? t("unidentifiedReview.thatCouldNotBePlaced")) : null}
              onPlace={(choice) => choose.mutate(choice)}
            />
          </div>
        )}

        {latest === undefined ? (
          <p className="text-xs text-ink-muted">
            {t("unidentifiedReview.noIdentificationRunWas")}
          </p>
        ) : (
          <Attempt attempt={latest} onChoose={(candidate) => choose.mutate(candidate)} busy={choose.isPending} />
        )}

        {older.length > 0 && (
          <details className="rounded-lg border border-border-subtle bg-surface p-3 text-xs">
            <summary className="cursor-pointer text-ink-muted">{t("unidentifiedReview.earlierRunsOlder", { older: older.length })}</summary>
            <div className="mt-3 flex flex-col gap-4">
              {older.map((attempt) => (
                <Attempt key={attempt.attempted_at} attempt={attempt} />
              ))}
            </div>
          </details>
        )}
      </div>
    </div>
  );
}

function Attempt({
  attempt,
  onChoose,
  busy,
}: {
  attempt: IdentificationAttempt;
  onChoose?: (candidate: IdentificationCandidateView) => void;
  busy?: boolean;
}) {
  return (
    <section className="flex flex-col gap-3">
      <h2 className="flex items-baseline gap-2 text-xs">
        <span className="font-medium uppercase tracking-wide text-ink-muted">
          {new Date(attempt.attempted_at).toLocaleString()}
        </span>
        <span className="text-ink">{attemptLabel(attempt.outcome)}</span>
      </h2>
      <ol className="flex flex-col gap-2">
        {attempt.passes.map((pass, index) => (
          <li key={`${pass.pass}-${index}`} className="rounded-lg border border-border-subtle bg-surface p-3">
            <div className="flex flex-wrap items-baseline gap-2 text-xs">
              <span className="font-medium text-ink">
                {index + 1}. {passLabel(pass.pass)}
              </span>
              <span className="text-ink-muted">{outcomeLabel(pass.outcome)}</span>
            </div>
            {pass.candidates.length > 0 && (
              <div className="mt-2">
                <IdentificationCandidates candidates={pass.candidates} onChoose={onChoose} busy={busy} />
              </div>
            )}
          </li>
        ))}
      </ol>
    </section>
  );
}

function Message({ children }: { children: React.ReactNode }) {
  return <p className="p-6 text-sm text-ink-muted">{children}</p>;
}
