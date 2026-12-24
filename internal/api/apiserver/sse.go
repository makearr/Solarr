package apiserver

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/events"
)

// FlushInterval is how often buffered changes are sent (architecture section 13.4).
const FlushInterval = 250 * time.Millisecond

// keepAliveInterval stops a proxy closing an idle stream.
const keepAliveInterval = 20 * time.Second

// SSE event names. "update" carries changes; "resync" says the client must
// refetch because events were lost.
const (
	sseUpdate = "update"
	sseResync = "resync"
)

// StreamEvents streams changes to one client (ADR-27).
func (s *Server) StreamEvents(w http.ResponseWriter, r *http.Request, params gen.StreamEventsParams) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if s.events == nil {
		s.unavailable(w, "the event stream is not running")
		return
	}

	topics, err := topicsFrom(params.Topics)
	if err != nil {
		s.badRequest(w, err.Error())
		return
	}

	// A ResponseController, not a type assertion on http.Flusher: middleware
	// wrapping the writer hides the optional interfaces, and the controller unwraps.
	controller := http.NewResponseController(w)

	// The server's WriteTimeout would otherwise kill every stream after a minute, which presents
	// as a client that mysteriously reconnects on a timer.
	if err := controller.SetWriteDeadline(time.Time{}); err != nil {
		s.logger.Debug("could not clear the write deadline for a stream", slog.Any("error", err))
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	// Nginx buffers proxied responses by default, which holds a stream until it
	// has enough bytes -- meaning nothing arrives until something else does.
	w.Header().Set("X-Accel-Buffering", "no")

	// Subscribed before the 200 is committed: a client that acts the moment the stream opens must not miss what its
	// action publishes in the window before the subscription would otherwise exist.
	subscription := s.events.Subscribe(topics, 0)
	defer subscription.Close()

	// The first flush commits the 200 and proves the connection can stream.
	if err := controller.Flush(); err != nil {
		w.Header().Del("Content-Type")
		w.Header().Del("X-Accel-Buffering")
		writeProblem(w, s.logger, http.StatusInternalServerError, TypeInternal,
			"Internal error", "streaming is not supported on this connection")
		return
	}

	stream := &eventStream{
		writer:     w,
		controller: controller,
		clock:      s.wall,
		logger:     s.logger,
		access:     access,
		visible:    visibleCategorySet(access),
		allowAll:   allowsSystemEvents(access),
		closing:    s.streams.Done(),
	}
	// A stream outlives the request that opened it, so who may watch is asked again as it runs.
	stream.reauthorize = func() bool {
		who, err := s.identify(r)
		if err != nil {
			return false
		}
		current := authz.ForUser(s.auth.Settings.Snapshot(), who.user).WithKey(who.keyID, who.purpose)
		stream.access, stream.visible, stream.allowAll = current, visibleCategorySet(current), allowsSystemEvents(current)
		return true
	}

	// Replay anything missed since the client's last id, before live events, so
	// ordering holds across a reconnect.
	replayedThrough, ok := stream.replay(s.events, r.Header.Get("Last-Event-ID"), subscription.Topics())
	if !ok {
		return
	}
	ticker := s.newFlushTicker()
	defer ticker.Stop()
	stream.run(r, subscription, ticker.C(), replayedThrough)
}

// eventStream is one connection's state.
type eventStream struct {
	writer     http.ResponseWriter
	controller *http.ResponseController
	clock      clock.Clock
	logger     *slog.Logger
	access     authz.Access
	visible    map[int64]bool
	allowAll   bool
	closing    <-chan struct{}

	// reauthorize re-resolves the caller's access; false ends the stream (account gone, session ended).
	reauthorize func() bool
}

// run buffers events and flushes them on a tick.
func (e *eventStream) run(r *http.Request, subscription *events.Subscription, tick <-chan time.Time, replayedThrough uint64) {
	// Coalescing buffer: one entry per entity, holding the latest state. A
	// hundred updates to one job in a tick become one message.
	pending := make(map[string]events.Event)
	keepAlive := e.clock.NewTicker(keepAliveInterval)
	defer keepAlive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return

		case <-e.closing:
			return

		case event, open := <-subscription.Events():
			if !open {
				return
			}
			// Subscribed before replay, so nothing falls between them; the overlap was already in the replay frame.
			if event.ID <= replayedThrough {
				continue
			}
			e.collect(pending, event)

		case <-tick:
			// Take everything already queued before flushing.
			e.drain(subscription, pending, replayedThrough)

			if subscription.Missed() {
				// Events were dropped for this connection. Telling the client
				// to refetch is honest; showing it stale data silently is not.
				if !e.send(sseResync, 0, map[string]string{
					"reason": "events were dropped; refetch to resynchronise",
				}) {
					return
				}
			}
			if len(pending) == 0 {
				continue
			}
			if !e.flush(pending) {
				return
			}
			clear(pending)

		case <-keepAlive.C():
			if e.reauthorize != nil && !e.reauthorize() {
				return
			}
			if !e.comment("keep-alive") {
				return
			}
		}
	}
}

