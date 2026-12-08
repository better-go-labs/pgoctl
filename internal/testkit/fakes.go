package testkit

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gyanesh-m/declick/internal/domain"
)

// PresignRecord captures a single presign call made to InMemBlobStore.
type PresignRecord struct {
	Key    string
	Method string // "PUT" or "GET"
	TTL    time.Duration
}

// InMemBlobStore is an in-memory BlobStore fake that records every presign call.
// Use it to assert that exactly the right keys are signed for the right viewers.
type InMemBlobStore struct {
	mu      sync.Mutex
	records []PresignRecord
	objects map[string][]byte
}

// NewInMemBlobStore returns a ready InMemBlobStore.
func NewInMemBlobStore() *InMemBlobStore {
	return &InMemBlobStore{objects: make(map[string][]byte)}
}

// PresignPut records the call and returns a fake presigned URL.
func (b *InMemBlobStore) PresignPut(_ context.Context, key, _ string, _ int64, ttl time.Duration) (string, map[string]string, error) {
	b.mu.Lock()
	b.records = append(b.records, PresignRecord{Key: key, Method: "PUT", TTL: ttl})
	b.mu.Unlock()
	return "https://fake-r2.test/" + key, nil, nil
}

// PresignGet records the call and returns a fake presigned URL.
func (b *InMemBlobStore) PresignGet(_ context.Context, key string, ttl time.Duration) (string, error) {
	b.mu.Lock()
	b.records = append(b.records, PresignRecord{Key: key, Method: "GET", TTL: ttl})
	b.mu.Unlock()
	return "https://fake-r2.test/" + key + "?X-Signature=fake", nil
}

// Head returns a fake size and ETag; ErrNotFound if the key was not Put.
func (b *InMemBlobStore) Head(_ context.Context, key string) (int64, string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	data, ok := b.objects[key]
	if !ok {
		return 0, "", domain.ErrNotFound
	}
	return int64(len(data)), fmt.Sprintf("etag-%x", len(data)), nil
}

// Get returns the stored bytes for key; ErrNotFound if key was not Put.
func (b *InMemBlobStore) Get(_ context.Context, key string) (io.ReadCloser, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	data, ok := b.objects[key]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return io.NopCloser(strings.NewReader(string(data))), nil
}

// Put stores bytes under key; available for Head/Get in subsequent calls.
func (b *InMemBlobStore) Put(key string, data []byte) {
	b.mu.Lock()
	b.objects[key] = data
	b.mu.Unlock()
}

// PutObject stores data under key for internal worker use (domain.BlobStore).
func (b *InMemBlobStore) PutObject(_ context.Context, key, _ string, data []byte) error {
	b.mu.Lock()
	b.objects[key] = data
	b.mu.Unlock()
	return nil
}

// Records returns a snapshot of all recorded presign calls.
func (b *InMemBlobStore) Records() []PresignRecord {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]PresignRecord, len(b.records))
	copy(out, b.records)
	return out
}

// PresignedKeys returns the set of keys presigned with the given method.
func (b *InMemBlobStore) PresignedKeys(method string) map[string]struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make(map[string]struct{})
	for _, r := range b.records {
		if r.Method == method {
			out[r.Key] = struct{}{}
		}
	}
	return out
}

// FakeFaceEngine is a deterministic FaceEngine fake.
// Register fixture image bytes to known DetectedFace slices;
// any unregistered image returns an empty (zero-face) result.
type FakeFaceEngine struct {
	mu       sync.Mutex
	fixtures map[string][]domain.DetectedFace
}

// NewFakeFaceEngine returns a FakeFaceEngine with no fixtures registered.
func NewFakeFaceEngine() *FakeFaceEngine {
	return &FakeFaceEngine{fixtures: make(map[string][]domain.DetectedFace)}
}

// Register maps img bytes to the given detected faces.
func (f *FakeFaceEngine) Register(img []byte, faces []domain.DetectedFace) {
	f.mu.Lock()
	f.fixtures[string(img)] = faces
	f.mu.Unlock()
}

// DetectAndEmbed returns registered faces for img; nil slice for unknown images.
func (f *FakeFaceEngine) DetectAndEmbed(_ context.Context, img []byte) ([]domain.DetectedFace, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.fixtures[string(img)], nil
}

// FakeClock is a controllable Clock for deterministic time-based tests.
type FakeClock struct {
	mu  sync.Mutex
	now time.Time
}

// NewFakeClock returns a FakeClock fixed at t.
func NewFakeClock(t time.Time) *FakeClock {
	return &FakeClock{now: t}
}

