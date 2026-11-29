package ghrelease_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Better-Go-Labs/pgoctl/internal/store"
	"github.com/Better-Go-Labs/pgoctl/internal/store/ghrelease"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// errReader always fails, exercising the io.ReadAll error path in putAsset.
type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, assert.AnError }

// newStore builds a Store pointed at a fresh httptest server running h.
func newStore(t *testing.T, key store.Key, h http.HandlerFunc) *ghrelease.Store {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return ghrelease.NewWithHTTPClient(key, "tok", srv.URL, srv.Client())
}

// deadStore returns a Store whose server is already closed, so any request
// fails at the transport layer with a connection error.
func deadStore(t *testing.T, key store.Key) *ghrelease.Store {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url, client := srv.URL, srv.Client()
	srv.Close()
	return ghrelease.NewWithHTTPClient(key, "tok", url, client)
}

// TestGetRepoInfo_Branches covers getRepoInfo's non-2xx, decode, visibility
// derivation, and transport-error paths.
func TestGetRepoInfo_Branches(t *testing.T) {
	key := store.Key{Repo: "o/r", Prefix: "profile"}
	ctx := context.Background()

	t.Run("non-2xx maps to error", func(t *testing.T) {
		s := newStore(t, key, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("boom"))
		})
		_, err := s.Repo(ctx)
		require.Error(t, err)
	})

	t.Run("invalid JSON", func(t *testing.T) {
		s := newStore(t, key, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("{not json"))
		})
		_, err := s.Repo(ctx)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "decoding repo response")
	})

	t.Run("visibility from private flag", func(t *testing.T) {
		tests := []struct {
			name    string
			private bool
			want    string
		}{
			{name: "private true", private: true, want: "private"},
			{name: "private false", private: false, want: "public"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				s := newStore(t, key, func(w http.ResponseWriter, _ *http.Request) {
					writeJSON(w, map[string]interface{}{"default_branch": "main", "private": tt.private})
				})
				info, err := s.Repo(ctx)
				require.NoError(t, err)
				assert.Equal(t, tt.want, info.Visibility)
			})
		}
	})

	t.Run("transport error", func(t *testing.T) {
		s := deadStore(t, key)
		_, err := s.Repo(ctx)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "GET /repos/o/r")
	})
}

// TestMapError_Branches covers mapError's rate-limit, 401, and long-body
// default branches, plus isRateLimit's 429 and Retry-After detection. Each is
// reached through Repo, whose GET maps a non-2xx response to an error.
func TestMapError_Branches(t *testing.T) {
	key := store.Key{Repo: "o/r", Prefix: "profile"}
	ctx := context.Background()

	t.Run("401 rejects token", func(t *testing.T) {
		s := newStore(t, key, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		})
		_, err := s.Repo(ctx)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "rejected the token")
	})

	t.Run("rate limit with reset header", func(t *testing.T) {
		reset := time.Now().Add(time.Hour).Unix()
		s := newStore(t, key, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(reset, 10))
			w.WriteHeader(http.StatusForbidden)
		})
		_, err := s.Repo(ctx)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "retry after")
	})

	t.Run("429 rate limit", func(t *testing.T) {
		s := newStore(t, key, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusTooManyRequests)
		})
		_, err := s.Repo(ctx)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "rate limit")
	})

	t.Run("403 with Retry-After", func(t *testing.T) {
		s := newStore(t, key, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(http.StatusForbidden)
		})
		_, err := s.Repo(ctx)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "retry after 120")
	})

	t.Run("default truncates long body", func(t *testing.T) {
		s := newStore(t, key, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write(bytes.Repeat([]byte("x"), 400))
		})
		_, err := s.Repo(ctx)
		require.Error(t, err)
	})
}

