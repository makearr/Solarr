package apiserver

import (
	"net/http"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
)

// requestBodyTimeout is how long a caller may take to send a body; none is larger than a few MiB.
const requestBodyTimeout = time.Minute

// boundBody gives a request's body a time limit, so a caller that never finishes sending does not hold a connection for
// good. The server's own ReadTimeout would also end every live stream and film.
func (s *Server) boundBody(timeout time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Body != nil && r.Body != http.NoBody {
				// The server lifts it once the body is read. A writer without deadlines (a test's recorder) has no limit.
				_ = http.NewResponseController(w).SetReadDeadline(clock.NewSystem().Now().Add(timeout))
			}
			next.ServeHTTP(w, r)
		})
	}
}
