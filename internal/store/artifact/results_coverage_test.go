package artifact_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Better-Go-Labs/pgoctl/internal/store/artifact"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// tokenWithPayload builds a JWT-shaped token whose payload is the JSON of v, so
// tests can craft arbitrary scp claims for extractBackendIDs.
func tokenWithPayload(t *testing.T, v interface{}) string {
	t.Helper()
	data, err := json.Marshal(v)
	require.NoError(t, err)
	return "header." + base64.RawURLEncoding.EncodeToString(data) + ".sig"
}

// stagingWithFile returns a staging directory containing one file so zipDir
// succeeds for the upload happy and late-error paths.
func stagingWithFile(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte("{}"), 0o644))
	return dir
}

// uploadStub configures the results-service fake used by the upload tests.
type uploadStub struct {
	createStatus   int    // non-2xx makes CreateArtifact fail
	createRespJSON string // overrides the CreateArtifact body (e.g. missing signed_upload_url)
	putStatus      int    // defaults to 201
	finalizeStatus int    // defaults to 200
}

// newUploadServer serves the CreateArtifact, upload PUT, and FinalizeArtifact
// endpoints on a single origin, returning signed_upload_url pointing back at it.
func newUploadServer(t *testing.T, opt uploadStub) *httptest.Server {
	t.Helper()
	var uploadURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/CreateArtifact"):
			if opt.createStatus != 0 && (opt.createStatus < 200 || opt.createStatus >= 300) {
				w.WriteHeader(opt.createStatus)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			if opt.createRespJSON != "" {
				_, _ = io.WriteString(w, opt.createRespJSON)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"signed_upload_url": uploadURL})
		case strings.HasSuffix(r.URL.Path, "/upload"):
			st := opt.putStatus
			if st == 0 {
				st = http.StatusCreated
			}
			w.WriteHeader(st)
		case strings.HasSuffix(r.URL.Path, "/FinalizeArtifact"):
			st := opt.finalizeStatus
			if st == 0 {
				st = http.StatusOK
			}
			w.WriteHeader(st)
			if st >= 200 && st < 300 {
				_, _ = io.WriteString(w, `{"ok":true}`)
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	uploadURL = srv.URL + "/upload"
	return srv
}

func TestUpload_ErrorChain(t *testing.T) {
	ctx := context.Background()
	token := makeToken("wf-1", "job-1")

	t.Run("bad runtime token fails backend ID extraction", func(t *testing.T) {
		cfg := artifact.Config{RuntimeToken: "notajwt", ResultsURL: "http://localhost/results"}
		err := artifact.Upload(ctx, cfg, &http.Client{}, "art", t.TempDir())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "extracting backend IDs")
	})

	t.Run("bad results URL fails origin parse", func(t *testing.T) {
		cfg := artifact.Config{RuntimeToken: token, ResultsURL: "http://\x00bad"}
		err := artifact.Upload(ctx, cfg, &http.Client{}, "art", t.TempDir())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "parsing ResultsURL")
	})

	t.Run("CreateArtifact non-2xx", func(t *testing.T) {
		srv := newUploadServer(t, uploadStub{createStatus: http.StatusInternalServerError})
		cfg := artifact.Config{RuntimeToken: token, ResultsURL: srv.URL + "/results"}
		err := artifact.Upload(ctx, cfg, srv.Client(), "art", stagingWithFile(t))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "CreateArtifact")
	})

	t.Run("CreateArtifact missing signed_upload_url", func(t *testing.T) {
		srv := newUploadServer(t, uploadStub{createRespJSON: `{"ok":true}`})
		cfg := artifact.Config{RuntimeToken: token, ResultsURL: srv.URL + "/results"}
		err := artifact.Upload(ctx, cfg, srv.Client(), "art", stagingWithFile(t))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "no signed_upload_url")
	})

	t.Run("zipDir fails on missing staging dir", func(t *testing.T) {
		srv := newUploadServer(t, uploadStub{})
		cfg := artifact.Config{RuntimeToken: token, ResultsURL: srv.URL + "/results"}
		missing := filepath.Join(t.TempDir(), "does-not-exist")
		err := artifact.Upload(ctx, cfg, srv.Client(), "art", missing)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "zipping staging dir")
	})

	t.Run("putBlob upload fails", func(t *testing.T) {
		srv := newUploadServer(t, uploadStub{putStatus: http.StatusInternalServerError})
		cfg := artifact.Config{RuntimeToken: token, ResultsURL: srv.URL + "/results"}
		err := artifact.Upload(ctx, cfg, srv.Client(), "art", stagingWithFile(t))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "uploading artifact")
	})

	t.Run("FinalizeArtifact fails", func(t *testing.T) {
		srv := newUploadServer(t, uploadStub{finalizeStatus: http.StatusInternalServerError})
		cfg := artifact.Config{RuntimeToken: token, ResultsURL: srv.URL + "/results"}
		err := artifact.Upload(ctx, cfg, srv.Client(), "art", stagingWithFile(t))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "FinalizeArtifact")
	})

	t.Run("full success", func(t *testing.T) {
		srv := newUploadServer(t, uploadStub{})
		cfg := artifact.Config{RuntimeToken: token, ResultsURL: srv.URL + "/results"}
		require.NoError(t, artifact.Upload(ctx, cfg, srv.Client(), "art", stagingWithFile(t)))
	})
}