// TestListDays_Branches covers listDays' decode error, a release whose tag
// belongs to a different key (skipped), a Link header with no "next" relation,
// and a transport error on the first page.
func TestListDays_Branches(t *testing.T) {
	key := store.Key{Repo: "o/r", Prefix: "profile"}
	ctx := context.Background()

	t.Run("invalid JSON", func(t *testing.T) {
		s := newStore(t, key, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("[not json"))
		})
		_, err := s.ListDays(ctx, key)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "decoding releases")
	})

	t.Run("non-matching tag is skipped", func(t *testing.T) {
		s := newStore(t, key, func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, []map[string]interface{}{
				{"id": 1, "tag_name": "other/2026-01-01.0"},
				{"id": 2, "tag_name": "profile/2026-01-02.0"},
			})
		})
		days, err := s.ListDays(ctx, key)
		require.NoError(t, err)
		require.Len(t, days, 1)
		assert.Equal(t, "2026-01-02", days[0].Date.String())
	})

	t.Run("link header without next", func(t *testing.T) {
		s := newStore(t, key, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Link", `<http://example/?page=0>; rel="prev", garbage`)
			writeJSON(w, []map[string]interface{}{{"id": 1, "tag_name": "profile/2026-01-01.0"}})
		})
		days, err := s.ListDays(ctx, key)
		require.NoError(t, err)
		require.Len(t, days, 1)
	})

	t.Run("transport error", func(t *testing.T) {
		s := deadStore(t, key)
		_, err := s.ListDays(ctx, key)
		require.Error(t, err)
	})
}

// TestReadAsset_Branches covers readAsset's non-2xx and transport-error paths,
// plus getRelease's decode error reached via the ReadAsset asset-refetch
// fallback.
func TestReadAsset_Branches(t *testing.T) {
	key := store.Key{Repo: "o/r", Prefix: "profile"}
	ctx := context.Background()
	day := store.Day{Key: key, Assets: map[string]store.Asset{"daily.pprof": {ID: "7", Name: "daily.pprof"}}}

	t.Run("non-2xx on asset GET", func(t *testing.T) {
		s := newStore(t, key, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		})
		_, err := s.ReadAsset(ctx, day, "daily.pprof")
		require.Error(t, err)
	})

	t.Run("transport error", func(t *testing.T) {
		s := deadStore(t, key)
		_, err := s.ReadAsset(ctx, day, "daily.pprof")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "reading asset")
	})

	t.Run("getRelease decode error via fallback", func(t *testing.T) {
		s := newStore(t, key, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("{bad"))
		})
		_, err := s.ReadAsset(ctx, store.Day{Key: key, ID: "1"}, "manifest.json")
		require.Error(t, err)
	})

	t.Run("getRelease transport error via fallback", func(t *testing.T) {
		s := deadStore(t, key)
		_, err := s.ReadAsset(ctx, store.Day{Key: key, ID: "1"}, "manifest.json")
		require.Error(t, err)
	})
}

// TestBeginDay_DecodeError covers beginDay's decode-error path: the GET returns
// no releases and the create POST returns an undecodable body.
func TestBeginDay_DecodeError(t *testing.T) {
	key := store.Key{Repo: "o/r", Prefix: "profile"}
	s := newStore(t, key, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			writeJSON(w, []map[string]interface{}{})
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("{bad json"))
	})
	d, err := store.ParseDate("2026-01-15")
	require.NoError(t, err)
	_, err = s.BeginDay(context.Background(), key, d, 0)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "decoding release")
}

// TestPutAsset_Branches covers putAsset's read-error, getRelease-error,
// stale-tmp and existing-asset deletions (with an upload URL template that
// stripUploadTemplate must trim), and the upload decode-error path.
func TestPutAsset_Branches(t *testing.T) {
	key := store.Key{Repo: "o/r", Prefix: "profile"}
	ctx := context.Background()

	t.Run("read error", func(t *testing.T) {
		s := newStore(t, key, func(http.ResponseWriter, *http.Request) {})
		err := s.PutAsset(ctx, store.Day{Key: key, ID: "1"}, store.AssetManifest, errReader{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "reading asset data")
	})

	t.Run("getRelease error", func(t *testing.T) {
		s := newStore(t, key, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		})
		err := s.PutAsset(ctx, store.Day{Key: key, ID: "1"}, store.AssetManifest, strings.NewReader("data"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "refreshing release")
	})

	t.Run("replace deletes stale tmp and existing asset", func(t *testing.T) {
		var deletes []string
		s := newStore(t, key, func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/releases/1"):
				writeJSON(w, map[string]interface{}{
					"id": 1, "tag_name": "profile/2026-01-15.0",
					"upload_url": "http://" + r.Host + "/upload{?name,label}",
					"assets": []map[string]interface{}{
						{"id": 9, "name": "manifest.json"},
						{"id": 8, "name": "tmp-manifest.json"},
					},
				})
			case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/upload"):
				w.WriteHeader(http.StatusCreated)
				writeJSON(w, map[string]interface{}{"id": 100, "name": r.URL.Query().Get("name")})
			case r.Method == http.MethodDelete:
				deletes = append(deletes, r.URL.Path)
				w.WriteHeader(http.StatusNoContent)
			case r.Method == http.MethodPatch:
				writeJSON(w, map[string]interface{}{"id": 100, "name": "manifest.json"})
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		})
		err := s.PutAsset(ctx, store.Day{Key: key, ID: "1"}, store.AssetManifest, strings.NewReader("data"))
		require.NoError(t, err)
		assert.ElementsMatch(t,
			[]string{"/repos/o/r/releases/assets/8", "/repos/o/r/releases/assets/9"},
			deletes,
			"both the stale tmp asset and the existing asset must be deleted")
	})

	t.Run("upload decode error", func(t *testing.T) {
		s := newStore(t, key, func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet:
				writeJSON(w, map[string]interface{}{
					"id": 1, "tag_name": "profile/2026-01-15.0",
					"upload_url": "http://" + r.Host + "/upload",
					"assets":     []interface{}{},
				})
			case http.MethodPost:
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write([]byte("{bad"))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		})
		err := s.PutAsset(ctx, store.Day{Key: key, ID: "1"}, store.AssetManifest, strings.NewReader("data"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "uploading")
	})
}

