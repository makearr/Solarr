package adult

import (
	"cmp"
	"context"
	"math/bits"
	"slices"
	"strconv"

	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/metadata/stashbox"
	"github.com/makearr/Solarr/internal/metadata/whisparr"
)

// PhashNear is the farthest a listed phash may be from a file's, in bits, and still be offered for review.
const PhashNear = 8

// PhashLinks is the farthest a phash hit may be and still place the file by itself: Stash's ffmpeg seek can land on a neighbouring frame, about 2 bits.
const PhashLinks = 2

// whisparrPhashBatch are the most files one lookup at Whisparr's server names, per source (its own limits).
var whisparrPhashBatch = map[string]int{whisparr.FingerprintSourceStashDB: 100, whisparr.FingerprintSourceTpdb: 20}

// whisparrPhashCandidates is how many of Whisparr's nearest scenes for a file are read and offered.
const whisparrPhashCandidates = 3

// PhashHit is a scene a server lists near a file's phash, and how many bits the nearest of its phashes differs by.
type PhashHit struct {
	Scene    Scene
	Distance int
}

// PhashText is a phash as Stash and the stash-box servers write it: lowercase hex without leading zeros.
func PhashText(phash uint64) string { return strconv.FormatUint(phash, 16) }

// phashDistance is how far the nearest PHASH a server lists for the scene is from phash; ok is false when it lists none.
func phashDistance(scene Scene, phash uint64) (distance int, ok bool) {
	distance = 65
	for _, print := range scene.Fingerprint {
		if print.Algorithm != stashbox.AlgorithmPHash {
			continue
		}
		listed, err := strconv.ParseUint(print.Hash, 16, 64)
		if err != nil {
			continue
		}
		distance, ok = min(distance, bits.OnesCount64(listed^phash)), true
	}
	return distance, ok
}

// ByPhashes finds the scenes near each phash: the library's stash-box servers in its order, a later one asked only about
// what the earlier ones did not know, then Whisparr's server when the library asks it. Hits are nearest first.
func (s Service) ByPhashes(ctx context.Context, categoryID int64, phashes []uint64) map[uint64][]PhashHit {
	found := map[uint64][]PhashHit{}
	left := slices.Compact(slices.Sorted(slices.Values(phashes)))
	order := s.order(categoryID)
	for _, name := range order {
		server, ok := s.Servers[name]
		if !ok || server == nil || !server.Configured() || len(left) == 0 {
			continue
		}
		for chunk := range slices.Chunk(left, fingerprintsPerQuery) {
			files := make([][]stashbox.Fingerprint, len(chunk))
			for i, phash := range chunk {
				files[i] = []stashbox.Fingerprint{{Hash: PhashText(phash), Algorithm: stashbox.AlgorithmPHash}}
			}
			answers, err := server.ScenesByFingerprint(ctx, files)
			if err != nil {
				s.warn(name, "phash", err)
				continue
			}
			for i, answer := range answers {
				if i >= len(chunk) {
					break
				}
				for _, listed := range answer {
					scene := FromStashBox(name, listed)
					// A scene that does not list the hash it was found by cannot say how near it is.
					if distance, ok := phashDistance(scene, chunk[i]); ok && distance <= PhashNear {
						found[chunk[i]] = append(found[chunk[i]], PhashHit{Scene: scene, Distance: distance})
					}
				}
			}
		}
		left = slices.DeleteFunc(left, func(phash uint64) bool { _, known := found[phash]; return known })
	}
	if s.Whisparr != nil && slices.Contains(order, sourceWhisparr) {
		s.phashesAtWhisparr(ctx, categoryID, left, found)
	}
	for phash := range found {
		slices.SortStableFunc(found[phash], func(a, b PhashHit) int { return cmp.Compare(a.Distance, b.Distance) })
	}
	return found
}

// phashesAtWhisparr asks Whisparr's server, which keeps the phashes it has seen and measures the distance itself, about
// the phashes no stash-box server knew: by StashDB's scenes, then ThePornDB's for what is still left.
func (s Service) phashesAtWhisparr(ctx context.Context, categoryID int64, left []uint64, found map[uint64][]PhashHit) {
	for _, source := range []string{whisparr.FingerprintSourceStashDB, whisparr.FingerprintSourceTpdb} {
		for chunk := range slices.Chunk(left, whisparrPhashBatch[source]) {
			files := make([]whisparr.FileFingerprint, len(chunk))
			for i, phash := range chunk {
				files[i] = whisparr.FileFingerprint{Key: PhashText(phash), Phash: PhashText(phash)}
			}
			results, err := s.Whisparr.LookupFingerprints(ctx, source, files)
			if err != nil {
				s.warn(sourceWhisparr, "phash", err)
				continue
			}
			for _, result := range results {
				phash, err := strconv.ParseUint(result.Key, 16, 64)
				if err != nil || result.Status != whisparr.FingerprintMatched {
					continue
				}
				if hits := s.whisparrPhashHits(ctx, categoryID, source, result.Candidates); len(hits) > 0 {
					found[phash] = append(found[phash], hits...)
				}
			}
		}
		left = slices.DeleteFunc(left, func(phash uint64) bool { _, known := found[phash]; return known })
	}
}

