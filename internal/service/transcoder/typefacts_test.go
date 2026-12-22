package transcoder_test

import "github.com/makearr/Solarr/internal/db/settings"

// The tests stand in for the media registry, which registers these at start-up.
func init() {
	settings.SetTypeFacts(map[string]settings.TypeFacts{"comic": {TargetFamily: "book", PageArchives: true}, "book": {TargetFamily: "book"}})
}
