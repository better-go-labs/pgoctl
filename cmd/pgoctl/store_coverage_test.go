package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Better-Go-Labs/pgoctl/internal/store"
	"github.com/Better-Go-Labs/pgoctl/internal/store/storetest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestStoreFlagsKey covers key() validation success and failure.
func TestStoreFlagsKey(t *testing.T) {
	tests := []struct {
		name    string
		flags   storeFlags
		wantErr bool
	}{
		{name: "valid owner/name", flags: storeFlags{repo: "o/r", tagPrefix: "profile"}},
		{name: "repo without slash is invalid", flags: storeFlags{repo: "bad", tagPrefix: "profile"}, wantErr: true},
		{name: "empty prefix is invalid", flags: storeFlags{repo: "o/r", tagPrefix: ""}, wantErr: true},
		{name: "service with slash is invalid", flags: storeFlags{repo: "o/r", tagPrefix: "profile", service: "a/b"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := tt.flags.key()
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
		})
	}
}

// TestStoreFlagsToken covers the GITHUB_TOKEN precedence and GH_TOKEN fallback.
func TestStoreFlagsToken(t *testing.T) {
	tests := []struct {
		name      string
		githubTok string
		ghTok     string
		want      string
	}{
		{name: "GITHUB_TOKEN wins", githubTok: "gh-primary", ghTok: "gh-fallback", want: "gh-primary"},
		{name: "falls back to GH_TOKEN", githubTok: "", ghTok: "gh-fallback", want: "gh-fallback"},
		{name: "neither set returns empty", githubTok: "", ghTok: "", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GITHUB_TOKEN", tt.githubTok)
			t.Setenv("GH_TOKEN", tt.ghTok)
			var f storeFlags
			assert.Equal(t, tt.want, f.token())
		})
	}
}

// TestMakeStore covers backend selection, token/key errors and the unknown backend.
func TestMakeStore(t *testing.T) {
	tests := []struct {
		name    string
		backend string
		repo    string
		token   string
		wantErr bool
	}{
		{name: "github-release needs a token", backend: "github-release", repo: "o/r", wantErr: true},
		{name: "github-release with token builds", backend: "github-release", repo: "o/r", token: "tok"},
		{name: "ghrelease alias with token builds", backend: "ghrelease", repo: "o/r", token: "tok"},
		{name: "artifact builds without token", backend: "artifact", repo: "o/r"},
		{name: "unknown backend errors", backend: "bogus", repo: "o/r", token: "tok", wantErr: true},
		{name: "bad repo surfaces key error", backend: "artifact", repo: "bad", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// storeOverride is a global; ensure the switch is exercised, not bypassed.
			require.Nil(t, storeOverride)
			t.Setenv("GITHUB_TOKEN", tt.token)
			t.Setenv("GH_TOKEN", "")
			f := storeFlags{repo: tt.repo, tagPrefix: store.DefaultPrefix, storeBackend: tt.backend}
			s, err := f.makeStore()
			if tt.wantErr {
				require.Error(t, err)
				assert.Nil(t, s)
				return
			}
			require.NoError(t, err)
			assert.NotNil(t, s)
		})
	}
}

// TestResolvePublish covers each branch of the publish decision.
func TestResolvePublish(t *testing.T) {
	tests := []struct {
		name          string
		mode          string
		branch        string
		publishBranch string
		defaultBranch string
		want          bool
	}{
		{name: "non-collect never publishes", mode: "restore", branch: "main", defaultBranch: "main"},
		{name: "no publish or default branch is false", mode: "collect", branch: "main"},
		{name: "branch matches explicit publish branch", mode: "collect", branch: "main", publishBranch: "main", want: true},
		{name: "branch matches default branch", mode: "collect", branch: "main", defaultBranch: "main", want: true},
		{name: "branch does not match", mode: "collect", branch: "dev", defaultBranch: "main"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, resolvePublish(tt.mode, tt.branch, tt.publishBranch, tt.defaultBranch))
		})
	}
}

