package apiserver

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/platform/instancelink"
	"github.com/makearr/Solarr/internal/platform/secrets"
)

// GetFederationHello says who answers and what it speaks.
func (s *Server) GetFederationHello(w http.ResponseWriter, r *http.Request) {
	view := s.instanceView()
	hello := gen.FederationHello{
		Id: view.Id, Name: view.Name, Version: view.Version, Protocol: nodes.Protocol,
		Time: s.wall.Now().UTC(), AcceptChanges: s.auth.Settings.Snapshot().AcceptChanges(),
	}
	// A worker node asks too; only a paired instance is told where this one calls from.
	if s.federation != nil && s.pairedCall(r) {
		self, canDownload := s.federation.Self(r.Context())
		hello.PublicIp, hello.MetadataProviders, hello.CanDownload = &self.IP, &self.Providers, &canDownload
	}
	writeJSON(w, s.logger, http.StatusOK, hello)
}

// OfferFederationPairing stores another instance's request to pair, or says where one already made stands. Only a key
// can ask: it is what later calls of that instance are known by.
func (s *Server) OfferFederationPairing(w http.ResponseWriter, r *http.Request) {
	federation, ok := s.federationOr(w)
	if !ok {
		return
	}
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if access.KeyID() == 0 {
		s.badRequest(w, "an API key is required")
		return
	}
	var body gen.FederationOffer
	if !s.decodeBody(w, r, maxPeerBody, &body, "expected instance and key") {
		return
	}
	offer := instancelink.OfferedPairing{
		InstanceID: strings.TrimSpace(body.Instance.Id), Name: strings.TrimSpace(body.Instance.Name),
		URL: strings.TrimSpace(body.Instance.Url), Key: secrets.Secret(body.Key),
	}
	if offer.InstanceID == "" || len(offer.InstanceID) > maxInstanceName || body.Key == "" || len([]rune(offer.Name)) > maxInstanceName {
		s.badRequest(w, "instance id, name and key are required")
		return
	}
	accepted, err := federation.Offer(r.Context(), offer, access.KeyID())
	if err != nil {
		s.peerError(w, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, map[string]bool{"accepted": accepted})
}

// AcceptFederationPairing is the other side saying its administrator approved.
func (s *Server) AcceptFederationPairing(w http.ResponseWriter, r *http.Request) {
	federation, ok := s.federationOr(w)
	if !ok {
		return
	}
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if err := federation.Accepted(r.Context(), r.Header.Get(instancelink.HeaderInstance), access.KeyID()); err != nil {
		s.peerError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// PollFederationLink hands a paired instance that cannot be connected to the calls waiting for it.
func (s *Server) PollFederationLink(w http.ResponseWriter, r *http.Request) {
	peer, ok := s.pairedAccess(w, r)
	if !ok {
		return
	}
	s.clearWriteDeadline(w)
	calls, err := s.federation.Link(peer.ID).Poll(r.Context())
	if err != nil {
		if errors.Is(err, instancelink.ErrLinkBusy) {
			writeProblem(w, s.logger, http.StatusTooManyRequests, TypePeerBusy, "Too Many Requests", "too many polls are open")
		}
		return
	}
	requests := make([]gen.FederationLinkRequest, 0, len(calls))
	for _, call := range calls {
		one := gen.FederationLinkRequest{Id: call.ID, Method: call.Method, Path: call.Path, Headers: call.Header}
		if len(call.Body) > 0 {
			one.Body = &call.Body
		}
		requests = append(requests, one)
	}
	writeJSON(w, s.logger, http.StatusOK, map[string]any{"requests": requests})
}

// AnswerFederationLink passes the answer to a fetched call on to whoever waits for it, without holding it.
func (s *Server) AnswerFederationLink(w http.ResponseWriter, r *http.Request, id string, params gen.AnswerFederationLinkParams) {
	peer, ok := s.pairedAccess(w, r)
	if !ok {
		return
	}
	// A large file arrives at the speed it is read, so neither side of this call has the usual limits.
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Time{})
	s.clearWriteDeadline(w)
	header := http.Header{}
	if params.XSolarrAnswerHeaders != nil {
		header = instancelink.DecodeHeader(*params.XSolarrAnswerHeaders)
	}
	if params.Status < 100 || params.Status > 599 {
		s.badRequest(w, "status is an HTTP status")
		return
	}
	if err := s.federation.Link(peer.ID).Answer(r.Context(), id, params.Status, header, r.Body); err != nil {
		writeProblem(w, s.logger, http.StatusGone, TypeLinkGone, "Gone", "nothing waits for this answer")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
