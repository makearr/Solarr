// Package instancelink is how one Solarr calls another: a worker node its instance, an instance its peers.
package instancelink

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/api/apiclient/gen"
	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
	"github.com/makearr/Solarr/internal/platform/secrets"
)

// ProviderPrefix namespaces the breaker and limiter buckets of other instances.
const ProviderPrefix = "solarr:"

var (
	// ErrIncompatible is another instance speaking a different wire version.
	ErrIncompatible = errors.New("instancelink: the other instance speaks another protocol version")
	// ErrRefused is the other side turning the key down.
	ErrRefused = errors.New("instancelink: the other instance refused the key")
	// ErrForbidden comes with ErrRefused for a 403: once paired it is one kind of data not shared, not the key.
	ErrForbidden = errors.New("instancelink: the other instance does not allow it")
	// ErrNoFile is a file the other instance no longer has or cannot read.
	ErrNoFile = errors.New("instancelink: the other instance cannot send the file")
	// ErrAnswer is any other answer than the expected one.
	ErrAnswer = errors.New("instancelink: unexpected answer")
)

// Config says whom to call and as whom.
type Config struct {
	// BaseURL is the other instance's address, its own sub-path included.
	BaseURL   string
	Key       secrets.Secret
	UserAgent string
	Clock     clock.Clock
	Limiter   *httpx.Limiter
	Breaker   *httpx.Breaker
	// Proxy is the global egress proxy; nil never proxies.
	Proxy httpx.LiveProxyPolicy
	// Transport carries the requests some other way than a connection to BaseURL; nil connects.
	Transport http.RoundTripper
	// Timeout bounds one call, its answer included; zero is httpx's.
	Timeout time.Duration
	// InstanceID says who calls, so instances that share a key are told apart.
	InstanceID string
}

// HeaderInstance carries the calling instance's id.
const HeaderInstance = "X-Solarr-Instance"

// Client calls one other instance.
type Client struct {
	api *gen.ClientWithResponses
}

// New builds a client. The configured host may be on the local network; no other destination is exempt.
func New(config Config) (*Client, error) {
	base, err := url.Parse(strings.TrimRight(config.BaseURL, "/"))
	if err != nil || base.Hostname() == "" || (base.Scheme != "http" && base.Scheme != "https") {
		return nil, fmt.Errorf("instancelink: %q is not an http or https address", config.BaseURL)
	}
	guard := httpx.NewGuard(nil, nil, []string{base.Hostname()})
	link := &doer{
		client: httpx.NewClient(config.Clock, guard, config.Limiter, config.Breaker, httpx.ClientConfig{
			Provider: ProviderPrefix + base.Host, UserAgent: config.UserAgent, Proxy: config.Proxy,
			Transport: config.Transport, Timeout: config.Timeout,
		}),
	}
	api, err := gen.NewClientWithResponses(base.String()+"/api/v1", gen.WithHTTPClient(link),
		gen.WithRequestEditorFn(func(_ context.Context, request *http.Request) error {
			request.Header.Set("X-Api-Key", config.Key.Reveal())
			if config.InstanceID != "" {
				request.Header.Set(HeaderInstance, config.InstanceID)
			}
			return nil
		}))
	if err != nil {
		return nil, fmt.Errorf("instancelink: %w", err)
	}
	return &Client{api: api}, nil
}

type doer struct{ client *httpx.Client }

func (d *doer) Do(request *http.Request) (*http.Response, error) {
	return d.client.Do(request.Context(), request)
}

// Hello asks who the other side is; another wire version is ErrIncompatible.
func (c *Client) Hello(ctx context.Context) (gen.FederationHello, error) {
	answer, err := c.api.GetFederationHelloWithResponse(ctx)
	if err != nil {
		return gen.FederationHello{}, fmt.Errorf("instancelink: hello: %w", classify(err))
	}
	if err := check(answer.StatusCode()); err != nil {
		return gen.FederationHello{}, fmt.Errorf("instancelink: hello: %w", err)
	}
	if answer.JSON200 == nil {
		return gen.FederationHello{}, fmt.Errorf("instancelink: hello: %w: not JSON", ErrAnswer)
	}
	hello := *answer.JSON200
	if hello.Protocol != nodes.Protocol {
		return hello, fmt.Errorf("%w: it speaks %d, this one %d", ErrIncompatible, hello.Protocol, nodes.Protocol)
	}
	return hello, nil
}

// classify names a refused key among httpx's status errors.
func classify(err error) error {
	var status *httpx.StatusError
	if errors.As(err, &status) {
		switch status.Status {
		case http.StatusUnauthorized:
			return fmt.Errorf("%w: %w", ErrRefused, err)
		case http.StatusForbidden:
			return fmt.Errorf("%w: %w: %w", ErrRefused, ErrForbidden, err)
		}
	}
	return err
}

func check(status int) error {
	switch status {
	case http.StatusOK:
		return nil
	case http.StatusUnauthorized:
		return fmt.Errorf("%w: status %d", ErrRefused, status)
	case http.StatusForbidden:
		return fmt.Errorf("%w: %w: status %d", ErrRefused, ErrForbidden, status)
	}
	return fmt.Errorf("%w: status %d", ErrAnswer, status)
}
