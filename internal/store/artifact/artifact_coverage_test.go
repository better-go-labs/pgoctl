package artifact_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Better-Go-Labs/pgoctl/internal/store"
	"github.com/Better-Go-Labs/pgoctl/internal/store/artifact"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// errRoundTripper forces s.http.Do to fail so transport-error branches run.
type errRoundTripper struct{}

func (errRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, fmt.Errorf("transport boom")
}

// errReader forces io.ReadAll to fail in PutAsset.
type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, fmt.Errorf("read boom") }

func errClientStore(t *testing.T, key store.Key) *artifact.Store {
	t.Helper()
	// APIURL must parse so NewRequest succeeds and Do is reached.
	cfg := artifact.Config{Key: key, APIURL: "http://example.invalid"}
	return artifact.NewWithHTTPClient(cfg, &http.Client{Transport: errRoundTripper{}})
}

func badURLStore(t *testing.T, key store.Key) *artifact.Store {
	t.Helper()
	// An unparseable APIURL makes http.NewRequestWithContext fail.
	cfg := artifact.Config{Key: key, APIURL: "http://%zz"}
	return artifact.NewWithHTTPClient(cfg, &http.Client{})
}

func TestNewWithHTTPClient_DefaultAPIURL(t *testing.T) {
	s := artifact.NewWithHTTPClient(artifact.Config{Key: store.Key{Repo: "o/r", Prefix: "profile"}}, &http.Client{})
	require.NotNil(t, s)
}

func TestDeleteAsset(t *testing.T) {
	ctx := context.Background()
	key := store.Key{Repo: "o/r", Prefix: "profile"}
	d, err := store.ParseDate("2026-01-01")
	require.NoError(t, err)

	t.Run("published day is immutable", func(t *testing.T) {
		s := artifact.NewWithHTTPClient(artifact.Config{Key: key}, &http.Client{})
		day := store.Day{Key: key, Date: d, ID: "42"}
		err := s.DeleteAsset(ctx, day, "default.pgo")
		require.ErrorIs(t, err, store.ErrImmutable)
	})

	t.Run("unknown draft is a no-op", func(t *testing.T) {
		s := artifact.NewWithHTTPClient(artifact.Config{Key: key}, &http.Client{})
		day := store.Day{Key: key, Date: d, ID: "draft:profile/2026-01-01.0"}
		require.NoError(t, s.DeleteAsset(ctx, day, "default.pgo"))
	})

	t.Run("removes a staged asset and is idempotent", func(t *testing.T) {
		s := artifact.NewWithHTTPClient(artifact.Config{Key: key}, &http.Client{})
		day, err := s.BeginDay(ctx, key, d, 0)
		require.NoError(t, err)
		require.NoError(t, s.PutAsset(ctx, day, "default.pgo", strings.NewReader("data")))
		require.NoError(t, s.DeleteAsset(ctx, day, "default.pgo"))
		// Second delete hits the os.IsNotExist branch and still succeeds.
		require.NoError(t, s.DeleteAsset(ctx, day, "default.pgo"))
	})

	t.Run("non-IsNotExist remove error surfaces", func(t *testing.T) {
		s := artifact.NewWithHTTPClient(artifact.Config{Key: key}, &http.Client{})
		day, err := s.BeginDay(ctx, key, d, 0)
		require.NoError(t, err)
		// A nested asset leaves a non-empty directory; removing it by name fails.
		require.NoError(t, s.PutAsset(ctx, day, "sub/inner.pgo", strings.NewReader("x")))
		err = s.DeleteAsset(ctx, day, "sub")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "removing sub")
	})
}

