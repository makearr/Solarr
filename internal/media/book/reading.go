package book

import (
	"regexp"

	"github.com/makearr/Solarr/internal/identify/parsebook"
)

// The running times of one book's readings differ by their narrators' pace, not by half.
const shortestReading, longestReading = 0.67, 1.5

// wellKnown is how many more ratings or editions, and how many at least, make one of two namesakes the known book.
const wellKnownFactor, wellKnownFloor = 5, 10

var syntheticVoiceRe = regexp.MustCompile(`(?i)\b(?:virtual voice|digital voice|synthesi[sz]ed|synthetic|ai voice|text.to.speech)\b`)

func syntheticVoice(narrator string) bool { return syntheticVoiceRe.MatchString(narrator) }

// runsOtherwise says the files play for a length this reading cannot have.
func (c Candidate) runsOtherwise(info parsebook.Info) bool {
	if c.RuntimeMin <= 0 || info.RuntimeMs <= 0 {
		return false
	}
	ratio := float64(info.RuntimeMs) / float64(c.RuntimeMin*60_000)
	return ratio > longestReading || ratio < shortestReading && !info.RuntimePartial
}

// knownOne is, of books one name fits equally, the one whose length fits, read by a person, whole, and far better known;
// else the source's first.
func knownOne(candidates []Candidate, info parsebook.Info) Candidate {
	flaws := func(c Candidate) (count int) {
		for _, flaw := range []bool{c.runsOtherwise(info), c.Synthetic, c.Abridged && !info.Abridged} {
			count *= 2
			if flaw {
				count++
			}
		}
		return count
	}
	best := candidates[0]
	for _, candidate := range candidates[1:] {
		switch {
		case flaws(candidate) < flaws(best):
			best = candidate
		case flaws(candidate) == flaws(best) && candidate.Votes >= wellKnownFloor && candidate.Votes >= wellKnownFactor*max(best.Votes, 1):
			best = candidate
		}
	}
	return best
}