// maySee applies category access. An event with no category is system-wide and
// follows role rather than category grants.
func (e *eventStream) maySee(event events.Event) bool {
	if event.CategoryID == 0 {
		return e.allowAll
	}
	return e.visible[event.CategoryID]
}

func (e *eventStream) flush(pending map[string]events.Event) bool {
	batch := make([]events.Event, 0, len(pending))
	var highest uint64
	for _, event := range pending {
		batch = append(batch, event)
		if event.ID > highest {
			highest = event.ID
		}
	}
	slices.SortFunc(batch, func(a, b events.Event) int { return cmp.Compare(a.ID, b.ID) })
	return e.send(sseUpdate, highest, map[string]any{"events": batch})
}

// replay re-sends what a reconnecting client missed, or tells it to refetch.
func (e *eventStream) replay(bus *events.Bus, lastEventID string, topics map[events.Topic]bool) (uint64, bool) {
	if lastEventID == "" {
		return 0, true
	}
	since, err := strconv.ParseUint(strings.TrimSpace(lastEventID), 10, 64)
	if err != nil {
		// A client that sends nonsense gets a resync rather than an argument.
		return 0, e.send(sseResync, 0, map[string]string{"reason": "unreadable Last-Event-ID"})
	}

	missed, complete := bus.Since(since, topics)
	if !complete {
		// The gap is older than the replay buffer. A partial history would turn
		// a lossy channel into a source of truth it was never meant to be.
		// The client refetches everything, so no live event is a duplicate of a replayed one.
		return 0, e.send(sseResync, 0, map[string]string{
			"reason": "too far behind to replay; refetch to resynchronise",
		})
	}

	visible := make([]events.Event, 0, len(missed))
	replayedThrough := since
	for _, event := range missed {
		if event.ID > replayedThrough {
			replayedThrough = event.ID
		}
		if e.maySee(event) {
			visible = append(visible, event)
		}
	}
	if len(visible) == 0 {
		return replayedThrough, true
	}
	return replayedThrough, e.send(sseUpdate, visible[len(visible)-1].ID, map[string]any{"events": visible})
}

func (e *eventStream) send(name string, id uint64, payload any) bool {
	body, err := json.Marshal(payload)
	if err != nil {
		e.logger.Warn("could not encode an event", slog.Any("error", err))
		return true
	}

	var frame strings.Builder
	if id > 0 {
		fmt.Fprintf(&frame, "id: %d\n", id)
	}
	fmt.Fprintf(&frame, "event: %s\ndata: %s\n\n", name, body)

	if _, err := io.WriteString(e.writer, frame.String()); err != nil {
		// The client went away mid-write. Ordinary, and not worth a log line
		// above debug.
		e.logger.Debug("event stream closed by the client", slog.Any("error", err))
		return false
	}
	if err := e.controller.Flush(); err != nil {
		return false
	}
	return true
}

func (e *eventStream) comment(text string) bool {
	if _, err := fmt.Fprintf(e.writer, ": %s\n\n", text); err != nil {
		return false
	}
	return e.controller.Flush() == nil
}

// parseTopics validates the requested topics.
func topicsFrom(requested *[]gen.EventTopic) ([]events.Topic, error) {
	if requested == nil || len(*requested) == 0 {
		return nil, nil
	}

	topics := make([]events.Topic, 0, len(*requested))
	for _, name := range *requested {
		topic := events.Topic(strings.TrimSpace(string(name)))
		if !topic.Valid() {
			return nil, fmt.Errorf("unknown topic %q", string(name))
		}
		topics = append(topics, topic)
	}
	return topics, nil
}

func visibleCategorySet(access authz.Access) map[int64]bool {
	ids := access.VisibleCategoryIDs(settings.PermissionRead)
	visible := make(map[int64]bool, len(ids))
	for _, id := range ids {
		visible[id] = true
	}
	return visible
}

// allowsSystemEvents decides who sees events belonging to no category, on the
// same reasoning as job listings: it is a question about roles.
func allowsSystemEvents(access authz.Access) bool {
	role := access.Role()
	return access.IsSystem() || role == settings.RoleAdmin || role == settings.RoleUser
}

// collect adds an event to the coalescing buffer, dropping what this connection may not see
// (ADR-27).
func (e *eventStream) collect(pending map[string]events.Event, event events.Event) {
	if !e.maySee(event) {
		return
	}
	pending[event.Topic.String()+"|"+event.Entity] = event
}

// drain takes every event already queued, without waiting for more.
func (e *eventStream) drain(subscription *events.Subscription, pending map[string]events.Event, replayedThrough uint64) {
	for {
		select {
		case event, open := <-subscription.Events():
			if !open {
				return
			}
			if event.ID <= replayedThrough {
				continue
			}
			e.collect(pending, event)
		default:
			return
		}
	}
}