func TestPutAsset_ErrorPaths(t *testing.T) {
	ctx := context.Background()
	key := store.Key{Repo: "o/r", Prefix: "profile"}
	d, err := store.ParseDate("2026-01-01")
	require.NoError(t, err)

	t.Run("unknown staging directory", func(t *testing.T) {
		s := artifact.NewWithHTTPClient(artifact.Config{Key: key}, &http.Client{})
		day := store.Day{Key: key, Date: d, ID: "draft:profile/2026-01-01.0"}
		err := s.PutAsset(ctx, day, "default.pgo", strings.NewReader("x"))
		require.ErrorIs(t, err, store.ErrNotFound)
	})

	t.Run("reader error", func(t *testing.T) {
		s := artifact.NewWithHTTPClient(artifact.Config{Key: key}, &http.Client{})
		day, err := s.BeginDay(ctx, key, d, 0)
		require.NoError(t, err)
		err = s.PutAsset(ctx, day, "default.pgo", errReader{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "reading asset data")
	})

	t.Run("mkdir error when parent path is a file", func(t *testing.T) {
		s := artifact.NewWithHTTPClient(artifact.Config{Key: key}, &http.Client{})
		day, err := s.BeginDay(ctx, key, d, 0)
		require.NoError(t, err)
		require.NoError(t, s.PutAsset(ctx, day, "leaf", strings.NewReader("x")))
		// "leaf" is a file, so creating "leaf/child" cannot make the directory.
		err = s.PutAsset(ctx, day, "leaf/child", strings.NewReader("y"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "creating directory")
	})

	t.Run("write error when name resolves to a directory", func(t *testing.T) {
		s := artifact.NewWithHTTPClient(artifact.Config{Key: key}, &http.Client{})
		day, err := s.BeginDay(ctx, key, d, 0)
		require.NoError(t, err)
		require.NoError(t, s.PutAsset(ctx, day, "dir/inner", strings.NewReader("x")))
		// Writing to "dir" fails because it is already a directory.
		err = s.PutAsset(ctx, day, "dir", strings.NewReader("y"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "writing dir")
	})
}

func TestReadAsset_DraftErrors(t *testing.T) {
	ctx := context.Background()
	key := store.Key{Repo: "o/r", Prefix: "profile"}
	d, err := store.ParseDate("2026-01-01")
	require.NoError(t, err)

	t.Run("unknown draft", func(t *testing.T) {
		s := artifact.NewWithHTTPClient(artifact.Config{Key: key}, &http.Client{})
		day := store.Day{Key: key, Date: d, ID: "draft:profile/2026-01-01.0"}
		_, err := s.ReadAsset(ctx, day, "default.pgo")
		require.ErrorIs(t, err, store.ErrNotFound)
	})

	t.Run("open error that is not IsNotExist", func(t *testing.T) {
		s := artifact.NewWithHTTPClient(artifact.Config{Key: key}, &http.Client{})
		day, err := s.BeginDay(ctx, key, d, 0)
		require.NoError(t, err)
		require.NoError(t, s.PutAsset(ctx, day, "leaf", strings.NewReader("x")))
		// "leaf" is a file, so opening "leaf/inner" fails with a non-IsNotExist error.
		_, err = s.ReadAsset(ctx, day, "leaf/inner")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "opening leaf/inner")
	})

	t.Run("corrupt zip on published day", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/zip") {
				_, _ = w.Write([]byte("not a zip"))
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		t.Cleanup(srv.Close)
		s := artifact.NewWithHTTPClient(artifact.Config{Key: key, APIURL: srv.URL}, srv.Client())
		day := store.Day{Key: key, Date: d, ID: "42"}
		_, err := s.ReadAsset(ctx, day, "default.pgo")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "opening artifact zip")
	})
}

