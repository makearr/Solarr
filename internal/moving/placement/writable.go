package placement

import "slices"

// WritableDestination is where a library puts a file it cannot put beside the original: the root of the same library with
// the most room that takes new files, never the root named by exclude (the read-only one the file is on). false when no
// root of the library can take it. Every path that must not write to a read-only root asks here, so they agree.
func WritableDestination(candidates []RootCandidate, sizeBytes, exclude int64) (RootCandidate, bool) {
	others := slices.DeleteFunc(slices.Clone(candidates), func(candidate RootCandidate) bool { return candidate.RootFolderID == exclude })
	chosen, decision, err := Resolve(Request{SizeBytes: sizeBytes, Strategy: StrategyMostFreeSpace}, others)
	if err != nil || decision.Outcome != OutcomePlaced {
		return RootCandidate{}, false
	}
	return chosen, true
}
