package metaresolve

import (
	"errors"

	"github.com/makearr/Solarr/internal/platform/httpx"
)

// Outage says a source's error is the source being down: not "no such record" (notFound) and not a refusal of this one
// request, which asking again cannot change and which must not hold back a refresh built from the other sources.
func Outage(err, notFound error) bool {
	if err == nil || (notFound != nil && errors.Is(err, notFound)) {
		return false
	}
	return httpx.IsOutage(err)
}
