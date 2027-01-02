import { useState } from "react";

import { t } from "@/lib/i18n";
import type { components } from "@/api/schema";

import { candidateSummary, describeDeferral } from "./candidateSummary";
import { formatBytes } from "@/lib/format";
import { valueLabel } from "./NameEntries";
import { Button } from "@/ui/Button";
import { Dialog } from "@/ui/Dialog";

/** The kinds of claim a media type's reader names, worded here. */
const CLAIM_LABELS: Record<string, () => string> = {
  format: () => t("release.claim.format"), lossless: () => t("release.claim.lossless"), bitrate: () => t("release.claim.bitrate"),
  vbr_preset: () => t("release.claim.vbr_preset"), bit_depth: () => t("release.claim.bit_depth"), sample_rate: () => t("release.claim.sample_rate"),
  source: () => t("release.claim.source"), resolution: () => t("release.claim.resolution"), remux: () => t("release.claim.remux"),
  video_codec: () => t("release.claim.video_codec"), hdr: () => t("release.claim.hdr"), audio_codec: () => t("release.claim.audio_codec"),
  channels: () => t("release.claim.channels"), service: () => t("release.claim.service"), languages: () => t("release.claim.languages"),
  convention: () => t("release.claim.convention"), group: () => t("release.claim.group"), revision: () => t("release.claim.revision"),
  episodes: () => t("release.claim.episodes"), edition: () => t("release.claim.edition"), cut: () => t("release.claim.cut"),
};

/** The naming habits a release can follow. */
const CONVENTION_NAMES: Record<string, () => string> = {
  scene: () => t("release.convention.scene"), p2p: () => t("release.convention.p2p"), fansub: () => t("release.convention.fansub"),
  disc: () => t("release.convention.disc"), music_scene: () => t("release.convention.music_scene"), web: () => t("release.convention.web"),
};

type CandidateDecision = components["schemas"]["CandidateDecision"];

/** One release to send; parts say which of its possible episodes it is, absent when nobody was asked or knew. */
export interface SendRequest {
  decisionId: number;
  parts?: string[];
  /** A release the rules refused or deferred, sent on the person's word. */
  anyway?: boolean;
}

/** The latest search's releases, best first, each sendable: the album page and Wanted's
 *  interactive search (F16). */
