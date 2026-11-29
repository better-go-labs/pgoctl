package ghrelease_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Better-Go-Labs/pgoctl/internal/store"
	"github.com/Better-Go-Labs/pgoctl/internal/store/ghrelease"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestAssetErr_Error covers assetErr.Error(). ReadAsset on a name absent from
// both day.Assets and the refetched release wraps store.ErrNotFound, so the
// formatted string must name the asset and carry the wrapped message.
func TestAssetErr_Error(t *testing.T) {
	key := store.Key{Repo: "o/r", Prefix: "profile"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// GET release returns a release whose asset list has no match.
		writeJSON(w, map[string]interface{}{
			"id": 1, "tag_name": "profile/2026-01-15.0", "assets": []interface{}{},
		})
	}))
	t.Cleanup(srv.Close)
	s := ghrelease.NewWithHTTPClient(key, "tok", srv.URL, srv.Client())

	_, err := s.ReadAsset(context.Background(), store.Day{Key: key, ID: "1"}, "manifest.json")
	require.Error(t, err)
	assert.EqualError(t, err, "asset manifest.json: not found")
	assert.ErrorIs(t, err, store.ErrNotFound)
}

// TestSplitRepo_NoSlash covers splitRepo's no-"/" branch: a Repo with no slash
// yields owner=<repo> and an empty name, so the repo-info path ends in a bare
// slash.
func TestSplitRepo_NoSlash(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		writeJSON(w, map[string]interface{}{"default_branch": "main", "visibility": "private"})
	}))
	t.Cleanup(srv.Close)
	s := ghrelease.NewWithHTTPClient(store.Key{Repo: "noslash"}, "tok", srv.URL, srv.Client())

	_, err := s.Repo(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "/repos/noslash/", gotPath)
}

// TestDeleteAsset_StaleMapFallback covers every branch of DeleteAsset's fallback
// path, taken when the name is missing from the Day's (stale) asset map.
func TestDeleteAsset_StaleMapFallback(t *testing.T) {
	key := store.Key{Repo: "o/r", Prefix: "profile"}
	ctx := context.Background()

	t.Run("getRelease ErrNotFound is idempotent nil", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound) // 404 on GET maps to store.ErrNotFound
		}))
		t.Cleanup(srv.Close)
		s := ghrelease.NewWithHTTPClient(key, "tok", srv.URL, srv.Client())

		err := s.DeleteAsset(ctx, store.Day{Key: key, ID: "1"}, "manifest.json")
		require.NoError(t, err)
	})

	t.Run("getRelease other error propagates", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		t.Cleanup(srv.Close)
		s := ghrelease.NewWithHTTPClient(key, "tok", srv.URL, srv.Client())

		err := s.DeleteAsset(ctx, store.Day{Key: key, ID: "1"}, "manifest.json")
		require.Error(t, err)
		assert.NotErrorIs(t, err, store.ErrNotFound)
	})

	t.Run("asset present by wire-name is deleted", func(t *testing.T) {
		var deletedPath string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet:
				writeJSON(w, map[string]interface{}{
					"id": 1, "tag_name": "profile/2026-01-15.0",
					"assets": []map[string]interface{}{{"id": 9, "name": "manifest.json"}},
				})
			case http.MethodDelete:
				deletedPath = r.URL.Path
				w.WriteHeader(http.StatusNoContent)
			}
		}))
		t.Cleanup(srv.Close)
		s := ghrelease.NewWithHTTPClient(key, "tok", srv.URL, srv.Client())

		err := s.DeleteAsset(ctx, store.Day{Key: key, ID: "1"}, "manifest.json")
		require.NoError(t, err)
		assert.Equal(t, "/repos/o/r/releases/assets/9", deletedPath)
	})

	t.Run("asset absent from release is idempotent nil", func(t *testing.T) {
		var sawDelete bool
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodDelete {
				sawDelete = true
			}
			writeJSON(w, map[string]interface{}{
				"id": 1, "tag_name": "profile/2026-01-15.0",
				"assets": []map[string]interface{}{{"id": 9, "name": "other.pprof"}},
			})
		}))
		t.Cleanup(srv.Close)
		s := ghrelease.NewWithHTTPClient(key, "tok", srv.URL, srv.Client())

		err := s.DeleteAsset(ctx, store.Day{Key: key, ID: "1"}, "manifest.json")
		require.NoError(t, err)
		assert.False(t, sawDelete, "no DELETE should fire when the asset is absent from the release")
	})
}
