import { t, tOr } from "@/lib/i18n";
import { DataTable, type DataColumn } from "@/ui/DataTable";
import {
  editionSummary,
  factsOf,
  recallLabel,
  verdictOf,
  type EvidenceFact,
} from "@/lib/identificationEvidence";

export interface IdentificationCandidateView {
  strategy: string;
  provider?: string;
  external_id?: string;
  confidence: number;
  evidence?: readonly EvidenceFact[];
  why?: readonly Comparison[];
  against?: string;
}

interface Comparison {
  kind: string;
  agreement: number;
}

/** What agreed and what differed, each kind once, the last word on it counting. */
export function compared(why: readonly Comparison[], against?: string): { kind: string; verdict: "agrees" | "partly" | "differs" }[] {
  const byKind = new Map(why.map((entry) => [entry.kind, entry.agreement]));
  if (against) byKind.set(against === "year" ? "date" : against === "length" ? "runtime" : against, 0);
  return [...byKind].map(([kind, agreement]) => ({ kind, verdict: agreement >= 0.8 ? "agrees" : agreement <= 0.2 ? "differs" : "partly" }));
}

const RELEASE_GROUP = "musicbrainz:release-group";

/** The albums an identification weighed, each with the facts its verdict rests on. With
 *  onChoose, a row the user may pick carries a button; choosing is the manual decision. */
export function IdentificationCandidates({
  candidates,
  onChoose,
  busy = false,
}: {
  candidates: readonly IdentificationCandidateView[];
  onChoose?: (candidate: IdentificationCandidateView) => void;
  busy?: boolean;
}) {
  if (candidates.length === 0) return null;
  const isReleaseGroup = (candidate: IdentificationCandidateView) => candidate.provider === RELEASE_GROUP && candidate.external_id !== undefined;
  const factsList = candidates.map((candidate) => factsOf(candidate.evidence));
  // Only music names an artist, an album and counted files; every other type reads with neutral headings.
  const byArtist = factsList.some((facts) => facts.artist);
  const counted = factsList.some((facts) => facts.files_matched);
  const columns: DataColumn<IdentificationCandidateView>[] = [
    {
      key: "album",
      header: byArtist ? t("identificationCandidates.album") : t("identificationCandidates.title"),
      width: 260,
      sortValue: (candidate) => factsOf(candidate.evidence).title,
      render: (candidate) => {
        const facts = factsOf(candidate.evidence);
        return (
          <>
            <div className="text-ink">
              {isReleaseGroup(candidate) ? (
                <a href={`https://musicbrainz.org/release-group/${candidate.external_id}`} target="_blank" rel="noreferrer" className="hover:underline">
                  {facts.title || candidate.external_id}
                </a>
              ) : (
                (facts.title ?? facts.parse ?? candidate.external_id ?? candidate.strategy)
              )}
            </div>
            {facts.release_type && <div className="text-ink-muted">{facts.release_type}</div>}
            {facts.related && <div className="text-ink-muted">{t("identificationCandidates.relatedToWhatLiesBesideIt")}</div>}
            {facts.learned && <div className="text-ink-muted">{t("identificationCandidates.matchesYourCorrection")}</div>}
            {facts.other_type && <div className="text-ink-muted">{t("identificationCandidates.otherType", { type: facts.other_type })}</div>}
            {(facts.date || facts.studio) && (
              <div className="text-ink-muted">{[facts.date && t("identify.dated", { date: facts.date }), facts.studio].filter(Boolean).join(", ")}</div>
            )}
          </>
        );
      },
    },
    ...(byArtist
      ? [{ key: "artist", header: t("identificationCandidates.artist"), width: 160, sortValue: (candidate: IdentificationCandidateView) => factsOf(candidate.evidence).artist, render: (candidate: IdentificationCandidateView) => factsOf(candidate.evidence).artist }]
      : []),
    ...(factsList.some((facts) => editionSummary(facts))
      ? [{ key: "edition", header: t("identificationCandidates.edition"), width: 160, render: (candidate: IdentificationCandidateView) => <span className="text-ink-muted">{editionSummary(factsOf(candidate.evidence))}</span> }]
      : []),
    {
      key: "files",
      header: counted ? t("identificationCandidates.filesMatched") : t("identificationCandidates.sureness"),
      width: 140,
      sortValue: (candidate) => candidate.confidence,
      render: (candidate) => {
        const facts = factsOf(candidate.evidence);
        return (
          <>
            {facts.files_matched ?? t("identificationCandidates.confidence", { confidence: Math.round(candidate.confidence * 100) })}
            {facts.files_supported && <div className="text-ink-muted">{t("identificationCandidates.byTitleOrRecording", { files_supported: facts.files_supported })}</div>}
          </>
        );
      },
    },
    {
      key: "verdict",
      header: t("identificationCandidates.verdict"),
      width: 220,
      render: (candidate) => {
        const facts = factsOf(candidate.evidence);
        return (
          <>
            {verdictOf(facts)}
            {(candidate.why?.length ?? 0) > 0 && (
              <div className="text-ink-muted">
                {compared(candidate.why ?? [], candidate.against)
                  .map((entry) => t(`identificationCandidates.why.${entry.verdict}`, { what: tOr(`identificationCandidates.kind.${entry.kind}`, entry.kind) }))
                  .join(", ")}
              </div>
            )}
            {facts.distance && <div className="text-ink-muted">{t("identificationCandidates.distance", { distance: facts.distance })}</div>}
          </>
        );
      },
    },
    { key: "found", header: t("identificationCandidates.foundBy"), width: 140, render: (candidate) => <span className="text-ink-muted">{recallLabel(factsOf(candidate.evidence).recall)}</span> },
    ...(onChoose
      ? [
          {
            key: "choose",
            header: "",
            width: 110,
            align: "right" as const,
            render: (candidate: IdentificationCandidateView) =>
              isReleaseGroup(candidate) ? (
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => onChoose(candidate)}
                  className="rounded-md border border-border-subtle px-2 py-0.5 text-ink-muted hover:text-ink
                             disabled:opacity-50 focus-visible:outline-2 focus-visible:outline-offset-2
                             focus-visible:outline-accent"
                >
                  {t("identify.useAlbum")}
                </button>
              ) : null,
          },
        ]
      : []),
  ];
  return <DataTable name="identification-candidates" columns={columns} rows={candidates} rowKey={(candidate) => `${candidate.external_id ?? candidate.strategy}-${candidates.indexOf(candidate)}`} searchPrefix="candidates_" />;
}