func TestDownloadArtifact_ErrorPaths(t *testing.T) {
	ctx := context.Background()
	key := store.Key{Repo: "o/r", Prefix: "profile"}
	d, err := store.ParseDate("2026-01-01")
	require.NoError(t, err)
	day := store.Day{Key: key, Date: d, ID: "42"}

	t.Run("403 wraps ErrPermission", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusForbidden)
		}))
		t.Cleanup(srv.Close)
		s := artifact.NewWithHTTPClient(artifact.Config{Key: key, APIURL: srv.URL}, srv.Client())
		_, err := s.ReadAsset(ctx, day, "default.pgo")
		require.ErrorIs(t, err, store.ErrPermission)
	})

	t.Run("500 is a plain error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		t.Cleanup(srv.Close)
		s := artifact.NewWithHTTPClient(artifact.Config{Key: key, APIURL: srv.URL}, srv.Client())
		_, err := s.ReadAsset(ctx, day, "default.pgo")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "returned 500")
	})

	t.Run("transport error", func(t *testing.T) {
		s := errClientStore(t, key)
		_, err := s.ReadAsset(ctx, day, "default.pgo")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "downloading artifact")
	})

	t.Run("bad request URL", func(t *testing.T) {
		s := badURLStore(t, key)
		_, err := s.ReadAsset(ctx, day, "default.pgo")
		require.Error(t, err)
	})
}

func TestListArtifacts_ErrorPaths(t *testing.T) {
	ctx := context.Background()
	key := store.Key{Repo: "o/r", Prefix: "profile"}

	t.Run("500 is a plain error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		t.Cleanup(srv.Close)
		s := artifact.NewWithHTTPClient(artifact.Config{Key: key, APIURL: srv.URL}, srv.Client())
		_, err := s.ListDays(ctx, key)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "returned 500")
	})

	t.Run("malformed JSON", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("{not json"))
		}))
		t.Cleanup(srv.Close)
		s := artifact.NewWithHTTPClient(artifact.Config{Key: key, APIURL: srv.URL}, srv.Client())
		_, err := s.ListDays(ctx, key)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "decoding artifacts")
	})

	t.Run("transport error", func(t *testing.T) {
		_, err := errClientStore(t, key).ListDays(ctx, key)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "GET")
	})

	t.Run("bad request URL", func(t *testing.T) {
		_, err := badURLStore(t, key).ListDays(ctx, key)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "building request")
	})
}

func TestListDays_SortAndSkips(t *testing.T) {
	ctx := context.Background()
	key := store.Key{Repo: "o/r", Prefix: "profile"}
	fakeAPI := newFakeArtifactAPI()
	fakeAPI.artifacts = append(fakeAPI.artifacts,
		&fakeArtifact{id: 1, name: "profile_2026-01-01.0", createdAt: time.Now()},
		&fakeArtifact{id: 2, name: "profile_2026-01-01.1", createdAt: time.Now()},
		// A name that does not match the key prefix is skipped by tagFromName.
		&fakeArtifact{id: 3, name: "unrelated-artifact", createdAt: time.Now()},
	)
	srv := httptest.NewServer(fakeAPI)
	t.Cleanup(srv.Close)
	s := artifact.NewWithHTTPClient(artifact.Config{Key: key, APIURL: srv.URL}, srv.Client())

	days, err := s.ListDays(ctx, key)
	require.NoError(t, err)
	require.Len(t, days, 2)
	// Same date: the higher sequence sorts first.
	assert.Equal(t, 1, days[0].Seq)
	assert.Equal(t, 0, days[1].Seq)
}

func TestListDays_ServicePrefixMismatch(t *testing.T) {
	ctx := context.Background()
	key := store.Key{Repo: "o/r", Prefix: "profile", Service: "api"}
	fakeAPI := newFakeArtifactAPI()
	// Matches the prefix but not the service segment, so tagFromName returns false.
	fakeAPI.artifacts = append(fakeAPI.artifacts,
		&fakeArtifact{id: 1, name: "profile_web_2026-01-01.0", createdAt: time.Now()},
	)
	srv := httptest.NewServer(fakeAPI)
	t.Cleanup(srv.Close)
	s := artifact.NewWithHTTPClient(artifact.Config{Key: key, APIURL: srv.URL}, srv.Client())

	days, err := s.ListDays(ctx, key)
	require.NoError(t, err)
	assert.Empty(t, days)
}

