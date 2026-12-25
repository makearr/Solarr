package federation_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/service/federation"
)

// A key being fetched is told apart from one nobody has, until the last asker is done.
func TestFetching(t *testing.T) {
	service := federation.New(federation.Config{})
	asking := func() bool {
		_, found, fetching := service.Answer(t.Context(), "kind", "id")
		return !found && fetching
	}
	first, second := service.Fetching("kind", "id"), service.Fetching("kind", "id")
	first()
	first()
	if !asking() {
		t.Fatal("still being fetched by the second")
	}
	second()
	if asking() {
		t.Error("nobody is fetching it any more")
	}
}
