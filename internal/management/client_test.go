package management

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClient(t *testing.T) {
	t.Parallel()
	token := "echo_" + strings.Repeat("A", 43)

	t.Run("requires HTTPS and separates API credentials", func(t *testing.T) {
		t.Parallel()

		_, err := New("http://example.org", token, "test", time.Second, false)
		require.ErrorContains(t, err, "requires HTTPS")

		_, err = New("https://example.org", strings.Repeat("a", 32), "test", time.Second, false)
		require.ErrorContains(t, err, "management token")
	})

	t.Run("does not follow redirects or replay mutations", func(t *testing.T) {
		t.Parallel()
		var calls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			assert.Equal(t, "/prefix/api/v1/admin/groups", r.URL.Path)
			assert.Equal(t, "Bearer "+token, r.Header.Get("Authorization"))
			w.Header().Set("Location", "/unexpected")
			w.WriteHeader(http.StatusTemporaryRedirect)
		}))
		defer server.Close()

		api, err := New(server.URL+"/prefix", token, "test", time.Second, false)
		require.NoError(t, err)
		var result map[string]any
		require.ErrorContains(t, api.Create(context.Background(), "/admin/groups", map[string]string{"name": "Infrastructure"}, &result), "HTTP 307")
		assert.Equal(t, int32(1), calls.Load())
	})

	t.Run("does not disclose response bodies or replay server failures", func(t *testing.T) {
		t.Parallel()
		var calls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			calls.Add(1)
			http.Error(w, "private-response", http.StatusServiceUnavailable)
		}))
		defer server.Close()

		api, err := New(server.URL, token, "test", time.Second, false)
		require.NoError(t, err)

		err = api.Update(context.Background(), "/admin/groups/example", map[string]string{"name": "Infrastructure"})
		require.ErrorContains(t, err, "HTTP 503")
		assert.NotContains(t, err.Error(), "private-response")
		assert.Equal(t, int32(1), calls.Load())
	})
}

func TestDeploymentURL(t *testing.T) {
	t.Parallel()

	t.Run("retains deployment prefix without trailing slash", func(t *testing.T) {
		t.Parallel()

		base, err := deploymentURL("https://echo.example.com/tools/echo/", false)
		require.NoError(t, err)
		assert.Equal(t, "https://echo.example.com/tools/echo", base)

		base, err = deploymentURL("http://127.0.0.1:8080/", false)
		require.NoError(t, err)
		assert.Equal(t, "http://127.0.0.1:8080", base)
	})

	t.Run("rejects ambiguous or credential-bearing URLs", func(t *testing.T) {
		t.Parallel()

		_, err := deploymentURL("https://user:private@echo.example.com", false)
		require.ErrorContains(t, err, "deployment URL")
		assert.NotContains(t, err.Error(), "private")

		_, err = deploymentURL("https://echo.example.com/tools//echo", false)
		require.ErrorContains(t, err, "route prefix")

		_, err = deploymentURL("https://echo.example.com/tools/%65cho", false)
		require.ErrorContains(t, err, "deployment URL")
	})

	t.Run("uses the same explicit loopback policy as the reporting SDK", func(t *testing.T) {
		t.Parallel()

		_, err := deploymentURL("http://127.0.0.2", false)
		require.ErrorContains(t, err, "requires HTTPS")

		_, err = deploymentURL("http://127.0.0.2", true)
		require.NoError(t, err)
	})
}
