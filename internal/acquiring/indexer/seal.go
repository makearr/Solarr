package indexer

import (
	"cmp"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
)

// The placeholders stand for an indexer's credential in a stored download link: the whole of it, or one of its parts.
const (
	keyPlaceholder  = "solarr-indexer-key"
	userPlaceholder = "solarr-indexer-user"
	partPlaceholder = "solarr-indexer-secret"
	// settingPlaceholder is followed by the name of a site's setting and settingEnd, so no name is the start of another.
	settingPlaceholder = "solarr-indexer-setting-"
	settingEnd         = "-end"
	// escapedSuffix marks a credential that stood query-escaped in the link.
	escapedSuffix = "-escaped"
)

// minSealedKeyLength keeps a short key from mangling unrelated text in a link.
const minSealedKeyLength = 8

// sealedPart is one text of a credential and what stands for it.
type sealedPart struct{ secret, placeholder string }

// sealedParts are the texts of a credential a link can hold, longest first: a key, the halves of "user:secret", or the
// settings of a site kept as JSON.
func sealedParts(credentials string) []sealedPart {
	var settings map[string]string
	var parts []sealedPart
	if json.Unmarshal([]byte(credentials), &settings) == nil {
		for name, value := range settings {
			parts = append(parts, sealedPart{value, settingPlaceholder + name + settingEnd})
		}
	} else {
		parts = append(parts, sealedPart{credentials, keyPlaceholder})
		if user, secret, two := strings.Cut(credentials, ":"); two {
			parts = append(parts, sealedPart{user, userPlaceholder}, sealedPart{secret, partPlaceholder})
		}
	}
	parts = slices.DeleteFunc(parts, func(part sealedPart) bool { return len(part.secret) < minSealedKeyLength })
	slices.SortFunc(parts, func(a, b sealedPart) int {
		return cmp.Or(cmp.Compare(len(b.secret), len(a.secret)), cmp.Compare(a.placeholder, b.placeholder))
	})
	return parts
}

// SealLink swaps the indexer's credential in a download link for a placeholder, so none is stored (Invariant 40).
func SealLink(link, credentials string) string {
	for _, part := range sealedParts(credentials) {
		if escaped := url.QueryEscape(part.secret); escaped != part.secret {
			link = strings.ReplaceAll(link, escaped, part.placeholder+escapedSuffix)
		}
		link = strings.ReplaceAll(link, part.secret, part.placeholder)
	}
	return link
}

// UnsealLink puts the indexer's credential back into a link SealLink made; any other link is returned as it is.
func UnsealLink(link, credentials string) string {
	for _, part := range sealedParts(credentials) {
		link = strings.ReplaceAll(link, part.placeholder+escapedSuffix, url.QueryEscape(part.secret))
		link = strings.ReplaceAll(link, part.placeholder, part.secret)
	}
	return link
}
