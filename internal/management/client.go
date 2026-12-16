// Package management implements the versioned Echo resource API transport.
package management

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/containeroo/echo/pkg/urlpolicy"
)

const (
	// maxResponseBytes bounds API inventory and individual response reads.
	maxResponseBytes = 32 * 1024 * 1024
	// maxRequestBytes bounds an individual resource request.
	maxRequestBytes = 2 * 1024 * 1024
)

// Client sends management requests to one Echo instance, independently of ping credentials.
type Client struct {
	// base is the normalized deployment URL, including any route prefix.
	base string
	// token is the management bearer credential.
	token string
	// userAgent identifies the calling executable.
	userAgent string
	// http bounds requests and prevents redirects.
	http *http.Client
}

// HTTPError identifies a rejected management request without exposing response contents.
type HTTPError struct {
	// StatusCode is the server's HTTP response status.
	StatusCode int
}

// Error returns a credential-safe description of the response.
func (e *HTTPError) Error() string {
	return fmt.Sprintf("resource request rejected (HTTP %d)", e.StatusCode)
}

// IsNotFound reports whether the resource API returned HTTP 404.
func IsNotFound(err error) bool {
	var response *HTTPError
	return errors.As(err, &response) && response.StatusCode == http.StatusNotFound
}

// New validates the API endpoint and credential without sending a request.
func New(baseURL, token, userAgent string, timeout time.Duration, allowHTTP bool) (*Client, error) {
	base, err := deploymentURL(baseURL, allowHTTP)
	if err != nil {
		return nil, err
	}

	if !validToken(token) {
		return nil, errors.New("api-token requires an Echo management token")
	}

	if timeout <= 0 {
		return nil, errors.New("api-timeout must be positive")
	}

	return &Client{
		base:      base,
		token:     token,
		userAgent: userAgent,
		http: &http.Client{
			Timeout: timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

// Base returns the normalized deployment URL used to bind local state to an instance.
func (c *Client) Base() string { return c.base }

// deploymentURL rejects ambiguous paths and insecure remote transports by default.
func deploymentURL(raw string, allowHTTP bool) (string, error) {
	u, err := urlpolicy.ParseBase(raw)
	if err != nil {
		return "", errors.New("api-url requires a deployment URL without credentials, query or fragment")
	}

	if !urlpolicy.AllowedTransport(u, allowHTTP) {
		return "", errors.New("api-url requires HTTPS outside loopback unless insecure HTTP is explicitly enabled")
	}

	if !urlpolicy.ValidPath(u.Path) {
		return "", errors.New("api-url contains an invalid route prefix")
	}

	u.Path = strings.TrimSuffix(u.Path, "/")

	return u.String(), nil
}

// validToken checks the documented API bearer format without exposing the credential.
func validToken(token string) bool {
	if !strings.HasPrefix(token, "echo_") || len(token) != 48 {
		return false
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(token[5:])
	return err == nil && len(decoded) == 32
}

// Get reads one JSON resource or collection.
func (c *Client) Get(ctx context.Context, route string, out any) error {
	return c.request(ctx, http.MethodGet, route, nil, out)
}

// Create sends one non-retried creation request and decodes its returned identity.
func (c *Client) Create(ctx context.Context, route string, input, out any) error {
	return c.request(ctx, http.MethodPost, route, input, out)
}

// Update replaces a resource without retrying ambiguous mutations.
func (c *Client) Update(ctx context.Context, route string, input any) error {
	return c.request(ctx, http.MethodPut, route, input, nil)
}

// Delete removes an explicitly selected resource without replaying the request.
func (c *Client) Delete(ctx context.Context, route string) error {
	return c.request(ctx, http.MethodDelete, route, nil, nil)
}

// request sends bounded JSON requests and suppresses potentially sensitive transport diagnostics.
func (c *Client) request(ctx context.Context, method, route string, input, out any) error {
	var body []byte
	if input != nil {
		var err error

		body, err = json.Marshal(input)
		if err != nil || len(body) > maxRequestBytes {
			return errors.New("invalid or oversized resource request")
		}
	}

	req, err := http.NewRequestWithContext(ctx, method, c.base+"/api/v1"+route, bytes.NewReader(body))
	if err != nil {
		return errors.New("invalid resource request")
	}

	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.userAgent)

	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}

		return errors.New("resource request failed (network error or timeout)")
	}
	defer resp.Body.Close() // nolint:errcheck

	if !expectedStatus(method, resp.StatusCode) {
		return &HTTPError{StatusCode: resp.StatusCode}
	}
	return decodeResponse(resp.Body, out)
}

// expectedStatus accepts only documented success codes for each API operation.
func expectedStatus(method string, status int) bool {
	switch method {
	case http.MethodGet:
		return status == http.StatusOK
	case http.MethodPost:
		return status == http.StatusCreated
	case http.MethodPut:
		return status == http.StatusOK || status == http.StatusNoContent
	case http.MethodDelete:
		return status == http.StatusNoContent
	}
	return false
}

// decodeResponse reads a bounded response, including mutation acknowledgements.
func decodeResponse(body io.Reader, out any) error {
	data, err := io.ReadAll(io.LimitReader(body, maxResponseBytes+1))
	if err != nil || len(data) > maxResponseBytes {
		return errors.New("invalid or oversized resource response")
	}

	if out != nil && !validJSONResponse(data, out) {
		return errors.New("invalid JSON resource response")
	}

	return nil
}

// validJSONResponse decodes a non-null resource or collection response.
func validJSONResponse(data []byte, out any) bool {
	return !bytes.Equal(bytes.TrimSpace(data), []byte("null")) && json.Unmarshal(data, out) == nil
}
