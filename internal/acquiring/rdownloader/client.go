// Package rdownloader is the REST client of rDownloader behind download.UsenetClient and download.TorrentClient
// (ADR-46). One server does both protocols, so it is offered as two kinds; a download's reference is its package id.
package rdownloader

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/platform/httpx"
)

// maxResponseBytes bounds what one call can make this process read.
const maxResponseBytes = 32 << 20

// ErrBadToken is rDownloader refusing the API token.
var ErrBadToken = errors.New("rdownloader: the API token was refused, or lacks a permission this needs")

// Client is a thin REST client over one connection.
type Client struct {
	http   *httpx.Client
	apiURL string
	token  string
}

// NewClient builds one over an already-configured httpx.Client.
func NewClient(client *httpx.Client, baseURL, token string) Client {
	return Client{http: client, apiURL: strings.TrimRight(baseURL, "/") + "/api/v1", token: strings.TrimSpace(token)}
}

// call sends one request and reads the answer into out, which may be nil.
func (c Client) call(ctx context.Context, method, path string, payload, out any) error {
	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		body = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, c.apiURL+path, body)
	if err != nil {
		return err
	}
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	request.Header.Set("Authorization", "Bearer "+c.token)
	response, err := c.http.Do(ctx, request)
	var refused *httpx.StatusError
	if errors.As(err, &refused) && (refused.Status == http.StatusUnauthorized || refused.Status == http.StatusForbidden) {
		return ErrBadToken
	}
	if err != nil {
		return fmt.Errorf("rdownloader: %s %s: %w", method, path, err)
	}
	defer func() { _ = response.Body.Close() }()
	if out == nil {
		return nil
	}
	raw, err := httpx.ReadLimited(response.Body, maxResponseBytes)
	if err != nil {
		return fmt.Errorf("rdownloader: %s: %w", path, err)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("rdownloader: %s: unreadable answer: %w", path, err)
	}
	return nil
}

// notFound says the thing asked for is no longer there.
func notFound(err error) bool {
	var refused *httpx.StatusError
	return errors.As(err, &refused) && refused.Status == http.StatusNotFound
}

// amount is a 64-bit figure, which rDownloader sends as a string; a number and null are taken too.
type amount int64

// UnmarshalJSON implements json.Unmarshaler.
func (a *amount) UnmarshalJSON(raw []byte) error {
	text := strings.Trim(string(raw), `"`)
	if text == "null" || text == "" {
		*a = 0
		return nil
	}
	value, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return fmt.Errorf("not a whole number: %s", raw)
	}
	*a = amount(value)
	return nil
}

type pack struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	CategoryID  string `json:"category_id"`
	State       string `json:"state"`
	Destination string `json:"destination"`
}

type file struct {
	ID        string `json:"id"`
	PackageID string `json:"package_id"`
	State     string `json:"state"`
	Total     amount `json:"total_bytes"`
	Done      amount `json:"committed_bytes"`
	LastError *struct {
		Message string `json:"message"`
	} `json:"last_error"`
}

type past struct {
	PackageID   string `json:"package_id"`
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Category    string `json:"category"`
	Outcome     string `json:"outcome"`
	Destination string `json:"destination"`
	TotalBytes  amount `json:"total_bytes"`
	ErrorCode   string `json:"error_code"`
}

type category struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