// Now returns the current fake time.
func (c *FakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// Advance moves the fake clock forward by d.
func (c *FakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

// SeededIDGen produces deterministic UUIDs using a monotonic counter.
// UUIDs are unique within a test run but are not globally random.
type SeededIDGen struct {
	mu      sync.Mutex
	counter uint64
}

// NewSeededIDGen returns a SeededIDGen starting at 1.
func NewSeededIDGen() *SeededIDGen {
	return &SeededIDGen{}
}

// New returns the next deterministic UUID.
func (g *SeededIDGen) New() domain.UUID {
	g.mu.Lock()
	g.counter++
	n := g.counter
	g.mu.Unlock()
	var id domain.UUID
	id[8] = byte(n >> 56)
	id[9] = byte(n >> 48)
	id[10] = byte(n >> 40)
	id[11] = byte(n >> 32)
	id[12] = byte(n >> 24)
	id[13] = byte(n >> 16)
	id[14] = byte(n >> 8)
	id[15] = byte(n)
	return id
}

// InMemVectorIndex is an in-memory VectorIndex using brute-force cosine similarity.
// All embeddings must be L2-normalised; cosine_distance = 1 - dot_product.
type InMemVectorIndex struct {
	mu    sync.Mutex
	faces []domain.Face
}

// NewInMemVectorIndex returns an empty InMemVectorIndex.
func NewInMemVectorIndex() *InMemVectorIndex {
	return &InMemVectorIndex{}
}

// Upsert inserts or replaces faces in the index (matched by Face.ID).
func (v *InMemVectorIndex) Upsert(_ context.Context, faces []domain.Face) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, f := range faces {
		replaced := false
		for i, ex := range v.faces {
			if ex.ID == f.ID {
				v.faces[i] = f
				replaced = true
				break
			}
		}
		if !replaced {
			v.faces = append(v.faces, f)
		}
	}
	return nil
}

// Search returns at most k candidates within maxCosineDist, scoped to collectionID.
func (v *InMemVectorIndex) Search(_ context.Context, collectionID domain.UUID, q domain.Embedding, k int, maxCosineDist float32) ([]domain.Candidate, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	type scored struct {
		c    domain.Candidate
		dist float32
	}
	var hits []scored
	for _, f := range v.faces {
		if f.CollectionID != collectionID {
			continue
		}
		dist := cosineDist(q, f.Embedding)
		if dist <= maxCosineDist {
			hits = append(hits, scored{
				c:    domain.Candidate{FaceID: f.ID, ImageID: f.ImageID, Score: 1 - dist},
				dist: dist,
			})
		}
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].dist < hits[j].dist })
	if k > 0 && len(hits) > k {
		hits = hits[:k]
	}
	out := make([]domain.Candidate, len(hits))
	for i, h := range hits {
		out[i] = h.c
	}
	return out, nil
}

// FacesInCollection returns all faces stored for the given collection (test helper).
func (v *InMemVectorIndex) FacesInCollection(collectionID domain.UUID) []domain.Face {
	v.mu.Lock()
	defer v.mu.Unlock()
	var out []domain.Face
	for _, f := range v.faces {
		if f.CollectionID == collectionID {
			out = append(out, f)
		}
	}
	return out
}

// cosineDist computes 1 - dot(a, b) for two L2-normalised embeddings.
func cosineDist(a, b domain.Embedding) float32 {
	var dot float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
	}
	return float32(1 - dot)
}

// InMemQuotaLedger is an in-memory QuotaLedger with a per-subject byte cap.
type InMemQuotaLedger struct {
	mu           sync.Mutex
	cap          int64
	reserved     map[domain.UUID]int64
	settled      map[domain.UUID]int64
	reservations map[domain.UUID]domain.Reservation
	idgen        domain.IDGen
	clock        domain.Clock
}

// NewInMemQuotaLedger returns a ledger with the given per-subject cap.
func NewInMemQuotaLedger(capBytes int64, idgen domain.IDGen, clock domain.Clock) *InMemQuotaLedger {
	return &InMemQuotaLedger{
		cap:          capBytes,
		reserved:     make(map[domain.UUID]int64),
		settled:      make(map[domain.UUID]int64),
		reservations: make(map[domain.UUID]domain.Reservation),
		idgen:        idgen,
		clock:        clock,
	}
}

// Reserve creates a pending debit; returns ErrQuotaExceeded if cap would be breached.
func (l *InMemQuotaLedger) Reserve(_ context.Context, subject, collectionID domain.UUID, bytes int64) (domain.Reservation, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.reserved[subject]+l.settled[subject]+bytes > l.cap {
		return domain.Reservation{}, domain.ErrQuotaExceeded
	}
	l.reserved[subject] += bytes
	r := domain.Reservation{
		ID:           l.idgen.New(),
		Subject:      subject,
		CollectionID: collectionID,
		Bytes:        bytes,
		CreatedAt:    l.clock.Now(),
	}
	l.reservations[r.ID] = r
	return r, nil
}

