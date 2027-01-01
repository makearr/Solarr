package comic

import (
	"strconv"
	"time"

	"github.com/makearr/Solarr/internal/media"
)

// SourceWait is how the libraries stand with comics.org: what waits for it and when it may be asked again.
type SourceWait struct {
	// Series counts the series folders whose files wait; Next is zero when nothing is held back.
	Series  int
	Next    time.Time
	Account bool
}

// HealthChecks implements media.Healthy: comics.org has no requests left, so lookups wait.
func (m Module) HealthChecks(libraries int) []media.HealthCheck {
	if libraries == 0 || m.Waiting == nil {
		return nil
	}
	wait := m.Waiting()
	if wait.Next.IsZero() {
		return nil
	}
	message := "comics.org allows 30 requests an hour without a login; a free account allows thousands a day."
	if wait.Account {
		message = "comics.org has no more requests for the account for now."
	}
	switch {
	case wait.Series == 1:
		message += " 1 series is waiting."
	case wait.Series > 1:
		message += " " + strconv.Itoa(wait.Series) + " series are waiting."
	}
	return []media.HealthCheck{{ID: "comic_gcd_waiting", Severity: media.HealthWarning, Message: message, Link: "/settings/metadata", Until: &wait.Next}}
}
