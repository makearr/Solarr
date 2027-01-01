package music

import (
	"context"
	"errors"
	"log/slog"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/learned"
	"github.com/makearr/Solarr/internal/identify/match"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/metadata/acoustid"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

// passIdentifiers are the chain's identifiers per pass; an empty slice skips its pass.
type passIdentifiers struct {
	embedded    []model.Identifier
	server      []model.Identifier
	search      []model.Identifier
	fingerprint []model.Identifier
}

// identifyBatch identifies a directory batch in passes: embedded MBIDs, whole-album matching,
// per-file text search, fingerprints, folder siblings. queued feeds the F29 queue; resolved clears it.
func (m Matcher) identifyBatch(ctx context.Context, request inPlaceRequest, passes passIdentifiers) *batchResult {
	observed, mediaObjectIDs, rootFolderID := request.observed, request.mediaObjectIDs, request.root.ID
	out := &batchResult{
		categoryID: request.categoryID, rootFolderID: rootFolderID, rootPath: request.root.Path, observed: observed, mediaObjectIDs: mediaObjectIDs,
		at:     request.at,
		passes: make(map[int][]library.AttemptPass), outcomes: make(map[int]string), unanswered: make(map[int]bool),
		releaseGroups: make(map[string]string), groupOfRelease: make(map[string]resolvedRelease),
	}
	all := make([]pendingFile, len(observed))
	for index := range observed {
		all[index] = pendingFile{index: index}
	}

	pending := all
	// The exact name a person corrected outranks what the files state; a shared stem only speaks where they state nothing.
	if request.said != nil && request.said.Kind == learned.KindName {
		pending = out.learned(*request.said, pending)
	}
	pending = m.runChain(ctx, out, PassEmbeddedTags, passes.embedded, pending)
	if len(passes.server) > 0 && len(pending) > 0 {
		pending = m.runChain(ctx, out, PassMediaServer, passes.server, pending)
	}
	if request.said != nil && len(pending) > 0 {
		pending = out.learned(*request.said, pending)
	}
	if request.beside != nil && len(pending) > 0 {
		pending = out.place(PassBeside, *request.beside, pending)
	}
	if m.albums != nil && len(pending) > 0 {
		pending = m.identifyAlbums(ctx, out, pending)
	}
	if len(passes.search) > 0 && len(pending) > 0 {
		pending = m.runChain(ctx, out, PassTextSearch, passes.search, pending)
	}
	if len(passes.fingerprint) > 0 && len(pending) > 0 {
		pending = m.fingerprintPass(ctx, out, passes.fingerprint, pending)
	}
	if m.tracks != nil && len(pending) > 0 {
		pending = m.trackPass(ctx, out, pending)
	}

	// A file nothing could identify joins its folder's album when every
	// identified file in the folder agreed on one (approved 2026-09-17: 127 of
	// 140 unidentified test files sat beside siblings like that).
	sibling, agreed := soleSiblingIdentity(out.links)
	for _, file := range pending {
		if !agreed {
			outcome := PassOutcomeNoIdentifiedSibling
			if len(out.links) > 0 {
				outcome = PassOutcomeSiblingsDisagree
			}
			out.note(file.index, library.AttemptPass{Pass: PassFolderSiblings, Outcome: outcome})
			out.queue(file.index, file.candidates)
			continue
		}
		// Agreement needs weight: a majority of the folder, or three identified files. One tagged track among forty
		// strangers is not an album folder, and a file just judged "not on this album" does not join it.
		majority := len(out.links) >= len(pending)
		refuted := slices.Contains(file.refuted, sibling.ExternalID)
		// A bonus track the edition has no track for still joins a folder most of whose files are identified.
		if !majority && len(out.links) < siblingFloor || refuted && !majority {
			outcome, candidates := PassOutcomeSiblingsTooFew, file.candidates
			if refuted {
				outcome = PassOutcomeRefutedBySibling
			} else {
				// The person resolving it gets the one-click answer the rule would have given.
				candidates = append([]model.Identification{siblingCandidate(sibling)}, candidates...)
			}
			out.note(file.index, library.AttemptPass{Pass: PassFolderSiblings, Outcome: outcome})
			out.queue(file.index, candidates)
			continue
		}
		one := observed[file.index]
		out.note(file.index, library.AttemptPass{Pass: PassFolderSiblings, Outcome: PassOutcomeJoined})
		out.identify(file.index, library.WorkLink{
			Provider: sibling.Provider, ExternalID: sibling.ExternalID, Confidence: siblingConfidence,
			Work: newWorkIdentity(one), RootFolderID: rootFolderID, MediaObjectID: mediaObjectIDs[file.index],
		}, ReadTrackFile(mediaObjectIDs[file.index], one.File.RelPath, one.Probe.Tags))
	}
	if len(out.links) == 0 && len(pending) > 0 {
		out.addUnverified(pending)
	}
	return out
}

// learned places every waiting file on the release group a person's correction names, and answers none left.
func (r *batchResult) learned(said learned.Rule, files []pendingFile) []pendingFile {
	return r.place(PassLearned, model.ExternalID{Provider: said.Provider, ExternalID: said.ExternalID, Confidence: batch.SaidConfidence(said)}, files)
}

// place puts every waiting file on one release group, as the named pass, and answers none left.
func (r *batchResult) place(pass string, group model.ExternalID, files []pendingFile) []pendingFile {
	for _, file := range files {
		one := r.observed[file.index]
		r.note(file.index, library.AttemptPass{Pass: pass, Outcome: PassOutcomeIdentified})
		r.identify(file.index, library.WorkLink{
			Provider: group.Provider, ExternalID: group.ExternalID, Confidence: group.Confidence,
			Work: newWorkIdentity(one), RootFolderID: r.rootFolderID, MediaObjectID: r.mediaObjectIDs[file.index],
		}, ReadTrackFile(r.mediaObjectIDs[file.index], one.File.RelPath, one.Probe.Tags))
	}
	return nil
}

// usedRule says a correction placed at least one file.
func (r *batchResult) usedRule() bool {
	for index := range r.observed {
		if r.noted(index, PassLearned) {
			return true
		}
	}
	return false
}

// batchResult accumulates what identifyBatch's passes decide for one batch.
type batchResult struct {
	categoryID     int64
	rootFolderID   int64
	rootPath       string
	observed       []scan.Observed
	mediaObjectIDs []int64
	at             int64

	// releaseGroups is each embedded release group checked so far, to its current id; "" is retired.
	releaseGroups map[string]string
	// groupOfRelease is each embedded release resolved so far.
	groupOfRelease map[string]resolvedRelease

	links      []library.WorkLink
	trackFiles []TrackFile
	// linkIndexes is the batch index of each link.
	linkIndexes []int
	queued      []library.QueueEntry
	// queuedIndexes is the batch index of each queued entry.
	queuedIndexes []int
	resolved      []int64
	// unverifiedArtist names the artist of a folder added as an unverified album (D6); empty otherwise.
	unverifiedArtist string

	// passes and outcomes are the attempt record, per batch index, for files past their embedded tags.
	passes   map[int][]library.AttemptPass
	outcomes map[int]string
	// unanswered are files a metadata source failed on: an outage is not an answer, so they are tried again.
	unanswered map[int]bool
}

// noted reports whether this file already has a record for that pass.
func (r *batchResult) noted(index int, pass string) bool {
	return slices.ContainsFunc(r.passes[index], func(p library.AttemptPass) bool { return p.Pass == pass })
}

func (r *batchResult) identify(index int, link library.WorkLink, file TrackFile) {
	r.resolved = append(r.resolved, r.mediaObjectIDs[index])
	r.links = append(r.links, link)
	r.trackFiles = append(r.trackFiles, file)
	r.linkIndexes = append(r.linkIndexes, index)
	r.outcomes[index] = library.AttemptIdentified
}

// addUnverified makes a folder nothing identified one unverified album named by its tags or folder (D6):
// browsable, its files still in Unidentified until someone identifies them.
func (r *batchResult) addUnverified(pending []pendingFile) {
	first := r.observed[pending[0].index]
	work := newWorkIdentity(first)
	folder := path.Dir(first.File.RelPath)
	key := localAlbumKey(r.rootPath, folder, work.CanonicalTitle)
	r.unverifiedArtist = first.Probe.Tags.First("albumartist", "album_artist", "artist")
	if r.unverifiedArtist == "" {
		r.unverifiedArtist, _ = folderNames(r.rootPath, folder)
	}
	for _, file := range pending {
		one := r.observed[file.index]
		r.linkUnverified(file.index, library.WorkLink{
			Provider: ProviderLocalAlbum, ExternalID: key, Confidence: unverifiedConfidence,
			Work: work, RootFolderID: r.rootFolderID, MediaObjectID: r.mediaObjectIDs[file.index],
		}, ReadTrackFile(r.mediaObjectIDs[file.index], one.File.RelPath, one.Probe.Tags))
	}
}

// linkUnverified links a file to its folder's unverified album without resolving it: it stays queued (D6).
func (r *batchResult) linkUnverified(index int, link library.WorkLink, file TrackFile) {
	r.links = append(r.links, link)
	r.linkIndexes = append(r.linkIndexes, index)
	r.trackFiles = append(r.trackFiles, file)
}

func (r *batchResult) queue(index int, candidates []model.Identification) {
	r.queuedIndexes = append(r.queuedIndexes, index)
	r.queued = append(r.queued, library.QueueEntry{
		MediaObjectID: r.mediaObjectIDs[index], RootFolderID: r.rootFolderID,
		RelPath: r.observed[index].File.RelPath, Candidates: candidates, At: r.at,
	})
	r.outcomes[index] = library.AttemptQueued
}

func (r *batchResult) note(index int, pass library.AttemptPass) {
	r.passes[index] = append(r.passes[index], pass)
}

// attempts is the record of every file that needed more than its embedded tags, in batch order.
func (r *batchResult) attempts() []library.Attempt {
	var attempts []library.Attempt
	for index := range r.observed {
		passes, found := r.passes[index]
		if !found {
			continue
		}
		outcome, decided := r.outcomes[index]
		if !decided || r.unanswered[index] {
			outcome = library.AttemptRetry
		}
		attempts = append(attempts, library.Attempt{
			MediaObjectID: r.mediaObjectIDs[index], At: r.at, Outcome: outcome, Passes: passes,
		})
	}
	return attempts
}

// pendingFile is a batch file no pass has identified yet, with the best candidates seen so far.
type pendingFile struct {
	index      int
	candidates []model.Identification
	// recordings are what the file's own fingerprint named: MusicBrainz often holds one audio as
	// several recordings, some only on compilations, so every fitting one is kept.
	recordings []string
	// refuted are release groups the album pass placed this folder on without a track for this file.
	refuted []string
}

// fingerprintPass names files from audio (AcoustID) and matches the folder as an album, since one recording names many release groups and only whole tracklists settle it (D12); with no key it records that it did not run.
func (m Matcher) fingerprintPass(
	ctx context.Context, out *batchResult, identifiers []model.Identifier, files []pendingFile,
) []pendingFile {
	if m.acoustID == nil || !m.acoustID.Enabled() {
		for _, file := range files {
			out.note(file.index, library.AttemptPass{Pass: PassFingerprint, Outcome: PassOutcomeDisabled})
		}
		return files
	}
	if m.albums == nil {
		return m.runChain(ctx, out, PassFingerprint, identifiers, files)
	}

	named, locals, seeds, pending := m.namesFromAudio(ctx, out, files)
	named, locals, pending = m.withoutSiblingsSongs(ctx, out, named, locals, pending)
	if len(named) == 0 {
		return pending
	}
	decision, err := IdentifyAlbum(ctx, m.albums, musicbrainz.PriorityIdentify, locals, Seeds{Siblings: seeds})
	if err != nil {
		m.logger.Warn("album identification from fingerprints failed",
			slog.String("path", out.observed[named[0].index].File.RelPath), slog.Any("error", err))
		for _, file := range named {
			out.note(file.index, library.AttemptPass{Pass: PassFingerprint, Outcome: PassOutcomeFailed})
			out.unanswered[file.index] = true
		}
		return append(pending, named...)
	}
	return append(pending, applyAlbumDecision(out, PassFingerprint, named, decision.Within(m.chainConfig().AmbiguityThreshold))...)
}

// withoutSiblingsSongs leaves pending every named file whose song is on the album the folder's
// identified files agree on: one leftover file matched alone took "Beginnings" from Rehekan's
// "Ultimate Collection" to another compilation (2026-09-28). The track pass keeps it with them.
func (m Matcher) withoutSiblingsSongs(
	ctx context.Context, out *batchResult, named []pendingFile, locals []LocalTrack, pending []pendingFile,
) ([]pendingFile, []LocalTrack, []pendingFile) {
	sibling, agreed := soleSiblingIdentity(out.links)
	if !agreed || sibling.Provider != ProviderReleaseGroup {
		return named, locals, pending
	}
	titles := m.albumTitles(ctx, []string{sibling.ExternalID})
	var keptNamed []pendingFile
	var keptLocals []LocalTrack
	for i, file := range named {
		if onAlbum(locals[i].Title, titles) {
			pending = append(pending, file)
			continue
		}
		keptNamed, keptLocals = append(keptNamed, file), append(keptLocals, locals[i])
	}
	return keptNamed, keptLocals, pending
}

// namesFromAudio fingerprints unidentified files in one call, returning recovered tracks, release groups to seed recall (most agreed first) and files still pending.
func (m Matcher) namesFromAudio(
	ctx context.Context, out *batchResult, files []pendingFile,
) (named []pendingFile, locals []LocalTrack, seeds []string, pending []pendingFile) {
	paths := make([]string, len(files))
	for i, file := range files {
		paths[i] = path.Join(out.rootPath, out.observed[file.index].File.RelPath)
	}
	prints, err := m.fingerprints.Fingerprint(ctx, paths)
	if err != nil || len(prints) != len(files) {
		m.logger.Warn("fingerprinting failed", slog.Any("error", err))
		for _, file := range files {
			out.note(file.index, library.AttemptPass{Pass: PassFingerprint, Outcome: PassOutcomeFailed})
		}
		return nil, nil, nil, files
	}

	recognised := make([][]acoustid.Recording, len(files))
	answers := lookupAll(ctx, m.acoustID, prints)
	for i, file := range files {
		if prints[i].Err != nil || prints[i].Chromaprint == "" {
			out.note(file.index, library.AttemptPass{Pass: PassFingerprint, Outcome: PassOutcomeNone})
			continue
		}
		matches, err := answers[i].Matches, answers[i].Err
		if err != nil {
			m.logger.Warn("acoustid lookup failed",
				slog.String("path", out.observed[file.index].File.RelPath), slog.Any("error", err))
			out.note(file.index, library.AttemptPass{Pass: PassFingerprint, Outcome: PassOutcomeFailed})
			out.unanswered[file.index] = true
			continue
		}
		recognised[i] = namedRecordings(matches)
	}

	artist := consensusArtist(recognised)
	groupCounts := make(map[string]int)
	var groupOrder []string
	for i, file := range files {
		one := out.observed[file.index]
		recording, found := chooseRecording(recognised[i], artist, prints[i].Duration)
		if !found {
			if len(recognised[i]) == 0 && out.noted(file.index, PassFingerprint) {
				// The lookup already recorded why it answered nothing.
				pending = append(pending, file)
				continue
			}
			out.note(file.index, library.AttemptPass{Pass: PassFingerprint, Outcome: PassOutcomeNone})
			pending = append(pending, file)
			continue
		}
		file.recordings = sameAudio(recognised[i], recording)
		named = append(named, file)
		locals = append(locals, recordedTrack(one, recording, prints[i].Duration))
		for _, group := range recording.ReleaseGroupMBIDs {
			if groupCounts[group] == 0 {
				groupOrder = append(groupOrder, group)
			}
			groupCounts[group]++
		}
	}
	slices.SortStableFunc(groupOrder, func(a, b string) int { return groupCounts[b] - groupCounts[a] })
	return named, locals, groupOrder, pending
}

// namedRecordings is every recording a lookup named, best-scoring match first.
func namedRecordings(matches []acoustid.Match) []acoustid.Recording {
	var recordings []acoustid.Recording
	for _, match := range matches {
		for _, recording := range match.Recordings {
			if recording.Title != "" {
				recordings = append(recordings, recording)
			}
		}
	}
	return recordings
}

// consensusArtist is the artist most files agree on, counted once per file: AcoustID is crowd-contributed and one file cannot tell a wrong link from a right one.
func consensusArtist(recognised [][]acoustid.Recording) string {
	counts := make(map[string]int)
	names := make(map[string]string)
	for _, recordings := range recognised {
		seen := make(map[string]bool)
		for _, recording := range recordings {
			key := strings.ToLower(strings.TrimSpace(recording.Artist))
			if key == "" || seen[key] {
				continue
			}
			seen[key] = true
			counts[key]++
			names[key] = recording.Artist
		}
	}
	best, bestCount := "", 1
	for key, count := range counts {
		if count > bestCount || (count == bestCount && key < best) {
			best, bestCount = key, count
		}
	}
	return names[best]
}

// chooseRecording picks which of one file's candidates it actually is: the folder's
// own artist decides, and among that artist's recordings the one whose length is
// closest to the file's. With no consensus the closest length alone decides.
func chooseRecording(
	recordings []acoustid.Recording, artist string, duration time.Duration,
) (acoustid.Recording, bool) {
	best, found := acoustid.Recording{}, false
	for _, recording := range recordings {
		if artist != "" && !strings.EqualFold(recording.Artist, artist) {
			continue
		}
		if !found || closer(recording.Duration, best.Duration, duration) {
			best, found = recording, true
		}
	}
	if found {
		return best, true
	}
	for _, recording := range recordings {
		if !found || closer(recording.Duration, best.Duration, duration) {
			best, found = recording, true
		}
	}
	return best, found
}

// sameAudio is the chosen recording first, then every other one of its title and artist within
// trackLengthTolerance: AcoustID's crowd-sourced links also name other songs of the same length.
func sameAudio(recordings []acoustid.Recording, chosen acoustid.Recording) []string {
	mbids := []string{chosen.MBID}
	for _, recording := range recordings {
		if recording.MBID != chosen.MBID && !slices.Contains(mbids, recording.MBID) &&
			strings.EqualFold(recording.Artist, chosen.Artist) && (recording.Duration-chosen.Duration).Abs() <= trackLengthTolerance &&
			sameTrackTitle(recording.Title, chosen.Title) && !match.AnotherRecording(chosen.Title, recording.Title, match.VouchAudio) {
			mbids = append(mbids, recording.MBID)
		}
	}
	return mbids
}

// closer reports whether candidate is nearer to want than incumbent is.
func closer(candidate, incumbent, want time.Duration) bool {
	if want <= 0 {
		return false
	}
	return (candidate - want).Abs() < (incumbent - want).Abs()
}

// recordedTrack is one file as album matching sees it once its audio has been
// recognised: the names come from the recording, the length from the file itself,
// and the position from its name, since AcoustID knows neither.
func recordedTrack(one scan.Observed, recording acoustid.Recording, decoded time.Duration) LocalTrack {
	return recordedLocal(ReadLocalTrack(one.Probe.Tags, one.Probe.Measured, one.File.RelPath), recording, decoded)
}

// recordedLocal is a local track with the names its audio gave it.
func recordedLocal(local LocalTrack, recording acoustid.Recording, decoded time.Duration) LocalTrack {
	// A name recovered from the audio is evidence of the same standing as a tag --
	// stronger, in truth, since a tag can say anything and the audio cannot.
	local.Title = Claim{Value: recording.Title, Provenance: ProvenanceTag}
	local.Artist = Claim{Value: recording.Artist, Provenance: ProvenanceTag}
	// The recording id is not asserted because AcoustID names every recording of one performance and picking one refutes releases using another; fpcalc's real length tells an album from a box set.
	if local.Duration == 0 {
		local.Duration = decoded
	}
	if local.Duration == 0 {
		local.Duration = recording.Duration
	}
	return local
}

// chainConfig is the chain's thresholds, with the configured identification threshold when one
// is wired.
func (m Matcher) chainConfig() model.ChainConfig {
	chain := m.chain
	if m.threshold != nil {
		chain.AmbiguityThreshold = m.threshold()
	}
	return chain
}

// runChain runs the ADR-24 chain per pending file, answering what is still unresolved; a file
// whose strategy failed to run is dropped unqueued, so a transient failure never reads as "no candidates".
func (m Matcher) runChain(
	ctx context.Context, out *batchResult, pass string, identifiers []model.Identifier, files []pendingFile,
) []pendingFile {
	var pending []pendingFile
	for _, file := range files {
		one := out.observed[file.index]
		mediaObjectID := out.mediaObjectIDs[file.index]
		fileRef := model.FileRef{MediaObjectID: &mediaObjectID, RootFolderID: &out.rootFolderID, RelPath: one.File.RelPath}
		config := m.chainConfig()
		config.Lead = works.LeadRule(m.categories, out.categoryID, m.threshold, batch.MatchRequest{})
		result, err := model.RunChain(ctx, identifiers, fileRef, config)
		if err != nil {
			m.logger.Warn("identify failed", slog.String("path", one.File.RelPath), slog.Any("error", err))
			out.note(file.index, library.AttemptPass{Pass: pass, Outcome: PassOutcomeFailed})
			continue
		}
		if result.Best != nil && result.Best.ExternalID != nil && slices.Contains(file.refuted, result.Best.ExternalID.ExternalID) {
			result.Best = nil
		}
		if result.Best == nil || result.Best.ExternalID == nil {
			if len(result.Candidates) > 0 {
				file.candidates = result.Candidates
			}
			out.note(file.index, library.AttemptPass{
				Pass: pass, Outcome: PassOutcomeNone, Candidates: library.AttemptCandidatesFrom(result.Candidates),
			})
			pending = append(pending, file)
			continue
		}
		provider, externalID := result.Best.ExternalID.Provider, result.Best.ExternalID.ExternalID
		if (pass == PassEmbeddedTags || pass == PassMediaServer) && provider == ProviderRelease && m.albums != nil {
			// Keyed by its release it would become a second album beside the one keyed by its group.
			group, outcome := m.releaseGroupOf(ctx, out, externalID)
			if outcome != PassOutcomeIdentified {
				out.note(file.index, library.AttemptPass{Pass: pass, Outcome: outcome})
				pending = append(pending, file)
				continue
			}
			provider, externalID = ProviderReleaseGroup, group
		}
		if (pass == PassEmbeddedTags || pass == PassMediaServer) && result.Best.ExternalID.Provider == ProviderReleaseGroup {
			current, known := m.currentReleaseGroup(ctx, out, externalID)
			if !known {
				out.note(file.index, library.AttemptPass{Pass: pass, Outcome: PassOutcomeRetired})
				pending = append(pending, file)
				continue
			}
			externalID = current
		}
		if pass != PassEmbeddedTags {
			out.note(file.index, library.AttemptPass{
				Pass: pass, Outcome: PassOutcomeIdentified, Candidates: library.AttemptCandidatesFrom(result.Candidates),
			})
		}
		out.identify(file.index, library.WorkLink{
			Provider: provider, ExternalID: externalID,
			Confidence: result.Best.ExternalID.Confidence, Work: newWorkIdentity(one),
			Edition: newEditionLink(one), RootFolderID: out.rootFolderID, MediaObjectID: mediaObjectID,
		}, ReadTrackFile(mediaObjectID, one.File.RelPath, one.Probe.Tags))
		delete(out.unanswered, file.index)
	}
	return pending
}

// currentReleaseGroup checks an embedded release group once per batch: a merged id answers the
// group it was merged into, a retired one is not known; an unreachable source trusts the tags.
func (m Matcher) currentReleaseGroup(ctx context.Context, out *batchResult, mbid string) (string, bool) {
	if m.albums == nil {
		return mbid, true
	}
	if current, checked := out.releaseGroups[mbid]; checked {
		return current, current != ""
	}
	current := mbid
	group, _, err := m.albums.Album(ctx, musicbrainz.PriorityIdentify, mbid, "")
	switch {
	case errors.Is(err, musicbrainz.ErrNotFound):
		current = ""
	case err == nil && group.MBID != "":
		current = group.MBID
	}
	out.releaseGroups[mbid] = current
	return current, current != ""
}

// releaseGroupOf resolves an embedded release once per batch: unknown is retired, unreachable failed (retried next scan).
func (m Matcher) releaseGroupOf(ctx context.Context, out *batchResult, release string) (string, string) {
	if group, checked := out.groupOfRelease[release]; checked {
		return group.id, group.outcome
	}
	group, err := m.albums.ReleaseGroupOf(ctx, musicbrainz.PriorityIdentify, release)
	resolved := resolvedRelease{id: group, outcome: PassOutcomeIdentified}
	switch {
	case errors.Is(err, musicbrainz.ErrNotFound):
		resolved = resolvedRelease{outcome: PassOutcomeRetired}
	case err != nil:
		resolved = resolvedRelease{outcome: PassOutcomeFailed}
	}
	out.groupOfRelease[release] = resolved
	return resolved.id, resolved.outcome
}

// resolvedRelease is an embedded release's group, or the pass outcome that kept it from having one.
type resolvedRelease struct{ id, outcome string }

// identifyAlbums matches pending files album by album: identified links each file to the release,
// ambiguous is queued rather than guessed per file, anything else stays pending for later passes.
func (m Matcher) identifyAlbums(ctx context.Context, out *batchResult, files []pendingFile) []pendingFile {
	var seeds []string
	if sibling, agreed := soleSiblingIdentity(out.links); agreed && sibling.Provider == ProviderReleaseGroup {
		seeds = []string{sibling.ExternalID}
	}

	var pending []pendingFile
	files, copies := withoutCopies(out.observed, files)
	groups := groupByAlbum(out.observed, files)
	if named := m.namedFolderRelease(ctx, out, groups, files); named != "" {
		// The folder's name names the release its tags split (singles collected), as the import keeps it whole.
		decision, err := m.matchAlbum(ctx, out, files, Seeds{Grabbed: []string{named}})
		if err == nil && decision.Outcome == AlbumIdentified {
			return out.followCopies(copies, m.settleAlbum(ctx, out, files, decision))
		}
	}
	for _, group := range groups {
		decision, err := m.matchAlbum(ctx, out, group, Seeds{Siblings: seeds})
		if err != nil {
			pending = append(pending, group...)
			continue
		}
		if !decision.settled() {
			if parts := splitByTrackTotal(out.observed, group); len(parts) > 1 {
				for _, part := range parts {
					if decision, err := m.matchAlbum(ctx, out, part, Seeds{Siblings: seeds}); err != nil {
						pending = append(pending, part...)
					} else {
						pending = append(pending, m.settleAlbum(ctx, out, part, decision)...)
					}
				}
				continue
			}
		}
		pending = append(pending, m.settleAlbum(ctx, out, group, decision)...)
	}
	return out.followCopies(copies, pending)
}

// namedFolderRelease is the release group a folder nothing identified yet is named after when its tags split it into
// several albums, confirmed as at import (FolderRelease); "" otherwise.
func (m Matcher) namedFolderRelease(ctx context.Context, out *batchResult, groups [][]pendingFile, files []pendingFile) string {
	if len(groups) < 2 || len(out.links) > 0 {
		return ""
	}
	folder := path.Base(path.Join(out.rootPath, path.Dir(out.observed[files[0].index].File.RelPath)))
	relPaths := make([]string, len(files))
	for i, file := range files {
		relPaths[i] = out.observed[file.index].File.RelPath
	}
	named, err := FolderRelease(ctx, m.albums, folder, albumFiles(relPaths))
	if err != nil {
		m.logger.Warn("folder name could not be checked, its tags group it", slog.String("folder", folder), slog.Any("error", err))
	}
	return named
}

// settleAlbum applies an album decision; the files an identified album has no track for are
// matched once more against the other albums the folder's identified files name -- Nofik Nofik's
// "Rio" folder holds the album and six of the "Rio EP"'s eight tracks tagged, two untagged.
func (m Matcher) settleAlbum(ctx context.Context, out *batchResult, group []pendingFile, decision AlbumDecision) []pendingFile {
	left := applyAlbumDecision(out, PassAlbumMatch, group, decision)
	if decision.Outcome != AlbumIdentified || len(left) == 0 {
		return left
	}
	others := otherSiblingAlbums(out.links, decision.Best.Candidate.ReleaseGroup.MBID)
	if len(others) == 0 {
		return left
	}
	rematch, err := m.matchAlbum(ctx, out, left, Seeds{Siblings: others})
	if err != nil || rematch.Outcome != AlbumIdentified {
		return left
	}
	return applyAlbumDecision(out, PassAlbumMatch, left, rematch)
}

// otherSiblingAlbums is every release group the batch's identified files name, but the one given.
func otherSiblingAlbums(links []library.WorkLink, except string) []string {
	var others []string
	for _, link := range links {
		if link.Provider == ProviderReleaseGroup && link.ExternalID != except && !slices.Contains(others, link.ExternalID) {
			others = append(others, link.ExternalID)
		}
	}
	return others
}

// matchAlbum matches one group of files as an album, recording a failed lookup on each file.
func (m Matcher) matchAlbum(ctx context.Context, out *batchResult, group []pendingFile, seeds Seeds) (AlbumDecision, error) {
	locals := make([]LocalTrack, len(group))
	for i, file := range group {
		one := out.observed[file.index]
		locals[i] = ReadLocalTrack(one.Probe.Tags, one.Probe.Measured, one.File.RelPath)
	}
	decision, err := IdentifyAlbum(ctx, m.albums, musicbrainz.PriorityIdentify, locals, seeds)
	if err != nil {
		m.logger.Warn("album identification failed",
			slog.String("path", out.observed[group[0].index].File.RelPath), slog.Any("error", err))
		for _, file := range group {
			out.note(file.index, library.AttemptPass{Pass: PassAlbumMatch, Outcome: PassOutcomeFailed})
			out.unanswered[file.index] = true
		}
		return AlbumDecision{}, err
	}
	return decision.Within(m.chainConfig().AmbiguityThreshold), nil
}

// splitByTrackTotal separates a group whose track numbers collide by the total each file claims:
// "3/10" and "3" under one album tag are two releases, an album's first half and its single.
func splitByTrackTotal(observed []scan.Observed, group []pendingFile) [][]pendingFile {
	numbered := make(map[int]bool)
	collide := false
	parts := make(map[int][]pendingFile)
	var totals []int
	for _, file := range group {
		tags := observed[file.index].Probe.Tags
		value := tags.First("tracknumber", "track")
		if number := firstTrackNumber(value); number > 0 {
			collide = collide || numbered[number]
			numbered[number] = true
		}
		total := trackTotal(value, tags.First("tracktotal", "totaltracks"))
		if _, seen := parts[total]; !seen {
			totals = append(totals, total)
		}
		parts[total] = append(parts[total], file)
	}
	if !collide || len(totals) < 2 {
		return nil
	}
	split := make([][]pendingFile, len(totals))
	for i, total := range totals {
		split[i] = parts[total]
	}
	return split
}

// applyAlbumDecision records one album match: identified links files to tracks, ambiguous is queued, anything else stays pending; shared by the tag pass and the fingerprint pass.
func applyAlbumDecision(
	out *batchResult, pass string, group []pendingFile, decision AlbumDecision,
) []pendingFile {
	candidates := AlbumCandidates(decision)
	for i, file := range group {
		outcome := string(decision.Outcome)
		if decision.Outcome == AlbumIdentified && decision.Best.Tracks[i] == nil {
			outcome = PassOutcomeUnplaced
		}
		out.note(file.index, library.AttemptPass{
			Pass: pass, Outcome: outcome, Candidates: library.AttemptCandidatesFrom(candidates),
		})
	}
	switch decision.Outcome {
	case AlbumIdentified:
		// A file the album has no track for is evidence against it: text search may not put it back
		// by its tags, and the track pass looks for the album its recording is really on.
		var unplaced []pendingFile
		for i, file := range group {
			track := decision.Best.Tracks[i]
			if track == nil {
				file.refuted = append(file.refuted, decision.Best.Candidate.ReleaseGroup.MBID)
				unplaced = append(unplaced, file)
				continue
			}
			out.identify(file.index, albumLink(out, file.index, *decision.Best), albumTrackFile(out, file.index, track))
			delete(out.unanswered, file.index)
		}
		return unplaced
	case AlbumAmbiguous:
		for _, file := range group {
			out.queue(file.index, candidates)
		}
	default:
		return group
	}
	return nil
}

// groupByAlbum splits pending files into the albums their tags name, by the rule import shares (GroupByAlbumTags).
func groupByAlbum(observed []scan.Observed, files []pendingFile) [][]pendingFile {
	tags := make([]AlbumTags, len(files))
	for i, file := range files {
		tags[i] = AlbumTagsOf(observed[file.index].Probe.Tags)
	}
	groups := GroupByAlbumTags(tags)
	result := make([][]pendingFile, len(groups))
	for g, members := range groups {
		for _, i := range members {
			result[g] = append(result[g], files[i])
		}
	}
	return result
}

// albumLink links one placed file of an identified album to its release group and release.
func albumLink(out *batchResult, index int, best ReleaseScore) library.WorkLink {
	confidence := albumConfidence(best)
	release := best.Candidate.Release.MBID
	return library.WorkLink{
		Provider: albumExternalID(best.Candidate.ReleaseGroup.MBID, confidence).Provider, ExternalID: best.Candidate.ReleaseGroup.MBID, Confidence: confidence,
		Work:         matchedWorkIdentity(out.observed[index], best.Candidate.ReleaseGroup),
		RootFolderID: out.rootFolderID, MediaObjectID: out.mediaObjectIDs[index],
		Edition: &library.EditionLink{
			Provider: releaseProvider(release), ExternalID: release, Confidence: confidence,
			Edition: library.EditionIdentity{Kind: "unknown", Label: release},
		},
	}
}

// albumTrackFile is the file as its matched track, so wanting and alignment use the
// release's own position and recording rather than the file's possibly missing tags.
func albumTrackFile(out *batchResult, index int, track *ReleaseTrack) TrackFile {
	file := ReadTrackFile(out.mediaObjectIDs[index], out.observed[index].File.RelPath, out.observed[index].Probe.Tags)
	file.Disc, file.Track, file.RecordingMBID = track.Disc, track.Position, track.RecordingMBID
	if file.Title == "" {
		file.Title = track.Title
	}
	return file
}

// siblingConfidence is below anything a strategy reports for the file itself:
// the evidence is where the file sits, not what it says.
const siblingConfidence = 0.5

// siblingCandidate is the folder's album offered to a file the sibling rule did not take.
func siblingCandidate(sibling library.WorkLink) model.Identification {
	return model.Identification{
		Strategy:   StrategySibling,
		ExternalID: &model.ExternalID{Provider: sibling.Provider, ExternalID: sibling.ExternalID, Confidence: siblingConfidence},
		Precedence: model.PrecedenceSearched,
		Confidence: siblingConfidence,
		Evidence:   []model.MatchEvidence{{Kind: EvidenceTitle, Detail: sibling.Work.CanonicalTitle}},
	}
}

// siblingFloor is how many identified files in a folder make their agreement enough when they are fewer than the rest.
const siblingFloor = 3

// soleSiblingIdentity is the one album every identified file in a folder
// resolved to, or false when there were none or they disagreed.
func soleSiblingIdentity(links []library.WorkLink) (library.WorkLink, bool) {
	if len(links) == 0 {
		return library.WorkLink{}, false
	}
	for _, link := range links[1:] {
		if link.Provider != links[0].Provider || link.ExternalID != links[0].ExternalID {
			return library.WorkLink{}, false
		}
	}
	return links[0], true
}
