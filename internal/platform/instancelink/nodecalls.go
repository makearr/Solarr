package instancelink

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/makearr/Solarr/internal/api/apiclient/gen"
	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

var (
	// ErrConflict is work or a registration that is no longer this caller's.
	ErrConflict = errors.New("instancelink: no longer yours")
	// ErrNotYet is an instance that has started again and has not asked for this work yet.
	ErrNotYet = errors.New("instancelink: not asked for yet")
)

const (
	// callTimeout outlasts the longest poll an instance holds open.
	callTimeout = 90 * time.Second
	// fileTimeout bounds one file, which may be a film over a slow line.
	fileTimeout = 24 * time.Hour
)

// Node is a worker node's line to one instance.
type Node struct {
	calls, files *Client
}

// NewNode builds it; the Timeout of the config is not used.
func NewNode(config Config) (*Node, error) {
	config.Timeout = callTimeout
	calls, err := New(config)
	if err != nil {
		return nil, err
	}
	config.Timeout = fileTimeout
	files, err := New(config)
	if err != nil {
		return nil, err
	}
	return &Node{calls: calls, files: files}, nil
}

// Refused says the instance turned a call down for good; asking again cannot help.
func Refused(err error) bool {
	var status *httpx.StatusError
	return errors.As(err, &status) && status.Class == httpx.ClassTerminal
}

// nodeError names what a node does something about.
func nodeError(what string, err error) error {
	var status *httpx.StatusError
	if errors.As(err, &status) {
		switch status.Status {
		case http.StatusConflict:
			return fmt.Errorf("instancelink: %s: %w: %w", what, ErrConflict, err)
		case http.StatusServiceUnavailable:
			return fmt.Errorf("instancelink: %s: %w: %w", what, ErrNotYet, err)
		}
	}
	return fmt.Errorf("instancelink: %s: %w", what, classify(err))
}

func wanted(what string, got, want int) error {
	if got != want {
		return fmt.Errorf("instancelink: %s: %w: status %d", what, ErrAnswer, got)
	}
	return nil
}

// Register tells the instance about this node; ErrConflict is another protocol version.
func (n *Node) Register(ctx context.Context, body gen.NodeRegistration) (gen.NodeRegistered, error) {
	answer, err := n.calls.api.RegisterNodeWithResponse(ctx, body)
	if err != nil {
		return gen.NodeRegistered{}, nodeError("register", err)
	}
	if answer.JSON200 == nil {
		return gen.NodeRegistered{}, fmt.Errorf("instancelink: register: %w: status %d", ErrAnswer, answer.StatusCode())
	}
	return *answer.JSON200, nil
}

// Roots lists the root folders with files to know them by.
func (n *Node) Roots(ctx context.Context) ([]gen.NodeRoot, error) {
	answer, err := n.calls.api.ListNodeRootsWithResponse(ctx)
	if err != nil {
		return nil, nodeError("roots", err)
	}
	if answer.JSON200 == nil {
		return nil, fmt.Errorf("instancelink: roots: %w: status %d", ErrAnswer, answer.StatusCode())
	}
	return *answer.JSON200, nil
}

// ReportPaths says where the folders were found.
func (n *Node) ReportPaths(ctx context.Context, body gen.NodeFindings) error {
	answer, err := n.calls.api.ReportNodePathsWithResponse(ctx, body)
	if err != nil {
		return nodeError("paths", err)
	}
	return wanted("paths", answer.StatusCode(), http.StatusNoContent)
}

// Poll asks for work; ErrConflict is an instance that wants a registration first.
func (n *Node) Poll(ctx context.Context, body gen.NodePoll) (gen.NodeOrders, error) {
	answer, err := n.calls.api.PollNodeWithResponse(ctx, body)
	if err != nil {
		return gen.NodeOrders{}, nodeError("poll", err)
	}
	if answer.JSON200 == nil {
		return gen.NodeOrders{}, fmt.Errorf("instancelink: poll: %w: status %d", ErrAnswer, answer.StatusCode())
	}
	return *answer.JSON200, nil
}

// Changes says which folders changed.
func (n *Node) Changes(ctx context.Context, body gen.NodeChanges) error {
	answer, err := n.calls.api.ReportNodeChangesWithResponse(ctx, body)
	if err != nil {
		return nodeError("changes", err)
	}
	return wanted("changes", answer.StatusCode(), http.StatusNoContent)
}

// Progress says how far an errand is.
func (n *Node) Progress(ctx context.Context, token string, done, total int64) error {
	answer, err := n.calls.api.ReportErrandProgressWithResponse(ctx, token, gen.NodeProgress{Done: done, Total: total})
	if err != nil {
		return nodeError("progress", err)
	}
	return wanted("progress", answer.StatusCode(), http.StatusNoContent)
}

// Part sends one piece of an errand; it returns once the instance applied it.
func (n *Node) Part(ctx context.Context, token string, body gen.NodePart) error {
	// Applying a piece can wait on lookups, as long as a file may take.
	answer, err := n.files.api.SendErrandPartWithResponse(ctx, token, body)
	if err != nil {
		return nodeError("part", err)
	}
	return wanted("part", answer.StatusCode(), http.StatusNoContent)
}

// Result ends an errand.
func (n *Node) Result(ctx context.Context, token string, body gen.NodeResult) error {
	answer, err := n.calls.api.SendErrandResultWithResponse(ctx, token, body)
	if err != nil {
		return nodeError("result", err)
	}
	return wanted("result", answer.StatusCode(), http.StatusNoContent)
}

// Incoming is a file of an errand as it arrives.
type Incoming struct {
	Body io.ReadCloser
	// Size is the whole file's; QuickHash may be empty.
	Size      int64
	QuickHash string
}

// Fetch opens a file of an errand from byte from on.
func (n *Node) Fetch(ctx context.Context, token, name string, from int64) (Incoming, error) {
	var editors []gen.RequestEditorFn
	if from > 0 {
		editors = append(editors, func(_ context.Context, request *http.Request) error {
			request.Header.Set("Range", "bytes="+strconv.FormatInt(from, 10)+"-")
			return nil
		})
	}
	// The body is the caller's to close.
	response, err := n.files.api.GetErrandFile(ctx, token, name, editors...)
	if err != nil {
		return Incoming{}, nodeError("fetch "+name, err)
	}
	want := http.StatusOK
	if from > 0 {
		want = http.StatusPartialContent
	}
	size, sizeErr := strconv.ParseInt(response.Header.Get("X-Solarr-Size"), 10, 64)
	if response.StatusCode != want || sizeErr != nil {
		_ = response.Body.Close()
		return Incoming{}, fmt.Errorf("instancelink: fetch %s: %w: status %d", name, ErrAnswer, response.StatusCode)
	}
	return Incoming{Body: response.Body, Size: size, QuickHash: response.Header.Get("X-Solarr-Quick-Hash")}, nil
}

// Send delivers a file an errand produced; ref is where an output belongs, zero for a picture.
func (n *Node) Send(ctx context.Context, token, name string, ref nodes.Ref, body io.Reader) error {
	params := &gen.PutErrandFileParams{}
	if ref.Rel != "" {
		params.RootFolderId, params.RelPath = &ref.Root, &ref.Rel
	}
	answer, err := n.files.api.PutErrandFileWithBodyWithResponse(ctx, token, name, params, "application/octet-stream", body)
	if err != nil {
		return nodeError("send "+name, err)
	}
	return wanted("send "+name, answer.StatusCode(), http.StatusNoContent)
}