// TestDefaultRunID covers the empty-run and attempt-default branches.
func TestDefaultRunID(t *testing.T) {
	tests := []struct {
		name    string
		runID   string
		attempt string
		want    string
	}{
		{name: "no run id yields empty", runID: "", attempt: "7", want: ""},
		{name: "attempt defaults to 1", runID: "9900", attempt: "", want: "9900-1"},
		{name: "run and attempt combine", runID: "9900", attempt: "3", want: "9900-3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GITHUB_RUN_ID", tt.runID)
			t.Setenv("GITHUB_RUN_ATTEMPT", tt.attempt)
			assert.Equal(t, tt.want, defaultRunID())
		})
	}
}

// TestProfileMeta_BadData covers the pprof parse-error branch.
func TestProfileMeta_BadData(t *testing.T) {
	_, _, err := profileMeta([]byte("not a pprof profile"))
	require.Error(t, err)
}

// TestWriteTempThenRename covers the success path and the temp-create error.
func TestWriteTempThenRename(t *testing.T) {
	t.Run("writes and renames into an existing dir", func(t *testing.T) {
		dst := filepath.Join(t.TempDir(), "out.pgo")
		require.NoError(t, writeTempThenRename(dst, []byte("hello")))
		got, err := os.ReadFile(dst)
		require.NoError(t, err)
		assert.Equal(t, []byte("hello"), got)
	})
	t.Run("missing parent dir errors on temp create", func(t *testing.T) {
		err := writeTempThenRename("/no/such/dir/out.pgo", []byte("x"))
		require.Error(t, err)
	})
}

// TestStorePrune_BadFlagsAndSelection covers the exit-code-2 branches of prune.
func TestStorePrune_BadFlagsAndSelection(t *testing.T) {
	tests := []struct {
		name        string
		args        []string
		useOverride bool
	}{
		{name: "lookback below one", args: []string{"store", "prune", "--repo", "o/r", "--lookback-days", "0"}, useOverride: true},
		{name: "max-profiles below one", args: []string{"store", "prune", "--repo", "o/r", "--max-profiles", "0"}, useOverride: true},
		{name: "bad repo is a key error", args: []string{"store", "prune", "--repo", "bad"}, useOverride: true},
		{name: "bad today date", args: []string{"store", "prune", "--repo", "o/r", "--today", "nope"}, useOverride: true},
		{name: "unknown backend fails makeStore", args: []string{"store", "prune", "--store", "bogus", "--repo", "o/r"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.useOverride {
				withStore(t, storetest.NewMemory())
			}
			_, _, err := executeCmd(t, tt.args...)
			require.Error(t, err)
			code, ok := isExitError(err)
			require.True(t, ok, "expected exitError, got %T: %v", err, err)
			assert.Equal(t, 2, code)
		})
	}
}

// TestStorePrune_ListError covers the exit-1 runtime error when listing days fails.
func TestStorePrune_ListError(t *testing.T) {
	withStore(t, storetest.NewMemory(storetest.FailListDaysAt(1)))
	_, _, err := executeCmd(t, "store", "prune", "--repo", "o/r")
	require.Error(t, err)
	code, ok := isExitError(err)
	require.True(t, ok)
	assert.Equal(t, 1, code)
}

// TestStorePrune_Success publishes two in-window days and prunes the older one.
func TestStorePrune_Success(t *testing.T) {
	withStore(t, storetest.NewMemory())

	profileFile := writeTempFile(t, storetest.NewProfile(t, 100))
	for date, id := range map[string]string{"2026-05-01": "100-1", "2026-05-02": "200-1"} {
		_, _, err := executeCmd(t,
			"store", "publish",
			"--repo", "o/r",
			"--profile", profileFile,
			"--run-id", id,
			"--today", date,
			"--out", t.TempDir()+"/default.pgo",
		)
		require.NoError(t, err)
	}

	// max-profiles 1 forces the older in-window day out of the window.
	stdout, _, err := executeCmd(t,
		"store", "prune",
		"--repo", "o/r",
		"--today", "2026-05-02",
		"--lookback-days", "14",
		"--max-profiles", "1",
	)
	require.NoError(t, err)
	assert.Contains(t, stdout, "pruned:")
	assert.Contains(t, stdout, "2026-05-01")
}

