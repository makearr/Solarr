import { t } from "@/lib/i18n";

/** Plain-language reading of an identification run's structured evidence
 *  (documentation/internals/music-identification.md), shared by every screen that asks
 *  the user to decide. */

export interface EvidenceFact {
  kind: string;
  detail: string;
}

/** The candidate's facts by kind; a kind appearing twice keeps the first. */
export function factsOf(evidence: readonly EvidenceFact[] | undefined): Record<string, string> {
  const facts: Record<string, string> = {};
  for (const fact of evidence ?? []) {
    if (!(fact.kind in facts)) facts[fact.kind] = fact.detail;
  }
  return facts;
}

/** What a candidate is called, with its year: works of one name are told apart by it. */
export function guessName(evidence: readonly EvidenceFact[] | undefined): string | undefined {
  const facts = factsOf(evidence);
  // A film or series guess is named by the title its search read (kind "parse").
  const name = [facts.artist, facts.title].filter(Boolean).join(" — ") || facts.parse;
  const year = facts.date?.slice(0, 4);
  return name && year && !name.includes(year) ? `${name} (${year})` : name || undefined;
}

const PASS_LABELS: Record<string, string> = {
  embedded_tags: t("identificationEvidence.musicbrainzIdsInTheFile"),
  album_match: t("identificationEvidence.wholeAlbumAgainstMusicbrainzTracklists"),
  media_server: t("identificationEvidence.idsYourMediaServerHoldsFor"),
  text_search: t("identificationEvidence.titleSearchPerFile"),
  fingerprint: t("identificationEvidence.audioFingerprintAcoustid"),
  track_match: t("identificationEvidence.theTrackOnItsOwnThen"),
  folder_siblings: t("identificationEvidence.otherFilesInTheSameFolder"),
  learned: t("identificationEvidence.yourEarlierCorrection"),
  beside: t("identificationEvidence.whatLiesBesideIt"),
  clear_lead: t("identificationEvidence.placedAsTheMatchClearlyAhead"),
  other_type: t("identificationEvidence.alsoReadAsAnotherMediaType"),
};

export function passLabel(pass: string): string {
  return PASS_LABELS[pass] ?? pass;
}

const OUTCOME_LABELS: Record<string, string> = {
  identified: t("identificationEvidence.identified"),
  none: t("identificationEvidence.nothingFound"),
  failed: t("identificationEvidence.lookupFailedRetriedOnTheNext"),
  no_candidate: t("identificationEvidence.noAlbumFoundOnMusicbrainz"),
  insufficient_evidence: t("identificationEvidence.albumsFoundNoneFitsTheFiles"),
  ambiguous: t("identificationEvidence.severalAlbumsFitAboutEquallyWell"),
  contradictory: t("identificationEvidence.trackLengthsContradictTheAlbumThe"),
  joined: t("identificationEvidence.joinedTheAlbumTheOtherFiles"),
  siblings_disagree: t("identificationEvidence.theOtherFilesPointAtDifferent"),
  no_identified_sibling: t("identificationEvidence.noOtherFileInTheFolder"),
  retired: t("identificationEvidence.theAlbumIdInTheTags"),
  unplaced: t("identificationEvidence.theAlbumFitsTheFolderBut"),
  disabled_no_key: t("identificationEvidence.skippedNoAcoustidKeyIsSet"),
};

export function outcomeLabel(outcome: string): string {
  return OUTCOME_LABELS[outcome] ?? outcome;
}

const ATTEMPT_LABELS: Record<string, string> = {
  identified: t("identificationEvidence.identified"),
  queued: t("identificationEvidence.needsYourDecision"),
  retry: t("identificationEvidence.interruptedWillBeRetried"),
};

export function attemptLabel(outcome: string): string {
  return ATTEMPT_LABELS[outcome] ?? outcome;
}

/** How one album candidate fared, from its accepted/contradicted facts. */
export function verdictOf(facts: Record<string, string>): string {
  if (facts.contradicted === "true") return t("identificationEvidence.trackLengthsOrRecordingsDiffer");
  if (facts.accepted === "true") return t("identificationEvidence.fits");
  if (facts.accepted === "false") return t("identificationEvidence.doesNotFitWellEnough");
  return "";
}

/** "Kebilegev Bibihi · 2017-10-13 · US · official · 13 tracks", skipping what is unknown. */
export function editionSummary(facts: Record<string, string>): string {
  const parts = [facts.edition_title, facts.edition_date, facts.edition_country, facts.edition_status];
  if (facts.edition_tracks) parts.push(`${facts.edition_tracks} tracks`);
  return parts.filter((part) => part !== undefined && part !== "").join(" · ");
}

const RECALL_LABELS: Record<string, string> = {
  sibling: t("identificationEvidence.otherFilesAlbum"),
  album_tags: t("identificationEvidence.albumTagSearch"),
  recording_search: t("identificationEvidence.trackTitleSearch"),
  barcode: t("identificationEvidence.barcodeSearch"),
};

export function recallLabel(recall: string | undefined): string {
  return recall === undefined ? "" : (RECALL_LABELS[recall] ?? recall);
}
