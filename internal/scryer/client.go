// Package scryer is a minimal GraphQL client for the Scryer media manager.
//
// Scryer exposes a single GraphQL endpoint at <base>/graphql and
// authenticates API keys with "Authorization: Bearer <key>". The SDK's
// httpclient sends X-Api-Key instead, which Scryer rejects, so this package
// carries its own small client.
package scryer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	defaultTimeout = 60 * time.Second
	maxBodyBytes   = 8 << 20
)

var defaultHTTPClient = &http.Client{Timeout: defaultTimeout}

// Client talks to one Scryer instance.
type Client struct {
	endpoint string
	apiKey   string
	hc       *http.Client
}

// New returns a client for baseURL. hc may be nil.
func New(baseURL, apiKey string, hc *http.Client) *Client {
	if hc == nil {
		hc = defaultHTTPClient
	}
	return &Client{endpoint: Endpoint(baseURL), apiKey: strings.TrimSpace(apiKey), hc: hc}
}

// Endpoint normalizes what an admin types as the Scryer URL into the GraphQL
// endpoint: a missing scheme becomes https, and a trailing slash or /graphql
// is tolerated.
func Endpoint(baseURL string) string {
	u := strings.TrimSpace(baseURL)
	if u == "" {
		return ""
	}
	if !strings.Contains(u, "://") {
		u = "https://" + u
	}
	u = strings.TrimRight(u, "/")
	u = strings.TrimSuffix(u, "/graphql")
	return u + "/graphql"
}

// GraphQLError is one entry of a GraphQL "errors" array.
type GraphQLError struct {
	Message    string `json:"message"`
	Extensions struct {
		Code string `json:"code"`
	} `json:"extensions"`
}

// Error is returned when Scryer answers with a non-2xx status or a GraphQL
// error list.
type Error struct {
	StatusCode int
	Errors     []GraphQLError
	Raw        string
}

func (e *Error) Error() string {
	var msgs []string
	for _, ge := range e.Errors {
		m := ge.Message
		if ge.Extensions.Code != "" {
			m += " (" + ge.Extensions.Code + ")"
		}
		msgs = append(msgs, m)
	}
	if len(msgs) == 0 && e.Raw != "" {
		msgs = append(msgs, e.Raw)
	}
	if e.StatusCode != 0 && e.StatusCode != http.StatusOK {
		return fmt.Sprintf("scryer: HTTP %d: %s", e.StatusCode, strings.Join(msgs, "; "))
	}
	return "scryer: " + strings.Join(msgs, "; ")
}

// HasCode reports whether any GraphQL error carries the given extension code.
func (e *Error) HasCode(code string) bool {
	for _, ge := range e.Errors {
		if ge.Extensions.Code == code {
			return true
		}
	}
	return false
}

// IsAuthError reports whether err means the API key was refused.
func IsAuthError(err error) bool {
	var se *Error
	if !errors.As(err, &se) {
		return false
	}
	return se.StatusCode == http.StatusUnauthorized || se.StatusCode == http.StatusForbidden ||
		se.HasCode("AUTHENTICATION_REQUIRED") || se.HasCode("FORBIDDEN")
}

// Do runs one GraphQL operation and decodes its "data" object into out.
func (c *Client) Do(ctx context.Context, query string, vars map[string]any, out any) error {
	if c.endpoint == "" {
		return errors.New("scryer: no base URL configured")
	}
	payload, err := json.Marshal(map[string]any{"query": query, "variables": vars})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return fmt.Errorf("scryer: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return fmt.Errorf("scryer: reading response: %w", err)
	}

	var env struct {
		Data   json.RawMessage `json:"data"`
		Errors []GraphQLError  `json:"errors"`
	}
	decodeErr := json.Unmarshal(raw, &env)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		e := &Error{StatusCode: resp.StatusCode}
		if decodeErr == nil {
			e.Errors = env.Errors
		}
		if len(e.Errors) == 0 {
			e.Raw = snippet(raw)
		}
		return e
	}
	if decodeErr != nil {
		// A 200 that is not JSON is typically a login wall or reverse proxy page.
		return &Error{StatusCode: resp.StatusCode, Raw: "response is not GraphQL JSON: " + snippet(raw)}
	}
	if len(env.Errors) > 0 {
		return &Error{StatusCode: resp.StatusCode, Errors: env.Errors}
	}
	if out == nil || len(env.Data) == 0 || string(env.Data) == "null" {
		return nil
	}
	return json.Unmarshal(env.Data, out)
}

func snippet(raw []byte) string {
	s := strings.TrimSpace(string(raw))
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}