// TestStoreRestore_SelectionErrors covers the key and makeStore exit-2 branches.
func TestStoreRestore_SelectionErrors(t *testing.T) {
	tests := []struct {
		name        string
		args        []string
		useOverride bool
	}{
		{name: "bad repo is a key error", args: []string{"store", "restore", "--repo", "bad"}, useOverride: true},
		{name: "unknown backend fails makeStore", args: []string{"store", "restore", "--store", "bogus", "--repo", "o/r"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.useOverride {
				withStore(t, storetest.NewMemory())
			}
			_, _, err := executeCmd(t, tt.args...)
			require.Error(t, err)
			code, ok := isExitError(err)
			require.True(t, ok, "expected exitError, got %T: %v", err, err)
			assert.Equal(t, 2, code)
		})
	}
}

// TestStoreExclude_SelectionAndParseErrors covers every exit-2 branch of exclude.
func TestStoreExclude_SelectionAndParseErrors(t *testing.T) {
	tests := []struct {
		name        string
		args        []string
		useOverride bool
	}{
		{name: "pairs and date are exclusive", args: []string{"store", "exclude", "--repo", "o/r", "--pairs", "2026-05-01:1-1", "--date", "2026-05-01"}, useOverride: true},
		{name: "bad repo is a key error", args: []string{"store", "exclude", "--repo", "bad", "--date", "2026-05-01", "--run", "1-1"}, useOverride: true},
		{name: "unknown backend fails makeStore", args: []string{"store", "exclude", "--store", "bogus", "--repo", "o/r", "--date", "2026-05-01", "--run", "1-1"}},
		{name: "pair without colon", args: []string{"store", "exclude", "--repo", "o/r", "--pairs", "2026-05-01"}, useOverride: true},
		{name: "pair with bad date", args: []string{"store", "exclude", "--repo", "o/r", "--pairs", "nope:1-1"}, useOverride: true},
		{name: "pair with bad run id", args: []string{"store", "exclude", "--repo", "o/r", "--pairs", "2026-05-01:bad"}, useOverride: true},
		{name: "missing date without pairs", args: []string{"store", "exclude", "--repo", "o/r", "--run", "1-1"}, useOverride: true},
		{name: "invalid run without pairs", args: []string{"store", "exclude", "--repo", "o/r", "--date", "2026-05-01", "--run", "bad"}, useOverride: true},
		{name: "bad date without pairs", args: []string{"store", "exclude", "--repo", "o/r", "--date", "nope", "--run", "1-1"}, useOverride: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.useOverride {
				withStore(t, storetest.NewMemory())
			}
			_, _, err := executeCmd(t, tt.args...)
			require.Error(t, err)
			code, ok := isExitError(err)
			require.True(t, ok, "expected exitError, got %T: %v", err, err)
			assert.Equal(t, 2, code)
		})
	}
}

// TestStoreExclude_AlreadyExcluded covers the exclude success and already-excluded paths.
func TestStoreExclude_AlreadyExcluded(t *testing.T) {
	withStore(t, storetest.NewMemory())

	profileFile := writeTempFile(t, storetest.NewProfile(t, 100))
	for _, id := range []string{"100-1", "200-1"} {
		_, _, err := executeCmd(t,
			"store", "publish",
			"--repo", "o/r",
			"--profile", profileFile,
			"--run-id", id,
			"--today", "2026-05-01",
			"--out", t.TempDir()+"/default.pgo",
		)
		require.NoError(t, err)
	}

	stdout, _, err := executeCmd(t,
		"store", "exclude",
		"--repo", "o/r",
		"--date", "2026-05-01",
		"--run", "100-1",
	)
	require.NoError(t, err)
	assert.Contains(t, stdout, "100-1")

	// Excluding the same run again reports it as already excluded.
	stdout, _, err = executeCmd(t,
		"store", "exclude",
		"--repo", "o/r",
		"--date", "2026-05-01",
		"--run", "100-1",
	)
	require.NoError(t, err)
	assert.Contains(t, stdout, "already excluded")
}