export function CandidateList({
  decisions,
  loading,
  onSend,
  sendPendingId,
  sendError,
  sendErrorDetail,
  onBlocklist,
  partial = false,
}: {
  decisions: CandidateDecision[];
  loading: boolean;
  onSend: (decisionId: number, parts?: string[], anyway?: boolean) => void;
  sendPendingId: number | undefined;
  sendError: number | undefined;
  /** The server's own reason, e.g. the download client refusing the release. */
  sendErrorDetail?: string;
  onBlocklist?: (decisionId: number) => void;
  /** Only some of a search's releases are passed, so no count of them is said. */
  partial?: boolean;
}) {
  const [asking, setAsking] = useState<CandidateDecision>();
  if (loading) return <p className="text-xs text-ink-muted">{t("mediaServers.loading")}</p>;
  if (decisions.length === 0) {
    return <p className="text-xs text-ink-muted">{t("candidates.empty")}</p>;
  }
  return (
    <div className="flex flex-col gap-2">
      {!partial && <p className="text-xs text-ink-muted">{candidateSummary(decisions)}</p>}
      <ul className="flex flex-col gap-2">
      {decisions.map((decision) => (
        <li
          key={decision.id}
          className="flex flex-col gap-1 rounded-lg border border-border-subtle bg-surface p-3 text-sm"
        >
          <div className="flex flex-wrap items-center gap-2">
            <OutcomeBadge outcome={decision.outcome} />
            <span className="min-w-0 max-w-full truncate font-mono text-xs" title={decision.title}>
              {decision.title}
            </span>
            {decision.blocklisted && (
              <span className="rounded-full border border-danger px-1.5 py-px text-[0.6875rem] text-danger">
                {t("candidateList.blocklisted")}
              </span>
            )}
            <QualityVerdict decision={decision} />
            {onBlocklist && !decision.blocklisted && (
              <button
                type="button"
                onClick={() => onBlocklist(decision.id)}
                title={t("candidates.neverOffer")}
                className="shrink-0 rounded-md border border-border-subtle px-2 py-0.5 text-xs
                           text-ink-muted hover:text-danger"
              >
                {t("candidateList.blocklist")}
              </button>
            )}
            {decision.no_client && (
              <span
                className="rounded-full border border-border-subtle px-1.5 py-px text-[0.6875rem] text-ink-muted"
                title={t("candidateList.noEnabledDownloadClientTakesReleases", { protocol: decision.protocol })}
              >
                {t("candidateList.noClient", { protocol: decision.protocol })}
              </span>
            )}
            {sendable(decision) && !decision.blocklisted && !decision.no_client && (
              <button
                type="button"
                onClick={() => (choicesOf(decision).length > 0 ? setAsking(decision) : onSend(decision.id))}
                disabled={sendPendingId === decision.id}
                className="shrink-0 rounded-md border border-border-subtle px-2 py-0.5 text-xs
                           text-ink-muted hover:text-ink disabled:opacity-50"
              >
                {sendPendingId === decision.id ? t("webhooks.testing") : t("candidateList.send")}
              </button>
            )}
            {!sendable(decision) && !decision.blocklisted && !decision.no_client && (
              <button
                type="button"
                onClick={() => onSend(decision.id, undefined, true)}
                disabled={sendPendingId === decision.id}
                title={t("candidateList.sendAnywayHelp")}
                className="shrink-0 rounded-md border border-border-subtle px-2 py-0.5 text-xs
                           text-ink-muted hover:text-ink disabled:opacity-50"
              >
                {sendPendingId === decision.id ? t("webhooks.testing") : t("candidateList.sendAnyway")}
              </button>
            )}
          </div>
          {sendError === decision.id && (
            <p className="text-xs text-danger">
              {sendErrorDetail ?? t("candidateList.thatCouldNotBeSent")}
            </p>
          )}
          {(decision.recognised ?? []).length > 0 && (
            <div className="flex flex-wrap items-center gap-1 text-xs" title={t("release.recognisedHelp")}>
              <span className="text-ink-muted">{t("release.recognised")}</span>
              {(decision.recognised ?? []).map((claim) => (
                <span key={claim.key} className="rounded-full border border-border-subtle px-1.5 py-px" title={CLAIM_LABELS[claim.key]?.()}>
                  {claim.key === "convention" ? (CONVENTION_NAMES[claim.value]?.() ?? claim.value) : claim.value}
                </span>
              ))}
            </div>
          )}
          <div className="flex flex-wrap gap-x-3 gap-y-1 text-xs text-ink-muted">
            {decision.indexer_name && <span className="text-ink">{decision.indexer_name}</span>}
            <span>{decision.protocol}</span>
            {decision.size_bytes != null && <span>{formatBytes(decision.size_bytes)}</span>}
            {decision.seeders != null && <span>{t("candidateList.seeders", { seeders: decision.seeders })}</span>}
            {decision.match_confidence != null && (
              <span>{t("candidateList.match", { match_confidence: Math.round(decision.match_confidence * 100) })}</span>
            )}
            <span>{new Date(decision.decided_at).toLocaleString()}</span>
          </div>
          {decision.rejections.length > 0 && (
            <ul className="text-xs text-danger">
              {decision.rejections.map((rejection, index) => (
                <li key={index}>
                  {rejection.rule === "bonus_material"
                    ? t("candidateList.bonusMaterial")
                    : rejection.rule === "not_the_book"
                    ? (NOT_THE_BOOK[rejection.got]?.() ?? rejection.got)
                    : rejection.rule === "blocked"
                    ? t("candidateList.blocked", { entry: rejection.field === "source" ? valueLabel("source", rejection.got) : rejection.got, list: rejection.wanted })
                    : rejection.rule === AMBIGUOUS
                    ? t("candidateList.ambiguousNumbering", { first: rejection.wanted, others: rejection.got })
                    : t("candidateList.wantedGot", { field: rejection.field.replaceAll("_", " "), wanted: rejection.wanted, got: rejection.got })}
                </li>
              ))}
            </ul>
          )}
          {decision.deferrals.length > 0 && (
            <ul className="text-xs text-warn">
              {decision.deferrals.map((deferral, index) => (
                <li key={index}>{describeDeferral(deferral)}</li>
              ))}
            </ul>
          )}
        </li>
      ))}
      </ul>
      {asking && (
        <WhichPart
          decision={asking}
          onClose={() => setAsking(undefined)}
          onPick={(parts) => {
            setAsking(undefined);
            onSend(asking.id, parts);
          }}
        />
      )}
    </div>
  );
}