// Commit trues-up the ledger with the real byte count; frees the reservation.
func (l *InMemQuotaLedger) Commit(_ context.Context, reservationID domain.UUID, realBytes int64) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	r, ok := l.reservations[reservationID]
	if !ok {
		return domain.ErrNotFound
	}
	l.reserved[r.Subject] -= r.Bytes
	l.settled[r.Subject] += realBytes
	delete(l.reservations, reservationID)
	return nil
}

// Expire sweeps reservations older than olderThan and returns the freed count.
func (l *InMemQuotaLedger) Expire(_ context.Context, olderThan time.Duration) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := l.clock.Now().Add(-olderThan)
	count := 0
	for id, r := range l.reservations {
		if r.CreatedAt.Before(cutoff) {
			l.reserved[r.Subject] -= r.Bytes
			delete(l.reservations, id)
			count++
		}
	}
	return count, nil
}

// TotalUsed returns the total reserved + settled bytes for a subject (test helper).
func (l *InMemQuotaLedger) TotalUsed(subject domain.UUID) int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.reserved[subject] + l.settled[subject]
}

// InMemStore is a thread-safe in-memory implementation of domain.Store.
// It is intended for unit tests only; it has no persistence across restarts.
type InMemStore struct {
	mu       sync.Mutex
	images   map[domain.UUID]domain.Image
	faces    map[domain.UUID]domain.Face
	progress map[domain.UUID]*inMemProgress
}

type inMemProgress struct {
	total     int
	processed int
}

// NewInMemStore returns a ready InMemStore.
func NewInMemStore() *InMemStore {
	return &InMemStore{
		images:   make(map[domain.UUID]domain.Image),
		faces:    make(map[domain.UUID]domain.Face),
		progress: make(map[domain.UUID]*inMemProgress),
	}
}

// InsertImage inserts a new image row; returns ErrDuplicate on conflict.
func (s *InMemStore) InsertImage(_ context.Context, img domain.Image) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.images[img.ID]; ok {
		return domain.ErrDuplicate
	}
	s.images[img.ID] = img
	p := s.getOrCreateProgress(img.CollectionID)
	p.total++
	return nil
}

// MarkUploaded transitions an image from pending to uploaded.
func (s *InMemStore) MarkUploaded(_ context.Context, imageID domain.UUID, realSize int64, etag string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	img, ok := s.images[imageID]
	if !ok {
		return domain.ErrNotFound
	}
	img.RealSize = realSize
	img.ContentHash = etag
	img.Status = domain.ImageStatusUploaded
	s.images[imageID] = img
	return nil
}

// GetImage returns the image row for the given ID.
func (s *InMemStore) GetImage(_ context.Context, imageID domain.UUID) (domain.Image, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	img, ok := s.images[imageID]
	if !ok {
		return domain.Image{}, domain.ErrNotFound
	}
	return img, nil
}

// GetImageByKey returns the image row with the given R2 key.
func (s *InMemStore) GetImageByKey(_ context.Context, r2Key string) (domain.Image, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, img := range s.images {
		if img.R2KeyOriginal == r2Key {
			return img, nil
		}
	}
	return domain.Image{}, domain.ErrNotFound
}

// GetImageByContentHash returns a visible image in the collection with the given hash.
func (s *InMemStore) GetImageByContentHash(_ context.Context, collectionID domain.UUID, hash string) (domain.Image, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, img := range s.images {
		if img.CollectionID == collectionID && img.ContentHash == hash && img.Status == domain.ImageStatusVisible {
			return img, nil
		}
	}
	return domain.Image{}, domain.ErrNotFound
}

// SetStatus updates the status of an image.
func (s *InMemStore) SetStatus(_ context.Context, imageID domain.UUID, status domain.ImageStatus) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	img, ok := s.images[imageID]
	if !ok {
		return domain.ErrNotFound
	}
	img.Status = status
	s.images[imageID] = img
	return nil
}

// MarkVisible sets status to visible and records the content-hash.
func (s *InMemStore) MarkVisible(_ context.Context, imageID domain.UUID, contentHash string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	img, ok := s.images[imageID]
	if !ok {
		return domain.ErrNotFound
	}
	img.Status = domain.ImageStatusVisible
	img.ContentHash = contentHash
	s.images[imageID] = img
	return nil
}

// SetThumbKey stores the thumbnail R2 key and pixel dimensions.
func (s *InMemStore) SetThumbKey(_ context.Context, imageID domain.UUID, thumbKey string, width, height int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	img, ok := s.images[imageID]
	if !ok {
		return domain.ErrNotFound
	}
	img.R2KeyThumb = thumbKey
	img.Width = width
	img.Height = height
	s.images[imageID] = img
	return nil
}

