package instancelink

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path"
	"strings"
	"sync"
)

// The part of the API a fetched call may reach: the federation protocol, never the link itself.
const (
	linkedPrefix = "/api/v1/federation/"
	linkPrefix   = "/api/v1/federation/link/"
)

// Linked says whether a call fetched over the reverse link may run here (guard G18).
func Linked(requestPath string) bool {
	target, _, _ := strings.Cut(requestPath, "?")
	// A path that is not already clean could say one thing to this check and another to the router.
	if target != path.Clean(target) || strings.ContainsAny(target, "%\\") {
		return false
	}
	return strings.HasPrefix(target, linkedPrefix) && !strings.HasPrefix(target+"/", linkPrefix)
}

// Run answers one fetched call with handler, as credentials names it, and sends the answer through send. The answer is
// piped, so a file passes through without being held.
func Run(ctx context.Context, handler http.Handler, credentials http.Header, call Request, send func(status int, header http.Header, body io.Reader) error) error {
	if !Linked(call.Path) {
		return send(http.StatusForbidden, http.Header{}, strings.NewReader(""))
	}
	request, err := http.NewRequestWithContext(ctx, call.Method, call.Path, emptyBody(call.Body))
	if err != nil {
		return send(http.StatusBadRequest, http.Header{}, strings.NewReader(""))
	}
	for name, values := range call.Header {
		if http.CanonicalHeaderKey(name) == "Range" || http.CanonicalHeaderKey(name) == "Content-Type" || http.CanonicalHeaderKey(name) == "If-Range" {
			request.Header[http.CanonicalHeaderKey(name)] = values
		}
	}
	for name, values := range credentials {
		request.Header[name] = values
	}
	request.RequestURI = call.Path
	request.RemoteAddr = "127.0.0.1:0"

	reader, writer := io.Pipe()
	answer := &pipedAnswer{header: http.Header{}, body: writer, started: make(chan struct{})}
	var running sync.WaitGroup
	running.Add(1)
	go func() {
		defer running.Done()
		defer func() {
			answer.WriteHeader(http.StatusOK)
			_ = writer.Close()
		}()
		handler.ServeHTTP(answer, request)
	}()
	<-answer.started
	err = send(answer.status, answer.sent, reader)
	// A sender that stopped early ends the handler's writes rather than leaving them waiting.
	_ = reader.CloseWithError(errors.New("instancelink: the answer was not taken"))
	running.Wait()
	return err
}

type pipedAnswer struct {
	header  http.Header
	sent    http.Header
	body    *io.PipeWriter
	once    sync.Once
	started chan struct{}
	status  int
}

func (a *pipedAnswer) Header() http.Header { return a.header }

func (a *pipedAnswer) WriteHeader(status int) {
	a.once.Do(func() {
		a.status = status
		a.sent = a.header.Clone()
		close(a.started)
	})
}

func (a *pipedAnswer) Write(data []byte) (int, error) {
	a.WriteHeader(http.StatusOK)
	return a.body.Write(data)
}

// EncodeHeader and DecodeHeader carry an answer's headers in one header of the call that delivers it.
func EncodeHeader(header http.Header) string {
	encoded, err := json.Marshal(header)
	if err != nil {
		return "{}"
	}
	return string(encoded)
}

// DecodeHeader is EncodeHeader's reverse; what is not readable carries no headers.
func DecodeHeader(encoded string) http.Header {
	header := http.Header{}
	_ = json.Unmarshal([]byte(encoded), &header)
	return header
}