// TestStoreExclude_RuntimeError covers the exit-1 branch when Exclude fails.
func TestStoreExclude_RuntimeError(t *testing.T) {
	withStore(t, storetest.NewMemory(storetest.FailListNext()))
	_, _, err := executeCmd(t,
		"store", "exclude",
		"--repo", "o/r",
		"--date", "2026-05-01",
		"--run", "1-1",
	)
	require.Error(t, err)
	code, ok := isExitError(err)
	require.True(t, ok)
	assert.Equal(t, 1, code)
}

// TestStoreResolve_KeyError covers the exit-2 key error in resolve.
func TestStoreResolve_KeyError(t *testing.T) {
	_, _, err := executeCmd(t, "store", "resolve", "--repo", "bad")
	require.Error(t, err)
	code, ok := isExitError(err)
	require.True(t, ok)
	assert.Equal(t, 2, code)
}

// TestStoreResolve_MissingToken covers the exit-2 branch when the store cannot be built.
func TestStoreResolve_MissingToken(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{name: "github-release backend", args: []string{"store", "resolve", "--repo", "o/r"}},
		{name: "artifact backend resolving default branch", args: []string{"store", "resolve", "--store", "artifact", "--repo", "o/r", "--branch", "main"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GITHUB_TOKEN", "")
			t.Setenv("GH_TOKEN", "")
			_, _, err := executeCmd(t, tt.args...)
			require.Error(t, err)
			code, ok := isExitError(err)
			require.True(t, ok, "expected exitError, got %T: %v", err, err)
			assert.Equal(t, 2, code)
		})
	}
}

// TestStoreResolve_RepoError covers the exit-1 branch when the repo lookup fails.
func TestStoreResolve_RepoError(t *testing.T) {
	tests := []struct {
		name string
		args func(url string) []string
	}{
		{
			name: "github-release backend",
			args: func(url string) []string {
				return []string{"store", "resolve", "--repo", "o/r", "--api-url", url, "--branch", "main"}
			},
		},
		{
			name: "artifact backend resolving default branch",
			args: func(url string) []string {
				return []string{"store", "resolve", "--store", "artifact", "--repo", "o/r", "--api-url", url, "--branch", "main"}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GITHUB_TOKEN", "tok")
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusInternalServerError)
			}))
			t.Cleanup(srv.Close)

			_, stderr, err := executeCmd(t, tt.args(srv.URL)...)
			require.Error(t, err)
			code, ok := isExitError(err)
			require.True(t, ok, "expected exitError, got %T: %v", err, err)
			assert.Equal(t, 1, code)
			assert.Contains(t, stderr, "error:")
		})
	}
}