func TestListDays_DraftWithSubdir(t *testing.T) {
	ctx := context.Background()
	key := store.Key{Repo: "o/r", Prefix: "profile"}
	fakeAPI := newFakeArtifactAPI()
	srv := httptest.NewServer(fakeAPI)
	t.Cleanup(srv.Close)
	s := artifact.NewWithHTTPClient(artifact.Config{Key: key, APIURL: srv.URL}, srv.Client())
	d, err := store.ParseDate("2026-01-01")
	require.NoError(t, err)

	day, err := s.BeginDay(ctx, key, d, 0)
	require.NoError(t, err)
	require.NoError(t, s.PutAsset(ctx, day, "top.pgo", strings.NewReader("x")))
	// A nested asset creates a subdirectory, which asset enumeration must skip.
	require.NoError(t, s.PutAsset(ctx, day, "nested/inner.pgo", strings.NewReader("y")))

	// BeginDay on the existing draft re-reads the staging dir via draftAssets.
	again, err := s.BeginDay(ctx, key, d, 0)
	require.NoError(t, err)
	assert.Contains(t, again.Assets, "top.pgo")
	assert.NotContains(t, again.Assets, "nested")

	days, err := s.ListDays(ctx, key)
	require.NoError(t, err)
	require.Len(t, days, 1)
	assert.True(t, days[0].Draft)
	assert.Contains(t, days[0].Assets, "top.pgo")
	assert.NotContains(t, days[0].Assets, "nested")
}

func TestPublish_NoStaging(t *testing.T) {
	ctx := context.Background()
	key := store.Key{Repo: "o/r", Prefix: "profile"}
	d, err := store.ParseDate("2026-01-01")
	require.NoError(t, err)

	t.Run("already published is a no-op", func(t *testing.T) {
		s := artifact.NewWithHTTPClient(artifact.Config{Key: key}, &http.Client{})
		require.NoError(t, s.Publish(ctx, store.Day{Key: key, Date: d, ID: "42"}))
	})

	t.Run("missing staging directory", func(t *testing.T) {
		s := artifact.NewWithHTTPClient(artifact.Config{Key: key}, &http.Client{})
		err := s.Publish(ctx, store.Day{Key: key, Date: d, ID: "draft:profile/2026-01-01.0"})
		require.ErrorIs(t, err, store.ErrNotFound)
	})
}

func TestDeleteDay_DraftRemovesStaging(t *testing.T) {
	ctx := context.Background()
	key := store.Key{Repo: "o/r", Prefix: "profile"}
	s := artifact.NewWithHTTPClient(artifact.Config{Key: key}, &http.Client{})
	d, err := store.ParseDate("2026-01-01")
	require.NoError(t, err)

	day, err := s.BeginDay(ctx, key, d, 0)
	require.NoError(t, err)
	require.NoError(t, s.PutAsset(ctx, day, "default.pgo", strings.NewReader("x")))
	require.NoError(t, s.DeleteDay(ctx, day))
}

func TestDeleteDay_PublishedDraftFallThrough(t *testing.T) {
	ctx := context.Background()
	key := store.Key{Repo: "o/r", Prefix: "profile"}
	d, err := store.ParseDate("2026-01-01")
	require.NoError(t, err)
	// A draft handle whose tag is absent from the drafts map triggers deleteByName.
	day := store.Day{Key: key, Date: d, ID: "draft:profile/2026-01-01.0"}

	t.Run("deletes matching artifact by name", func(t *testing.T) {
		fakeAPI := newFakeArtifactAPI()
		fakeAPI.artifacts = append(fakeAPI.artifacts,
			&fakeArtifact{id: 1, name: "profile_2026-01-01.0", createdAt: time.Now()},
			// A non-matching name is skipped by the name filter loop.
			&fakeArtifact{id: 2, name: "profile_2026-02-02.0", createdAt: time.Now()},
		)
		srv := httptest.NewServer(fakeAPI)
		t.Cleanup(srv.Close)
		s := artifact.NewWithHTTPClient(artifact.Config{Key: key, APIURL: srv.URL}, srv.Client())
		require.NoError(t, s.DeleteDay(ctx, day))
	})

	t.Run("list error surfaces", func(t *testing.T) {
		s := errClientStore(t, key)
		err := s.DeleteDay(ctx, day)
		require.Error(t, err)
	})

	t.Run("delete error surfaces", func(t *testing.T) {
		fakeAPI := newFakeArtifactAPI()
		fakeAPI.forbidDelete = true
		fakeAPI.artifacts = append(fakeAPI.artifacts,
			&fakeArtifact{id: 1, name: "profile_2026-01-01.0", createdAt: time.Now()},
		)
		srv := httptest.NewServer(fakeAPI)
		t.Cleanup(srv.Close)
		s := artifact.NewWithHTTPClient(artifact.Config{Key: key, APIURL: srv.URL}, srv.Client())
		err := s.DeleteDay(ctx, day)
		require.ErrorIs(t, err, store.ErrPermission)
	})
}

