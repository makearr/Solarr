package works

import (
	"context"

	"github.com/makearr/Solarr/internal/acquiring/releasefacts"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// ProbedOnce remembers what probe measured of each file, which settling, judging and screening one unit all ask.
func ProbedOnce(probe func(context.Context, string) (mediatool.Measured, bool)) func(context.Context, string) (mediatool.Measured, bool) {
	if probe == nil {
		return nil
	}
	type answer struct {
		measured mediatool.Measured
		ok       bool
	}
	known := map[string]answer{}
	return func(ctx context.Context, absolutePath string) (mediatool.Measured, bool) {
		found, asked := known[absolutePath]
		if !asked {
			found.measured, found.ok = probe(ctx, absolutePath)
			known[absolutePath] = found
		}
		return found.measured, found.ok
	}
}

// NameFactsOf is what a file not yet in the library can say in its own name; empty without a probe or for a file it cannot read.
func NameFactsOf(ctx context.Context, probe func(context.Context, string) (mediatool.Measured, bool), absolutePath string) library.NameFacts {
	if probe == nil {
		return library.NameFacts{}
	}
	measured, ok := probe(ctx, absolutePath)
	if !ok {
		return library.NameFacts{}
	}
	return releasefacts.NameFactsOf(measured)
}