// TestPublishDay_TransportError covers publishDay's error path when the PATCH
// cannot be sent.
func TestPublishDay_TransportError(t *testing.T) {
	key := store.Key{Repo: "o/r", Prefix: "profile"}
	s := deadStore(t, key)
	err := s.Publish(context.Background(), store.Day{Key: key, ID: "1"})
	require.Error(t, err)
}

// TestDeleteDay_Branches covers deleteDay's release-delete error, its
// transport-error path, and a non-404 error on the tag-ref delete.
func TestDeleteDay_Branches(t *testing.T) {
	key := store.Key{Repo: "o/r", Prefix: "profile"}
	ctx := context.Background()
	d, err := store.ParseDate("2026-01-15")
	require.NoError(t, err)

	t.Run("release delete returns error", func(t *testing.T) {
		s := newStore(t, key, func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodDelete {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		})
		err := s.DeleteDay(ctx, store.Day{Key: key, ID: "1", Date: d, Seq: 0})
		require.Error(t, err)
	})

	t.Run("release delete transport error", func(t *testing.T) {
		s := deadStore(t, key)
		err := s.DeleteDay(ctx, store.Day{Key: key, ID: "1", Date: d, Seq: 0})
		require.Error(t, err)
	})

	t.Run("tag ref delete non-404 error", func(t *testing.T) {
		s := newStore(t, key, func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(r.URL.Path, "/git/refs/tags/") {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			if r.Method == http.MethodDelete {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		})
		err := s.DeleteDay(ctx, store.Day{Key: key, ID: "1", Date: d, Seq: 0})
		require.Error(t, err)
	})
}

// TestRequestBuildErrors covers the http.NewRequestWithContext error branches:
// a base URL with a control character makes request construction fail before
// any transport call.
func TestRequestBuildErrors(t *testing.T) {
	key := store.Key{Repo: "o/r", Prefix: "profile"}
	ctx := context.Background()
	const badURL = "http://bad\x7fhost"

	t.Run("get via Repo", func(t *testing.T) {
		s := ghrelease.NewWithHTTPClient(key, "tok", badURL, nil)
		_, err := s.Repo(ctx)
		require.Error(t, err)
	})

	t.Run("listDays", func(t *testing.T) {
		s := ghrelease.NewWithHTTPClient(key, "tok", badURL, nil)
		_, err := s.ListDays(ctx, key)
		require.Error(t, err)
	})

	t.Run("patch via Publish", func(t *testing.T) {
		s := ghrelease.NewWithHTTPClient(key, "tok", badURL, nil)
		err := s.Publish(ctx, store.Day{Key: key, ID: "1"})
		require.Error(t, err)
	})

	t.Run("delete via DeleteDay", func(t *testing.T) {
		s := ghrelease.NewWithHTTPClient(key, "tok", badURL, nil)
		err := s.DeleteDay(ctx, store.Day{Key: key, ID: "1", Draft: true})
		require.Error(t, err)
	})

	t.Run("readAsset", func(t *testing.T) {
		s := ghrelease.NewWithHTTPClient(key, "tok", badURL, nil)
		day := store.Day{Key: key, Assets: map[string]store.Asset{"daily.pprof": {ID: "1", Name: "daily.pprof"}}}
		_, err := s.ReadAsset(ctx, day, "daily.pprof")
		require.Error(t, err)
	})
}
