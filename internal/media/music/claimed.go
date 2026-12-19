package music

import (
	"strings"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/parse"
)

// attributeClaimFromReleaseName parses a folder name (ADR-18) into library's shape; fields with no music equivalent stay zero so Intern stores NULL.
func attributeClaimFromReleaseName(releaseName string) library.AttributeClaim {
	attributes := parse.Parse(releaseName).Attributes
	return library.AttributeClaim{
		AudioCodec:    attributes.Format,
		Lossless:      attributes.Lossless,
		Container:     attributes.Container,
		Source:        attributes.Source,
		BitDepth:      attributes.BitDepth,
		SampleRate:    attributes.SampleRate,
		EditionTokens: editionTokens(attributes.Edition),
		ReleaseGroup:  attributes.ReleaseGroup,
		ProperRepack:  attributes.ProperRepack,
		BitrateKbps:   attributes.BitrateKbps,
		BitrateMode:   attributes.BitrateMode,
		VBRPreset:     attributes.VBRPreset,
	}
}

// editionTokens splits Parse's space-joined Edition into tokens; empty yields nil so Intern reads it as not stated, not "[]".
func editionTokens(edition string) []string {
	if edition == "" {
		return nil
	}
	return strings.Fields(edition)
}
