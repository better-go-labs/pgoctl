// This in-package test drives the Memory option seams and NewProfileAt directly.
// The external storetest_test.go covers the contract and the not-found branches;
// these cases reach the Fail*/Arm/BeforeList/HideRunAssets paths that only other
// packages exercise indirectly, and assert the injected error itself.
package storetest

import (
	"bytes"
	"context"
	"io"
	"testing"
	"time"

	"github.com/Better-Go-Labs/pgoctl/internal/store"
	"github.com/google/pprof/profile"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var testKey = store.Key{Repo: "o/r", Prefix: "profile"}

// seedDay opens a draft day and returns its handle, so the fail-injection tests
// share one setup before they Arm a failure.
func seedDay(t *testing.T, s store.Store) store.Day {
	t.Helper()
	date, err := store.ParseDate("2026-01-01")
	require.NoError(t, err)
	d, err := s.BeginDay(context.Background(), testKey, date, 0)
	require.NoError(t, err)
	return d
}

func TestBeforeListHookRuns(t *testing.T) {
	var calls []int
	s := NewMemory(BeforeList(func(call int) { calls = append(calls, call) }))

	_, err := s.ListDays(context.Background(), testKey)
	require.NoError(t, err)
	_, err = s.ListDays(context.Background(), testKey)
	require.NoError(t, err)

	// The hook sees each call numbered from 1, so a test can act on a chosen call.
	assert.Equal(t, []int{1, 2}, calls)
}

func TestFailListDaysAt(t *testing.T) {
	s := NewMemory(FailListDaysAt(2))

	_, err := s.ListDays(context.Background(), testKey)
	require.NoError(t, err, "only the chosen call fails")

	_, err = s.ListDays(context.Background(), testKey)
	require.ErrorIs(t, err, errInjected)
}

func TestFailListNextArmed(t *testing.T) {
	s := NewMemory()

	// Arm injects the failure after a successful setup rather than at construction.
	Arm(s, FailListNext())
	_, err := s.ListDays(context.Background(), testKey)
	require.ErrorIs(t, err, errInjected)

	_, err = s.ListDays(context.Background(), testKey)
	require.NoError(t, err, "FailListNext fires exactly once")
}

func TestReadAssetHardError(t *testing.T) {
	ctx := context.Background()
	s := NewMemory()
	d := seedDay(t, s)
	require.NoError(t, s.PutAsset(ctx, d, store.AssetDaily, bytes.NewReader([]byte("x"))))

	Arm(s, FailReadErr(store.AssetDaily))
	_, err := s.ReadAsset(ctx, d, store.AssetDaily)
	require.ErrorIs(t, err, errInjected)
	// The hard-read branch must not masquerade as a missing asset, so flows
	// propagate it instead of skipping.
	require.NotErrorIs(t, err, store.ErrNotFound)

	rc, err := s.ReadAsset(ctx, d, store.AssetDaily)
	require.NoError(t, err, "hard read fails exactly once")
	require.NoError(t, rc.Close())
}

func TestFailWrite(t *testing.T) {
	ctx := context.Background()
	s := NewMemory()
	d := seedDay(t, s)

	Arm(s, FailWrite(store.AssetDaily))
	err := s.PutAsset(ctx, d, store.AssetDaily, bytes.NewReader([]byte("x")))
	require.ErrorIs(t, err, errInjected)

	require.NoError(t, s.PutAsset(ctx, d, store.AssetDaily, bytes.NewReader([]byte("x"))),
		"write fails exactly once")
}

func TestFailPublish(t *testing.T) {
	ctx := context.Background()
	s := NewMemory()
	d := seedDay(t, s)

	Arm(s, FailPublish())
	require.ErrorIs(t, s.Publish(ctx, d), errInjected)
	require.NoError(t, s.Publish(ctx, d), "publish fails exactly once")
}

func TestFailBeginDay(t *testing.T) {
	s := NewMemory(FailBeginDay())
	date, err := store.ParseDate("2026-01-01")
	require.NoError(t, err)

	_, err = s.BeginDay(context.Background(), testKey, date, 0)
	require.ErrorIs(t, err, errInjected)

	_, err = s.BeginDay(context.Background(), testKey, date, 0)
	require.NoError(t, err, "BeginDay fails exactly once")
}

func TestFailDeleteDay(t *testing.T) {
	ctx := context.Background()
	s := NewMemory()
	d := seedDay(t, s)

	Arm(s, FailDeleteDay())
	require.ErrorIs(t, s.DeleteDay(ctx, d), errInjected)
	require.NoError(t, s.DeleteDay(ctx, d), "DeleteDay fails exactly once")
}

func TestDeleteAssetNonImmutable(t *testing.T) {
	ctx := context.Background()
	s := NewMemory()
	d := seedDay(t, s)
	require.NoError(t, s.PutAsset(ctx, d, store.AssetDaily, bytes.NewReader([]byte("x"))))

	require.NoError(t, s.DeleteAsset(ctx, d, store.AssetDaily))
	_, err := s.ReadAsset(ctx, d, store.AssetDaily)
	require.ErrorIs(t, err, store.ErrNotFound, "deleted asset is gone")
}

func TestHideRunAssets(t *testing.T) {
	ctx := context.Background()
	s := NewMemory(HideRunAssets())
	d := seedDay(t, s)
	runAsset := store.RunAsset("1-1")
	require.NoError(t, s.PutAsset(ctx, d, runAsset, bytes.NewReader([]byte("run"))))
	require.NoError(t, s.PutAsset(ctx, d, store.AssetDaily, bytes.NewReader([]byte("daily"))))

	days, err := s.ListDays(ctx, testKey)
	require.NoError(t, err)
	require.Len(t, days, 1)
	assert.True(t, days[0].Has(store.AssetDaily), "non-run assets stay listed")
	assert.False(t, days[0].Has(runAsset), "run assets are dropped from the listing")

	// ReadAsset still serves the hidden run file, so flows copy runs forward from
	// the manifest rather than from the listing.
	rc, err := s.ReadAsset(ctx, days[0], runAsset)
	require.NoError(t, err)
	defer func() { _ = rc.Close() }()
	got, err := io.ReadAll(rc)
	require.NoError(t, err)
	assert.Equal(t, []byte("run"), got)
}

func TestNewProfileAtStampsTimeNanos(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	stamped, err := profile.ParseData(NewProfileAt(t, 100, at))
	require.NoError(t, err)
	assert.Equal(t, at.UnixNano(), stamped.TimeNanos)

	// A zero at leaves TimeNanos unset so merge weighting uses the capture time.
	zero, err := profile.ParseData(NewProfile(t, 100))
	require.NoError(t, err)
	assert.Zero(t, zero.TimeNanos)
}

// nopStore is a non-memory Store so Arm's type-assertion guard is exercised.
type nopStore struct{}

func (nopStore) ListDays(context.Context, store.Key) ([]store.Day, error) { return nil, nil }
func (nopStore) ReadAsset(context.Context, store.Day, string) (io.ReadCloser, error) {
	return nil, nil
}
func (nopStore) BeginDay(context.Context, store.Key, store.Date, int) (store.Day, error) {
	return store.Day{}, nil
}
func (nopStore) PutAsset(context.Context, store.Day, string, io.Reader) error { return nil }
func (nopStore) DeleteAsset(context.Context, store.Day, string) error         { return nil }
func (nopStore) Publish(context.Context, store.Day) error                     { return nil }
func (nopStore) DeleteDay(context.Context, store.Day) error                   { return nil }

func TestArmNonMemoryIsNoop(t *testing.T) {
	// Arm silently ignores a store it did not build, so a backend other than
	// Memory can be passed without a panic.
	require.NotPanics(t, func() { Arm(nopStore{}, FailPublish()) })
}
