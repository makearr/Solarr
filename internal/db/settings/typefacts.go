package settings

import "sync/atomic"

// TypeFacts is what a media type declares about itself that settings decides by.
type TypeFacts struct {
	// TargetFamily is the group of types whose targets this one shares; empty is a family of its own.
	TargetFamily string
	// VideoKinds are the library kinds made of video works.
	VideoKinds []string
	// PageArchives says the files are archives of page images (CBZ), so only such targets fit them.
	PageArchives bool
	// TargetLabel tags the shipped target a new library starts with, empty for PreferredTargetLabel.
	TargetLabel string
	// KindTargetLabels are the library kinds that start with another one.
	KindTargetLabels map[string]string
	// MetadataSources is the provider order a library starts with, the ids-carrying ones first.
	MetadataSources []string
	// KindMetadataSources are the library kinds that start with another order.
	KindMetadataSources map[string][]string
	// Providers are the metadata providers that take a place in a library's order, ExtraProviders those serving it beside that.
	Providers, ExtraProviders []string
	// NoStartingLanguages says a new library prefers no language until a person sets one.
	NoStartingLanguages bool
	// TakesSpokenRecordings says audiobooks and audio dramas belong here.
	TakesSpokenRecordings bool
}

var typeFacts atomic.Pointer[map[string]TypeFacts]

// SetTypeFacts registers what each media type declares; the media registry calls it at start-up.
func SetTypeFacts(facts map[string]TypeFacts) { typeFacts.Store(&facts) }

func factsOf(mediaType string) TypeFacts {
	if held := typeFacts.Load(); held != nil {
		return (*held)[mediaType]
	}
	return TypeFacts{}
}

// PageArchives says a media type's files are archives of page images.
func PageArchives(mediaType string) bool { return factsOf(mediaType).PageArchives }

// NoStartingLanguages says a new library of the type prefers no language.
func NoStartingLanguages(mediaType string) bool { return factsOf(mediaType).NoStartingLanguages }

// SpokenRecordingType is the media type spoken recordings belong in, when one is registered.
func SpokenRecordingType() (string, bool) {
	held := typeFacts.Load()
	if held == nil {
		return "", false
	}
	for mediaType, facts := range *held {
		if facts.TakesSpokenRecordings {
			return mediaType, true
		}
	}
	return "", false
}