/** Asks which of the parts its numbers fit a release is, before it is sent. */
function WhichPart({ decision, onPick, onClose }: { decision: CandidateDecision; onPick: (parts?: string[]) => void; onClose: () => void }) {
  return (
    <Dialog title={t("candidateList.whichIsIt")} description={t("candidateList.whichIsItHelp")} onClose={onClose}>
      <p className="mb-2 break-all font-mono text-xs">{decision.title}</p>
      <div className="flex flex-col items-stretch gap-2">
        {choicesOf(decision).map((choice) => (
          <Button key={choice.parts.join()} onClick={() => onPick(choice.parts)}>
            {choice.label}
          </Button>
        ))}
        <Button title={t("candidateList.notSureHelp")} onClick={() => onPick()}>
          {t("candidateList.notSure")}
        </Button>
      </div>
    </Dialog>
  );
}

function choicesOf(decision: CandidateDecision) {
  return decision.rejections.flatMap((rejection) => rejection.choices ?? []);
}

const AMBIGUOUS = "ambiguous_numbering";

const NOT_THE_BOOK: Record<string, () => string> = {
  pack: () => t("candidateList.bookPack"),
  summary: () => t("candidateList.bookSummary"),
  fragment: () => t("candidateList.bookFragment"),
  video: () => t("candidateList.bookVideo"),
  author: () => t("candidateList.bookAuthor"),
  sibling: () => t("candidateList.bookSibling"),
  companion: () => t("candidateList.bookCompanion"),
  adaptation: () => t("candidateList.bookAdaptation"),
};

// A person may also send what was refused only for which of several readings its numbers mean.
function sendable(decision: CandidateDecision) {
  return (
    decision.outcome === "ACCEPT" ||
    (decision.rejections.length > 0 && decision.rejections.every((rejection) => rejection.rule === AMBIGUOUS))
  );
}

// Releases rank by the library's profiles first (ADR-40 tiers); the additive score only breaks ties,
// and is zero unless a profile scores, so the profile a release fits is what is worth reading.
function QualityVerdict({ decision }: { decision: CandidateDecision }) {
  const fit = decision.components.find((component) => component.rule === "profile-priority");
  const fits = fit !== undefined && fit.label.endsWith("(fits)");
  return (
    <span className={`ml-auto shrink-0 text-xs ${fits ? "text-ok" : "text-ink-muted"}`}>
      {fit?.label}
      {decision.score !== 0 && t("candidateList.score", { score: decision.score.toFixed(1) })}
    </span>
  );
}

function OutcomeBadge({ outcome }: { outcome: CandidateDecision["outcome"] }) {
  const tone =
    outcome === "ACCEPT" ? "text-ok border-border-subtle" : outcome === "DEFER" ? "text-warn border-warn" : "text-danger border-danger";
  return (
    <span className={`rounded-full border px-1.5 py-px text-[0.6875rem] ${tone}`}>{outcome}</span>
  );
}