// whisparrPhashHits reads the nearest of Whisparr's PHASH candidates for a file from the library's sources.
func (s Service) whisparrPhashHits(ctx context.Context, categoryID int64, source string, candidates []whisparr.FingerprintCandidate) []PhashHit {
	near := slices.DeleteFunc(slices.Clone(candidates), func(candidate whisparr.FingerprintCandidate) bool {
		return candidate.Algorithm != stashbox.AlgorithmPHash || candidate.Distance < 0 || candidate.Distance > PhashNear || candidate.SceneID == ""
	})
	slices.SortStableFunc(near, func(a, b whisparr.FingerprintCandidate) int { return cmp.Compare(a.Distance, b.Distance) })
	var hits []PhashHit
	for _, candidate := range near[:min(len(near), whisparrPhashCandidates)] {
		ids := IDs{StashDB: candidate.SceneID}
		if source == whisparr.FingerprintSourceTpdb {
			ids = IDs{ThePornDB: candidate.SceneID}
		}
		scene, err := s.FetchFor(ctx, categoryID, ids, Hint{})
		if err != nil {
			scene = Scene{IDs: ids}
		}
		hits = append(hits, PhashHit{Scene: scene, Distance: candidate.Distance})
	}
	return hits
}

// exactPhash are the scenes a file's phash is listed under within PhashLinks bits.
func exactPhash(hits []PhashHit) []Scene {
	var exact []Scene
	for _, hit := range hits {
		if hit.Distance <= PhashLinks {
			exact = append(exact, hit.Scene)
		}
	}
	return exact
}

// sharesID says two scenes are known to be one: they carry the same id at some server.
func sharesID(a, b IDs) bool {
	return (a.StashDB != "" && a.StashDB == b.StashDB) || (a.ThePornDB != "" && a.ThePornDB == b.ThePornDB) || (a.FansDB != "" && a.FansDB == b.FansDB)
}

// comparableIDs says two scenes are named at one server, so differing ids there mean two scenes.
func comparableIDs(a, b IDs) bool {
	return (a.StashDB != "" && b.StashDB != "") || (a.ThePornDB != "" && b.ThePornDB != "") || (a.FansDB != "" && b.FansDB != "")
}

// phashContradicts says an exact phash names another scene than the oshash did, at a server both are named at.
func phashContradicts(byOSHash Scene, exact []Scene) bool {
	contradicted := false
	for _, scene := range exact {
		if sharesID(scene.IDs, byOSHash.IDs) {
			return false
		}
		contradicted = contradicted || comparableIDs(scene.IDs, byOSHash.IDs)
	}
	return contradicted
}

// phashIdentifications are a file's phash hits as Review candidates, nearest first, each saying how near. A near hit
// of a scene of another length is likely another cut or another scene, and says so.
func phashIdentifications(hits []PhashHit, fileSec int) []model.Identification {
	out := make([]model.Identification, 0, len(hits))
	for _, hit := range hits {
		provider, externalID := CandidateID(hit.Scene.IDs)
		if externalID == "" {
			continue
		}
		evidence := []model.MatchEvidence{{Kind: EvidencePhash, Detail: strconv.Itoa(hit.Distance)}}
		if hit.Scene.Title != "" {
			evidence = append(evidence, model.MatchEvidence{Kind: "parse", Detail: hit.Scene.Title})
		}
		if hit.Scene.Date != "" {
			evidence = append(evidence, model.MatchEvidence{Kind: "date", Detail: hit.Scene.Date})
		}
		if hit.Scene.Studio != "" {
			evidence = append(evidence, model.MatchEvidence{Kind: "studio", Detail: hit.Scene.Studio})
		}
		confidence := 0.8 - 0.05*float64(hit.Distance)
		if hit.Distance > PhashLinks && fileSec > 0 && hit.Scene.DurationSec > 0 && !lengthAgrees(hit.Scene.DurationSec, fileSec) {
			confidence -= lengthDoubt
			evidence = append(evidence, model.MatchEvidence{Kind: EvidenceLength, Detail: strconv.Itoa(hit.Scene.DurationSec)})
		}
		out = append(out, model.Identification{
			Strategy:   EvidencePhash,
			ExternalID: &model.ExternalID{Provider: provider, ExternalID: externalID, Confidence: confidence},
			Precedence: model.PrecedenceMatched,
			Confidence: confidence,
			Evidence:   evidence,
		})
	}
	return out
}

// EvidencePhash marks a Review candidate found by the file's phash; its detail is the distance in bits.
const EvidencePhash = "phash"

// EvidenceLength marks a phash candidate whose length differs from the file's; its detail is the scene's seconds.
const EvidenceLength = "length"

// lengthDoubt is what a differing length takes off a near phash hit.
const lengthDoubt = 0.2