func TestDeleteArtifactPath_ErrorPaths(t *testing.T) {
	ctx := context.Background()
	key := store.Key{Repo: "o/r", Prefix: "profile"}
	d, err := store.ParseDate("2026-01-01")
	require.NoError(t, err)
	day := store.Day{Key: key, Date: d, ID: "42"}

	t.Run("500 is a plain error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		t.Cleanup(srv.Close)
		s := artifact.NewWithHTTPClient(artifact.Config{Key: key, APIURL: srv.URL}, srv.Client())
		err := s.DeleteDay(ctx, day)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "returned 500")
	})

	t.Run("transport error", func(t *testing.T) {
		err := errClientStore(t, key).DeleteDay(ctx, day)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "DELETE")
	})

	t.Run("bad request URL", func(t *testing.T) {
		err := badURLStore(t, key).DeleteDay(ctx, day)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "building request")
	})
}

func TestRestoreLegacy_ErrorPaths(t *testing.T) {
	ctx := context.Background()
	key := store.Key{Repo: "o/r", Prefix: "profile"}
	cfg := func(apiURL string) artifact.Config {
		return artifact.Config{Key: key, APIURL: apiURL, LegacyName: "default.pgo"}
	}

	t.Run("no legacy artifact is ErrNoSnapshot", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"total_count":0,"artifacts":[]}`))
		}))
		t.Cleanup(srv.Close)
		s := artifact.NewWithHTTPClient(cfg(srv.URL), srv.Client())
		err := s.RestoreLegacy(ctx, &strings.Builder{})
		require.ErrorIs(t, err, store.ErrNoSnapshot)
	})

	t.Run("non-200 is a plain error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		t.Cleanup(srv.Close)
		s := artifact.NewWithHTTPClient(cfg(srv.URL), srv.Client())
		err := s.RestoreLegacy(ctx, &strings.Builder{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "returned 500")
	})

	t.Run("malformed JSON", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("{bad"))
		}))
		t.Cleanup(srv.Close)
		s := artifact.NewWithHTTPClient(cfg(srv.URL), srv.Client())
		err := s.RestoreLegacy(ctx, &strings.Builder{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "decoding artifacts")
	})

	t.Run("transport error", func(t *testing.T) {
		s := artifact.NewWithHTTPClient(cfg("http://example.invalid"), &http.Client{Transport: errRoundTripper{}})
		err := s.RestoreLegacy(ctx, &strings.Builder{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "GET artifacts")
	})

	t.Run("bad request URL", func(t *testing.T) {
		s := artifact.NewWithHTTPClient(cfg("http://%zz"), &http.Client{})
		err := s.RestoreLegacy(ctx, &strings.Builder{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "building request")
	})

	t.Run("download failure after listing", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/zip") {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"total_count":1,"artifacts":[{"id":7,"name":"default.pgo","created_at":"2026-01-01T00:00:00Z"}]}`))
		}))
		t.Cleanup(srv.Close)
		s := artifact.NewWithHTTPClient(cfg(srv.URL), srv.Client())
		err := s.RestoreLegacy(ctx, &strings.Builder{})
		require.ErrorIs(t, err, store.ErrNotFound)
	})

	t.Run("corrupt legacy zip", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/zip") {
				_, _ = w.Write([]byte("not a zip"))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"total_count":1,"artifacts":[{"id":7,"name":"default.pgo","created_at":"2026-01-01T00:00:00Z"}]}`))
		}))
		t.Cleanup(srv.Close)
		s := artifact.NewWithHTTPClient(cfg(srv.URL), srv.Client())
		err := s.RestoreLegacy(ctx, &strings.Builder{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "opening legacy artifact zip")
	})

	t.Run("default.pgo absent is ErrNoSnapshot", func(t *testing.T) {
		zipData := makeZip(map[string][]byte{"other.pgo": []byte("x")})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/zip") {
				_, _ = w.Write(zipData)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"total_count":1,"artifacts":[{"id":7,"name":"default.pgo","created_at":"2026-01-01T00:00:00Z"}]}`))
		}))
		t.Cleanup(srv.Close)
		s := artifact.NewWithHTTPClient(cfg(srv.URL), srv.Client())
		err := s.RestoreLegacy(ctx, &strings.Builder{})
		require.ErrorIs(t, err, store.ErrNoSnapshot)
	})

	t.Run("picks newest of several and extracts default.pgo", func(t *testing.T) {
		zipData := makeZip(map[string][]byte{store.AssetDefault: []byte("profile-bytes")})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/zip") {
				// Only the newest artifact (id 9) carries the zip.
				if strings.Contains(r.URL.Path, "/9/") {
					_, _ = w.Write(zipData)
					return
				}
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"total_count":2,"artifacts":[` +
				`{"id":8,"name":"default.pgo","created_at":"2026-01-01T00:00:00Z"},` +
				`{"id":9,"name":"default.pgo","created_at":"2026-06-01T00:00:00Z"}]}`))
		}))
		t.Cleanup(srv.Close)
		s := artifact.NewWithHTTPClient(cfg(srv.URL), srv.Client())
		var out strings.Builder
		require.NoError(t, s.RestoreLegacy(ctx, &out))
		assert.Equal(t, "profile-bytes", out.String())
	})
}

func TestListDays_LinkHeaderNoNext(t *testing.T) {
	ctx := context.Background()
	key := store.Key{Repo: "o/r", Prefix: "profile"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// A Link header with only a prev relation (and a malformed bare segment)
		// must not advance pagination.
		w.Header().Set("Link", `<https://api.example/prev>; rel="prev", <bare-no-rel>`)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"artifacts":[{"id":1,"name":"profile_2026-01-01.0","created_at":"2026-01-01T00:00:00Z"}]}`))
	}))
	t.Cleanup(srv.Close)
	s := artifact.NewWithHTTPClient(artifact.Config{Key: key, APIURL: srv.URL}, srv.Client())

	days, err := s.ListDays(ctx, key)
	require.NoError(t, err)
	require.Len(t, days, 1)
}

// sanity for a published-day ReadAsset miss surfacing ErrNotFound through the
// errors chain, exercised alongside the draft paths above.
func TestReadAsset_PublishedMissingWrapsErrNotFound(t *testing.T) {
	ctx := context.Background()
	key := store.Key{Repo: "o/r", Prefix: "profile"}
	zipData := makeZip(map[string][]byte{"present.pgo": []byte("x")})
	fakeAPI := newFakeArtifactAPI()
	id := fakeAPI.alloc()
	fakeAPI.artifacts = append(fakeAPI.artifacts, &fakeArtifact{id: id, name: "profile_2026-01-01.0", createdAt: time.Now()})
	fakeAPI.zips[id] = zipData
	srv := httptest.NewServer(fakeAPI)
	t.Cleanup(srv.Close)
	s := artifact.NewWithHTTPClient(artifact.Config{Key: key, APIURL: srv.URL}, srv.Client())
	day := store.Day{Key: key, ID: fmt.Sprintf("%d", id)}
	_, err := s.ReadAsset(ctx, day, "absent.pgo")
	require.True(t, errors.Is(err, store.ErrNotFound))
}