// InsertFaces writes face rows; upserts on Face.ID for idempotency.
func (s *InMemStore) InsertFaces(_ context.Context, faces []domain.Face) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range faces {
		s.faces[f.ID] = f
	}
	return nil
}

// SetViewerReference is a no-op stub; not needed for ingest tests.
func (*InMemStore) SetViewerReference(_ context.Context, _ domain.UUID, _ domain.Embedding) error {
	return nil
}

// InsertMatches is a no-op stub; not needed for ingest tests.
func (*InMemStore) InsertMatches(_ context.Context, _ []domain.ViewerMatch) error {
	return nil
}

// ListMatchedImages returns no rows; stub for ingest tests.
func (*InMemStore) ListMatchedImages(_ context.Context, _, _ domain.UUID, _ string, _ int) ([]domain.Image, string, error) {
	return nil, "", nil
}

// MigrateViewerToUser is a no-op stub; not needed for ingest tests.
func (*InMemStore) MigrateViewerToUser(_ context.Context, _, _ domain.UUID) error {
	return nil
}

// BumpIngestCounters increments images_processed for the collection.
func (s *InMemStore) BumpIngestCounters(_ context.Context, collectionID domain.UUID, delta int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.getOrCreateProgress(collectionID)
	p.processed += delta
	return nil
}

// GetProgress returns the ingest completion state for a collection.
func (s *InMemStore) GetProgress(_ context.Context, collectionID domain.UUID) (domain.Progress, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.getOrCreateProgress(collectionID)
	remaining := p.total - p.processed
	if remaining < 0 {
		remaining = 0
	}
	var percent float64
	if p.total > 0 {
		percent = float64(p.processed) / float64(p.total) * 100
	}
	return domain.Progress{
		Total:     p.total,
		Processed: p.processed,
		Remaining: remaining,
		Percent:   percent,
	}, nil
}

// FacesFor returns all stored faces for an image (test helper).
func (s *InMemStore) FacesFor(imageID domain.UUID) []domain.Face {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.Face
	for _, f := range s.faces {
		if f.ImageID == imageID {
			out = append(out, f)
		}
	}
	return out
}

// getOrCreateProgress returns the progress record for collectionID, creating it if absent.
// Caller must hold s.mu.
func (s *InMemStore) getOrCreateProgress(collectionID domain.UUID) *inMemProgress {
	if p, ok := s.progress[collectionID]; ok {
		return p
	}
	p := &inMemProgress{}
	s.progress[collectionID] = p
	return p
}

// InMemQueue is an in-memory Queue that records all enqueued IngestJobs.
type InMemQueue struct {
	mu   sync.Mutex
	jobs []domain.IngestJob
}

// NewInMemQueue returns a ready InMemQueue.
func NewInMemQueue() *InMemQueue {
	return &InMemQueue{}
}

// Enqueue appends the job to the in-memory queue.
func (q *InMemQueue) Enqueue(_ context.Context, job domain.IngestJob) error {
	q.mu.Lock()
	q.jobs = append(q.jobs, job)
	q.mu.Unlock()
	return nil
}

// Jobs returns a snapshot of all enqueued jobs (test helper).
func (q *InMemQueue) Jobs() []domain.IngestJob {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]domain.IngestJob, len(q.jobs))
	copy(out, q.jobs)
	return out
}

// InMemThumbnailer is a deterministic Thumbnailer fake for tests.
// It returns a fixed WebP stub for every input.
type InMemThumbnailer struct {
	mu       sync.Mutex
	fixtures map[string]thumbResult
}

type thumbResult struct {
	webp          []byte
	width, height int
	err           error
}

// NewInMemThumbnailer returns a Thumbnailer that returns a 1x1 stub by default.
func NewInMemThumbnailer() *InMemThumbnailer {
	return &InMemThumbnailer{fixtures: make(map[string]thumbResult)}
}

// Register maps img bytes to a fixed webp result.
func (t *InMemThumbnailer) Register(img []byte, webp []byte, w, h int, err error) {
	t.mu.Lock()
	t.fixtures[string(img)] = thumbResult{webp: webp, width: w, height: h, err: err}
	t.mu.Unlock()
}

// Make returns the registered result for img; a 1x1 stub for unregistered images.
func (t *InMemThumbnailer) Make(img []byte) ([]byte, int, int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if r, ok := t.fixtures[string(img)]; ok {
		return r.webp, r.width, r.height, r.err
	}
	return []byte("fake-webp"), 1, 1, nil
}
