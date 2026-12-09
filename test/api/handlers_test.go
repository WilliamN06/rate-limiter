package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/WilliamN06/rate-limiter/internal/api/handlers"
	"github.com/WilliamN06/rate-limiter/internal/config"
	"github.com/WilliamN06/rate-limiter/internal/limiter"
	"github.com/WilliamN06/rate-limiter/internal/limiter/algorithms"
	"github.com/WilliamN06/rate-limiter/internal/storage/memory"
)

type fakePinger struct{ err error }

func (f fakePinger) Ping(context.Context) error { return f.err }

func TestReady(t *testing.T) {
	t.Run("ready when the store answers", func(t *testing.T) {
		rec := httptest.NewRecorder()
		handlers.NewHealthHandler(fakePinger{}).Ready(rec, httptest.NewRequest(http.MethodGet, "/ready", nil))
		assert.Equal(t, http.StatusOK, rec.Code)
	})

	t.Run("not ready when the store fails", func(t *testing.T) {
		rec := httptest.NewRecorder()
		handlers.NewHealthHandler(fakePinger{err: errors.New("database is locked")}).
			Ready(rec, httptest.NewRequest(http.MethodGet, "/ready", nil))

		assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
		var body handlers.HealthResponse
		require.NoError(t, json.NewDecoder(rec.Body).Decode(&body))
		assert.Equal(t, "not ready", body.Status)
		assert.Contains(t, body.Error, "database is locked")
	})
}

func TestCheck_RejectsUnknownAlgorithm(t *testing.T) {
	store := memory.NewInMemoryStore()
	engine, err := limiter.NewEngine(&limiter.EngineConfig{
		Store: store,
		Algorithms: map[limiter.Algorithm]limiter.Limiter{
			limiter.FixedWindow: algorithms.NewFixedWindowLimiter(store),
		},
	})
	require.NoError(t, err)

	cfg := &config.Config{}
	cfg.RateLimiter.DefaultLimit = 10
	cfg.RateLimiter.DefaultWindow = time.Minute
	cfg.RateLimiter.DefaultAlgorithm = "fixed_window"

	body, _ := json.Marshal(handlers.CheckRequest{ClientID: "c", Endpoint: "/x", Algorithm: "magic"})
	rec := httptest.NewRecorder()
	handlers.NewCheckHandler(engine, cfg, nil).
		Check(rec, httptest.NewRequest(http.MethodPost, "/v1/check", bytes.NewReader(body)))

	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), "INVALID_ALGORITHM")
}

func TestCheck_UsesClientOverride(t *testing.T) {
	store := memory.NewInMemoryStore()
	engine, err := limiter.NewEngine(&limiter.EngineConfig{
		Store: store,
		Algorithms: map[limiter.Algorithm]limiter.Limiter{
			limiter.FixedWindow: algorithms.NewFixedWindowLimiter(store),
		},
	})
	require.NoError(t, err)

	cfg := &config.Config{}
	cfg.RateLimiter.DefaultLimit = 100
	cfg.RateLimiter.DefaultWindow = time.Minute
	cfg.RateLimiter.DefaultAlgorithm = "fixed_window"
	cfg.RateLimiter.Overrides = []config.Override{{ClientID: "small", Limit: 2}}

	h := handlers.NewCheckHandler(engine, cfg, nil)
	check := func(client string) handlers.CheckResponse {
		body, _ := json.Marshal(handlers.CheckRequest{ClientID: client, Endpoint: "/x"})
		rec := httptest.NewRecorder()
		h.Check(rec, httptest.NewRequest(http.MethodPost, "/v1/check", bytes.NewReader(body)))
		assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
		var resp handlers.CheckResponse
		require.NoError(t, json.NewDecoder(rec.Body).Decode(&resp))
		return resp
	}

	assert.Equal(t, 2, check("small").Limit)
	assert.Equal(t, 100, check("other").Limit)
}
