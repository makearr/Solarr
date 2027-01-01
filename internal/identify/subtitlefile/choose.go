package subtitlefile

import (
	"bytes"
	"crypto/sha256"
	"time"
)

// HearingRule is how a quality profile treats subtitles for the hearing impaired.
type HearingRule string

// The rules: Fallback (the zero value means it) keeps one only when its language has no other, Prefer keeps it in place
// of the other, Keep keeps both and Drop keeps none.
const (
	Fallback HearingRule = "fallback"
	Prefer   HearingRule = "prefer"
	Keep     HearingRule = "keep"
	Drop     HearingRule = "drop"
)

// Policy is what a quality profile keeps of subtitles; the zero value is the default.
type Policy struct {
	DropForced bool
	// SearchForced downloads forced subtitles too; otherwise they are only taken when a release or folder brings them.
	SearchForced    bool
	HearingImpaired HearingRule
}

// File is one subtitle of a video, as its name read it; Data is its content, nil when it was not read.
type File struct {
	Track Track
	Data  []byte
}

// forcedPerMinute is the cue rate under which a subtitle covers only the lines in another language.
const (
	forcedPerMinute = 3.0
	forcedRuntime   = 10 * time.Minute
)

// describedShare and describedCues are how much of a subtitle must describe sound or name speakers to be one for the
// hearing impaired.
const (
	describedShare = 0.05
	describedCues  = 5
)

// Ambiguous says which files share their language with another file their name does not tell it apart from, so that
// their content is worth reading.
func Ambiguous(tracks []Track) []bool {
	unmarked := map[string]int{}
	for _, track := range tracks {
		if !track.Forced && !track.HearingImpaired {
			unmarked[track.Language+"/"+track.Format]++
		}
	}
	out := make([]bool, len(tracks))
	for index, track := range tracks {
		out[index] = !track.Forced && !track.HearingImpaired && unmarked[track.Language+"/"+track.Format] > 1
	}
	return out
}

// TellApart marks, from their content, the files of one video that their names leave alike.
func TellApart(files []File) []Track {
	tracks := make([]Track, len(files))
	for index, file := range files {
		tracks[index] = file.Track
	}
	read := make([]Content, len(files))
	running := map[string]time.Duration{}
	for index, file := range files {
		read[index] = Read(file.Data)
		running[tracks[index].Language] = max(running[tracks[index].Language], read[index].End)
	}
	for index, unsure := range Ambiguous(tracks) {
		content := read[index]
		if !unsure || content.Cues == 0 {
			continue
		}
		length := running[tracks[index].Language]
		switch {
		case length >= forcedRuntime && float64(content.Cues)/length.Minutes() < forcedPerMinute:
			tracks[index].Forced = true
		case content.Described >= describedCues && float64(content.Described) >= describedShare*float64(content.Cues):
			tracks[index].HearingImpaired = true
		}
	}
	return tracks
}

// Reason is why a file is left where it is.
type Reason string

// The reasons.
const (
	Identical      Reason = "identical"
	ForcedDropped  Reason = "forced_dropped"
	HearingDropped Reason = "hearing_dropped"
	HearingUnused  Reason = "hearing_unused"
	NormalUnused   Reason = "normal_unused"
)

// Choice is what is done with one file of a video.
type Choice struct {
	Track Track
	// Left is why the file is not kept; empty when it is.
	Left Reason
	// Number tells kept files apart that nothing else does: 0 for the first, then 2, 3 and so on.
	Number int
}

// Choose decides which of one video's subtitle files the policy keeps.
func Choose(policy Policy, files []File) []Choice {
	tracks := TellApart(files)
	choices := make([]Choice, len(files))
	// Alike bytes under two languages are left alone: a name says something the content does not.
	seen := map[string]bool{}
	normal, hearing := map[string]bool{}, map[string]bool{}
	for index, track := range tracks {
		choices[index].Track = track
		if data := files[index].Data; len(bytes.TrimSpace(data)) > 0 {
			hash := sha256.Sum256(data)
			sum := track.Language + "/" + string(hash[:])
			if seen[sum] {
				choices[index].Left = Identical
				continue
			}
			seen[sum] = true
		}
		switch {
		case track.Forced:
		case track.HearingImpaired:
			hearing[track.Language] = true
		default:
			normal[track.Language] = true
		}
	}
	taken := map[Track]int{}
	for index := range choices {
		choice := &choices[index]
		if choice.Left != "" {
			continue
		}
		track := choice.Track
		switch {
		case track.Forced && policy.DropForced:
			choice.Left = ForcedDropped
		case track.Forced:
		case track.HearingImpaired && policy.HearingImpaired == Drop:
			choice.Left = HearingDropped
		case track.HearingImpaired && policy.HearingImpaired != Keep && policy.HearingImpaired != Prefer && normal[track.Language]:
			choice.Left = HearingUnused
		case !track.HearingImpaired && policy.HearingImpaired == Prefer && hearing[track.Language]:
			choice.Left = NormalUnused
		}
		if choice.Left != "" {
			continue
		}
		if taken[track]++; taken[track] > 1 {
			choice.Number = taken[track]
		}
	}
	return choices
}
