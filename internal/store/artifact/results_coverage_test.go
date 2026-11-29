package artifact

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// errRoundTripper forces HTTP Do to fail so transport-error branches run.
type errRoundTripper struct{}

func (errRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, fmt.Errorf("transport boom")
}

// makeToken builds a JWT-shaped runtime token so extractBackendIDs succeeds.
func makeToken(wfRun, wfJob string) string {
	payload := map[string]interface{}{
		"scp": fmt.Sprintf("Actions.Results:%s:%s", wfRun, wfJob),
	}
	data, _ := json.Marshal(payload)
	encoded := base64.RawURLEncoding.EncodeToString(data)
	return "header." + encoded + ".sig"
}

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
		cfg := Config{RuntimeToken: "notajwt", ResultsURL: "http://localhost/results"}
		err := upload(ctx, cfg, &http.Client{}, "art", t.TempDir())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "extracting backend IDs")
	})

	t.Run("bad results URL fails origin parse", func(t *testing.T) {
		cfg := Config{RuntimeToken: token, ResultsURL: "http://\x00bad"}
		err := upload(ctx, cfg, &http.Client{}, "art", t.TempDir())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "parsing ResultsURL")
	})

	t.Run("CreateArtifact non-2xx", func(t *testing.T) {
		srv := newUploadServer(t, uploadStub{createStatus: http.StatusInternalServerError})
		cfg := Config{RuntimeToken: token, ResultsURL: srv.URL + "/results"}
		err := upload(ctx, cfg, srv.Client(), "art", stagingWithFile(t))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "CreateArtifact")
	})

	t.Run("CreateArtifact missing signed_upload_url", func(t *testing.T) {
		srv := newUploadServer(t, uploadStub{createRespJSON: `{"ok":true}`})
		cfg := Config{RuntimeToken: token, ResultsURL: srv.URL + "/results"}
		err := upload(ctx, cfg, srv.Client(), "art", stagingWithFile(t))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "no signed_upload_url")
	})

	t.Run("zipDir fails on missing staging dir", func(t *testing.T) {
		srv := newUploadServer(t, uploadStub{})
		cfg := Config{RuntimeToken: token, ResultsURL: srv.URL + "/results"}
		missing := filepath.Join(t.TempDir(), "does-not-exist")
		err := upload(ctx, cfg, srv.Client(), "art", missing)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "zipping staging dir")
	})

	t.Run("putBlob upload fails", func(t *testing.T) {
		srv := newUploadServer(t, uploadStub{putStatus: http.StatusInternalServerError})
		cfg := Config{RuntimeToken: token, ResultsURL: srv.URL + "/results"}
		err := upload(ctx, cfg, srv.Client(), "art", stagingWithFile(t))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "uploading artifact")
	})

	t.Run("FinalizeArtifact fails", func(t *testing.T) {
		srv := newUploadServer(t, uploadStub{finalizeStatus: http.StatusInternalServerError})
		cfg := Config{RuntimeToken: token, ResultsURL: srv.URL + "/results"}
		err := upload(ctx, cfg, srv.Client(), "art", stagingWithFile(t))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "FinalizeArtifact")
	})

	t.Run("full success", func(t *testing.T) {
		srv := newUploadServer(t, uploadStub{})
		cfg := Config{RuntimeToken: token, ResultsURL: srv.URL + "/results"}
		require.NoError(t, upload(ctx, cfg, srv.Client(), "art", stagingWithFile(t)))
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
			run, job, err := extractBackendIDs(tt.token)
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
		origin, err := resultsOrigin("https://results.example.com/path")
		require.NoError(t, err)
		assert.Equal(t, "https://results.example.com", origin)
	})

	t.Run("control character fails parse", func(t *testing.T) {
		_, err := resultsOrigin("http://\x00bad")
		require.Error(t, err)
	})
}

func TestPostJSON_ErrorPaths(t *testing.T) {
	ctx := context.Background()

	t.Run("unmarshalable body", func(t *testing.T) {
		_, err := postJSON(ctx, &http.Client{}, "http://localhost", "tok", make(chan int))
		require.Error(t, err)
	})

	t.Run("bad endpoint fails request build", func(t *testing.T) {
		_, err := postJSON(ctx, &http.Client{}, "http://\x00", "tok", map[string]string{"a": "b"})
		require.Error(t, err)
	})

	t.Run("transport error", func(t *testing.T) {
		hc := &http.Client{Transport: errRoundTripper{}}
		_, err := postJSON(ctx, hc, "http://example.test", "tok", map[string]string{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "POST")
	})

	t.Run("non-2xx status", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		t.Cleanup(srv.Close)
		_, err := postJSON(ctx, srv.Client(), srv.URL, "tok", map[string]string{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "returned 500")
	})

	t.Run("undecodable response body", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, "not json")
		}))
		t.Cleanup(srv.Close)
		_, err := postJSON(ctx, srv.Client(), srv.URL, "tok", map[string]string{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "decoding response")
	})

	t.Run("success decodes body", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, `{"k":"v"}`)
		}))
		t.Cleanup(srv.Close)
		out, err := postJSON(ctx, srv.Client(), srv.URL, "tok", map[string]string{})
		require.NoError(t, err)
		assert.Equal(t, "v", out["k"])
	})
}

func TestPutBlob_ErrorPaths(t *testing.T) {
	ctx := context.Background()

	t.Run("bad endpoint fails request build", func(t *testing.T) {
		err := putBlob(ctx, &http.Client{}, "http://\x00", []byte("x"))
		require.Error(t, err)
	})

	t.Run("transport error", func(t *testing.T) {
		hc := &http.Client{Transport: errRoundTripper{}}
		err := putBlob(ctx, hc, "http://example.test", []byte("x"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "PUT")
	})

	t.Run("non-2xx status", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		t.Cleanup(srv.Close)
		err := putBlob(ctx, srv.Client(), srv.URL, []byte("x"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "returned 500")
	})

	t.Run("success", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusCreated)
		}))
		t.Cleanup(srv.Close)
		require.NoError(t, putBlob(ctx, srv.Client(), srv.URL, []byte("x")))
	})
}