func TestExtractBackendIDs(t *testing.T) {
	tests := []struct {
		name      string
		token     string
		wantRun   string
		wantJob   string
		wantErrIn string
	}{
		{name: "valid token", token: makeToken("wf-1", "job-1"), wantRun: "wf-1", wantJob: "job-1"},
		{name: "not a JWT", token: "notajwt", wantErrIn: "not a JWT"},
		{name: "bad base64 payload", token: "header.!!!.sig", wantErrIn: "decoding JWT payload"},
		{
			name:      "bad json payload",
			token:     "header." + base64.RawURLEncoding.EncodeToString([]byte("not json")) + ".sig",
			wantErrIn: "parsing JWT payload",
		},
		{
			name:      "scp missing job colon",
			token:     tokenWithPayload(t, map[string]string{"scp": "Actions.Results:onlywf"}),
			wantErrIn: "expected Actions.Results",
		},
		{
			name:      "no Actions.Results scope",
			token:     tokenWithPayload(t, map[string]string{"scp": "Foo:bar"}),
			wantErrIn: "does not contain Actions.Results scope",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run, job, err := artifact.ExtractBackendIDs(tt.token)
			if tt.wantErrIn != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErrIn)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantRun, run)
			assert.Equal(t, tt.wantJob, job)
		})
	}
}

func TestResultsOrigin(t *testing.T) {
	t.Run("valid URL returns scheme and host", func(t *testing.T) {
		origin, err := artifact.ResultsOrigin("https://results.example.com/path")
		require.NoError(t, err)
		assert.Equal(t, "https://results.example.com", origin)
	})

	t.Run("control character fails parse", func(t *testing.T) {
		_, err := artifact.ResultsOrigin("http://\x00bad")
		require.Error(t, err)
	})
}

func TestPostJSON_ErrorPaths(t *testing.T) {
	ctx := context.Background()

	t.Run("unmarshalable body", func(t *testing.T) {
		_, err := artifact.PostJSON(ctx, &http.Client{}, "http://localhost", "tok", make(chan int))
		require.Error(t, err)
	})

	t.Run("bad endpoint fails request build", func(t *testing.T) {
		_, err := artifact.PostJSON(ctx, &http.Client{}, "http://\x00", "tok", map[string]string{"a": "b"})
		require.Error(t, err)
	})

	t.Run("transport error", func(t *testing.T) {
		hc := &http.Client{Transport: errRoundTripper{}}
		_, err := artifact.PostJSON(ctx, hc, "http://example.test", "tok", map[string]string{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "POST")
	})

	t.Run("non-2xx status", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		t.Cleanup(srv.Close)
		_, err := artifact.PostJSON(ctx, srv.Client(), srv.URL, "tok", map[string]string{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "returned 500")
	})

	t.Run("undecodable response body", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, "not json")
		}))
		t.Cleanup(srv.Close)
		_, err := artifact.PostJSON(ctx, srv.Client(), srv.URL, "tok", map[string]string{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "decoding response")
	})

	t.Run("success decodes body", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, `{"k":"v"}`)
		}))
		t.Cleanup(srv.Close)
		out, err := artifact.PostJSON(ctx, srv.Client(), srv.URL, "tok", map[string]string{})
		require.NoError(t, err)
		assert.Equal(t, "v", out["k"])
	})
}

func TestPutBlob_ErrorPaths(t *testing.T) {
	ctx := context.Background()

	t.Run("bad endpoint fails request build", func(t *testing.T) {
		err := artifact.PutBlob(ctx, &http.Client{}, "http://\x00", []byte("x"))
		require.Error(t, err)
	})

	t.Run("transport error", func(t *testing.T) {
		hc := &http.Client{Transport: errRoundTripper{}}
		err := artifact.PutBlob(ctx, hc, "http://example.test", []byte("x"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "PUT")
	})

	t.Run("non-2xx status", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		t.Cleanup(srv.Close)
		err := artifact.PutBlob(ctx, srv.Client(), srv.URL, []byte("x"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "returned 500")
	})

	t.Run("success", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusCreated)
		}))
		t.Cleanup(srv.Close)
		require.NoError(t, artifact.PutBlob(ctx, srv.Client(), srv.URL, []byte("x")))
	})
}