// TestStoreResolve_PublishBranchFallback covers the branch where --publish-branch
// is unset and pb falls back to info.DefaultBranch for the github-release backend.
func TestStoreResolve_PublishBranchFallback(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "tok")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"default_branch":"main","visibility":"private"}`))
	}))
	t.Cleanup(srv.Close)

	stdout, _, err := executeCmd(t,
		"store", "resolve",
		"--repo", "o/r",
		"--api-url", srv.URL,
		"--mode", "collect",
		"--branch", "main",
		// no --publish-branch: must fall back to DefaultBranch from API
	)
	require.NoError(t, err)
	assert.Contains(t, stdout, "publish=true")
}

// TestStorePublish_ExitTwoValidation covers the exit-2 paths in publish that
// fire after lookback/runID validation but before the store call.
func TestStorePublish_ExitTwoValidation(t *testing.T) {
	validProfile := writeTempFile(t, storetest.NewProfile(t, 100))
	badPprof := writeTempFile(t, []byte("not a pprof"))

	tests := []struct {
		name        string
		args        []string
		useOverride bool
	}{
		{
			name:        "max-profiles zero",
			args:        []string{"store", "publish", "--repo", "o/r", "--run-id", "1-1", "--max-profiles", "0", "--profile", "/dev/null"},
			useOverride: true,
		},
		{
			name:        "bad repo key error",
			args:        []string{"store", "publish", "--repo", "bad", "--run-id", "1-1", "--profile", "/dev/null"},
			useOverride: true,
		},
		{
			name:        "bad today date",
			args:        []string{"store", "publish", "--repo", "o/r", "--run-id", "1-1", "--profile", "/dev/null", "--today", "nope"},
			useOverride: true,
		},
		{
			name:        "profile file not found",
			args:        []string{"store", "publish", "--repo", "o/r", "--run-id", "1-1", "--profile", "/no/such/profile.pprof"},
			useOverride: true,
		},
		{
			name:        "bad pprof data",
			args:        []string{"store", "publish", "--repo", "o/r", "--run-id", "1-1", "--profile", badPprof},
			useOverride: true,
		},
		{
			name: "makeStore unknown backend",
			args: []string{"store", "publish", "--store", "bogus", "--repo", "o/r", "--run-id", "1-1", "--profile", validProfile},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.useOverride {
				withStore(t, storetest.NewMemory())
			}
			_, _, err := executeCmd(t, tt.args...)
			require.Error(t, err)
			code, ok := isExitError(err)
			require.True(t, ok)
			assert.Equal(t, 2, code)
		})
	}
}

// TestStorePublish_PruneErrWarning covers the PruneErr warning path in publish
// when pruning old days fails during a successful publish.
func TestStorePublish_PruneErrWarning(t *testing.T) {
	s := storetest.NewMemory()
	withStore(t, s)
	profileFile := writeTempFile(t, storetest.NewProfile(t, 100))

	for _, item := range []struct{ date, id string }{
		{"2026-05-01", "100-1"},
		{"2026-05-02", "200-1"},
	} {
		_, _, err := executeCmd(t,
			"store", "publish",
			"--repo", "o/r",
			"--profile", profileFile,
			"--run-id", item.id,
			"--today", item.date,
			"--max-profiles", "1",
			"--out", filepath.Join(t.TempDir(), "default.pgo"),
		)
		require.NoError(t, err)
	}

	storetest.Arm(s, storetest.FailDeleteDay())

	_, stderr, err := executeCmd(t,
		"store", "publish",
		"--repo", "o/r",
		"--profile", profileFile,
		"--run-id", "300-1",
		"--today", "2026-05-03",
		"--max-profiles", "1",
		"--out", filepath.Join(t.TempDir(), "default.pgo"),
	)
	require.NoError(t, err)
	assert.Contains(t, stderr, "::warning::prune:")
}

// TestStorePublish_WriteDefaultError covers the exit-1 when writing the merged
// default.pgo fails because the destination is a directory.
func TestStorePublish_WriteDefaultError(t *testing.T) {
	withStore(t, storetest.NewMemory())
	profileFile := writeTempFile(t, storetest.NewProfile(t, 100))

	_, _, err := executeCmd(t,
		"store", "publish",
		"--repo", "o/r",
		"--profile", profileFile,
		"--run-id", "1-1",
		"--out", t.TempDir(), // existing directory → rename fails
	)
	require.Error(t, err)
	code, ok := isExitError(err)
	require.True(t, ok)
	assert.Equal(t, 1, code)
}

// TestStoreRestore_GenericError covers the exit-1 path when store.Restore
// returns a non-ErrNoSnapshot error.
func TestStoreRestore_GenericError(t *testing.T) {
	s := storetest.NewMemory()
	withStore(t, s)
	storetest.Arm(s, storetest.FailListNext())

	_, stderr, err := executeCmd(t,
		"store", "restore",
		"--repo", "o/r",
		"--out", filepath.Join(t.TempDir(), "out.pgo"),
	)
	require.Error(t, err)
	code, ok := isExitError(err)
	require.True(t, ok)
	assert.Equal(t, 1, code)
	assert.Contains(t, stderr, "error:")
}

// TestStoreRestore_LegacyArtifact covers the legacy artifact fallback path
// when store.Restore returns ErrNoSnapshot and the store is an *artifact.Store
// with a configured legacy artifact name.
func TestStoreRestore_LegacyArtifact(t *testing.T) {
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	zf, err := zw.Create(store.AssetDefault)
	require.NoError(t, err)
	_, err = zf.Write([]byte("profile-bytes"))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	zipData := zipBuf.Bytes()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/zip") {
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(zipData)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("name") == "old-pgo" {
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"total_count": 1,
				"artifacts": []interface{}{map[string]interface{}{
					"id": int64(1), "name": "old-pgo",
					"expired":    false,
					"created_at": "2026-01-01T00:00:00Z",
				}},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"total_count": 0, "artifacts": []interface{}{},
		})
	}))
	t.Cleanup(srv.Close)

	outPath := filepath.Join(t.TempDir(), "restored.pgo")
	_, stderr, err := executeCmd(t,
		"store", "restore",
		"--store", "artifact",
		"--repo", "o/r",
		"--api-url", srv.URL,
		"--legacy-artifact", "old-pgo",
		"--out", outPath,
	)
	require.NoError(t, err)
	assert.Contains(t, stderr, "restored legacy artifact old-pgo")
}

// TestStoreRestore_WriteError covers the exit-1 when writing the restored
// profile fails because the destination is a directory.
func TestStoreRestore_WriteError(t *testing.T) {
	s := storetest.NewMemory()
	withStore(t, s)
	profileFile := writeTempFile(t, storetest.NewProfile(t, 100))

	_, _, err := executeCmd(t,
		"store", "publish",
		"--repo", "o/r",
		"--profile", profileFile,
		"--run-id", "1-1",
		"--out", filepath.Join(t.TempDir(), "default.pgo"),
	)
	require.NoError(t, err)

	_, _, err = executeCmd(t,
		"store", "restore",
		"--repo", "o/r",
		"--out", t.TempDir(), // existing directory → rename fails
	)
	require.Error(t, err)
	code, ok := isExitError(err)
	require.True(t, ok)
	assert.Equal(t, 1, code)
}

// TestStoreExclude_PruneErrWarning covers the PruneErr warning in exclude.
// The target day is published with maxProfiles=1; two more-recent days are added
// so the post-exclude prune (using the target's maxProfiles=1) must delete at
// least one day. FailDeleteDay injects an error on that deletion.
func TestStoreExclude_PruneErrWarning(t *testing.T) {
	s := storetest.NewMemory()
	withStore(t, s)
	profileFile := writeTempFile(t, storetest.NewProfile(t, 100))

	// Publish the target day with two runs (maxProfiles=1 goes into its manifest).
	for _, id := range []string{"100-1", "100-2"} {
		_, _, err := executeCmd(t,
			"store", "publish",
			"--repo", "o/r",
			"--profile", profileFile,
			"--run-id", id,
			"--today", "2026-11-20",
			"--max-profiles", "1",
			"--out", filepath.Join(t.TempDir(), "default.pgo"),
		)
		require.NoError(t, err)
	}

	// Add two more-recent days with a generous maxProfiles so they survive publish.
	for _, item := range []struct{ date, id string }{
		{"2026-11-21", "200-1"},
		{"2026-11-22", "300-1"},
	} {
		_, _, err := executeCmd(t,
			"store", "publish",
			"--repo", "o/r",
			"--profile", profileFile,
			"--run-id", item.id,
			"--today", item.date,
			"--max-profiles", "7",
			"--out", filepath.Join(t.TempDir(), "default.pgo"),
		)
		require.NoError(t, err)
	}

	storetest.Arm(s, storetest.FailDeleteDay())

	// Excluding 100-1 from "2026-11-20" triggers Prune with maxProfiles=1 from
	// the target's manifest. With 3 days in the store, Prune must delete at least
	// one; FailDeleteDay injects an error so result.PruneErr is set.
	_, stderr, err := executeCmd(t,
		"store", "exclude",
		"--repo", "o/r",
		"--date", "2026-11-20",
		"--run", "100-1",
	)
	require.NoError(t, err)
	assert.Contains(t, stderr, "::warning::prune:")
}

// TestWriteTempThenRename_RenameError covers the rename-fails path in
// writeTempThenRename when the destination is an existing directory.
func TestWriteTempThenRename_RenameError(t *testing.T) {
	err := writeTempThenRename(t.TempDir(), []byte("x"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "renaming temp file")
}
