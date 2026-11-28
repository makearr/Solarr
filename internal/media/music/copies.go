package music

import (
	"path"
	"slices"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/db/library"

	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

// copyDurationSlack is how far two encodings of one track may differ in length.
const copyDurationSlack = 5 * time.Second

// withoutCopies splits a folder's files into one per track and the further copies of them: the same name in another
// format and as long, as an upgrade leaves behind. An album matcher counts files against a tracklist, so a folder
// holding two formats of its tracks would fit no release. copies maps a kept file's batch index to its other copies.
func withoutCopies(observed []scan.Observed, files []pendingFile) (kept []pendingFile, copies map[int][]pendingFile) {
	named := map[string][]int{}
	for _, file := range files {
		relPath := observed[file.index].File.RelPath
		key := strings.ToLower(strings.TrimSuffix(relPath, path.Ext(relPath)))
		named[key] = append(named[key], file.index)
	}
	primary := map[int]int{}
	for _, indexes := range named {
		if len(indexes) < 2 {
			continue
		}
		best := slices.MinFunc(indexes, func(a, b int) int { return betterCopy(observed[a], observed[b]) })
		for _, index := range indexes {
			if index != best && sameLength(observed[best].Probe.Measured.Duration, observed[index].Probe.Measured.Duration) {
				primary[index] = best
			}
		}
	}
	copies = map[int][]pendingFile{}
	for _, file := range files {
		if best, extra := primary[file.index]; extra {
			copies[best] = append(copies[best], file)
			continue
		}
		kept = append(kept, file)
	}
	return kept, copies
}

// betterCopy orders copies of one track: lossless first, then the higher bitrate, then the name.
func betterCopy(a, b scan.Observed) int {
	lossless := func(one scan.Observed) int {
		if mediatool.LosslessCodec(one.Probe.Measured.AudioCodec) {
			return 0
		}
		return 1
	}
	if order := lossless(a) - lossless(b); order != 0 {
		return order
	}
	if a.Probe.Measured.AudioBitrate != b.Probe.Measured.AudioBitrate {
		if a.Probe.Measured.AudioBitrate > b.Probe.Measured.AudioBitrate {
			return -1
		}
		return 1
	}
	return strings.Compare(a.File.RelPath, b.File.RelPath)
}

func sameLength(a, b time.Duration) bool {
	return a > 0 && b > 0 && (a-b).Abs() <= copyDurationSlack
}

// followCopies gives each further copy what its kept file got: the same track, the same question for a person, or a
// place among the files still pending.
func (r *batchResult) followCopies(copies map[int][]pendingFile, pending []pendingFile) []pendingFile {
	for best, extras := range copies {
		for _, extra := range extras {
			r.passes[extra.index] = slices.Clone(r.passes[best])
			if at := slices.IndexFunc(pending, func(file pendingFile) bool { return file.index == best }); at >= 0 {
				extra.candidates, extra.refuted = pending[at].candidates, slices.Clone(pending[at].refuted)
				pending = append(pending, extra)
				continue
			}
			if at := slices.Index(r.queuedIndexes, best); at >= 0 {
				r.queue(extra.index, r.queued[at].Candidates)
				continue
			}
			linked := slices.IndexFunc(r.links, func(link library.WorkLink) bool { return link.MediaObjectID == r.mediaObjectIDs[best] })
			if linked < 0 {
				pending = append(pending, extra)
				continue
			}
			link, track := r.links[linked], r.trackFiles[linked]
			link.MediaObjectID = r.mediaObjectIDs[extra.index]
			track.MediaObjectID, track.RelPath = r.mediaObjectIDs[extra.index], r.observed[extra.index].File.RelPath
			r.identify(extra.index, link, track)
		}
	}
	return pending
}
