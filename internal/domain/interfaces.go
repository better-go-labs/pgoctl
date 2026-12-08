package domain

import (
	"context"
	"io"
	"time"
)

// DetectedFace is a single face returned by the FaceEngine sidecar.
type DetectedFace struct {
	Box       BoundingBox
	Embedding Embedding
	Quality   float32
}

// Candidate is a nearest-neighbour search result from the VectorIndex.
type Candidate struct {
	FaceID  UUID
	ImageID UUID
	Score   float32 // 1 - cosine_distance; higher is closer
}

// IngestJob is the queue payload sent to the ingest worker.
type IngestJob struct {
	ImageID      UUID
	CollectionID UUID
	R2Key        string
}

// BlobStore handles object store operations against R2 (or MinIO in tests).
// All presigned URLs are scoped to a single key + method and carry a baked-in TTL.
// The server never proxies raw image bytes: clients upload directly to R2 via
// presigned PUT; workers pull via Get for internal processing only.
type BlobStore interface {
	// PresignPut returns a presigned POST URL and form fields for a size-capped upload.
	PresignPut(ctx context.Context, key, contentType string, maxBytes int64, ttl time.Duration) (url string, fields map[string]string, err error)
	// PresignGet returns a time-limited presigned GET URL for a single object key.
	PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error)
	// Head returns the object byte size and ETag without downloading bytes.
	Head(ctx context.Context, key string) (size int64, etag string, err error)
	// Get streams the object for internal worker use only; R2 egress is free.
	Get(ctx context.Context, key string) (io.ReadCloser, error)
}

// FaceEngine detects faces and returns 512-d L2-normalised embedding vectors.
// An empty result slice is valid (no face found) and is not an error.
type FaceEngine interface {
	// DetectAndEmbed returns all detected faces; empty slice means no face found.
	DetectAndEmbed(ctx context.Context, img []byte) ([]DetectedFace, error)
}

// VectorIndex is the NN search store (pgvector at LOW tier, Qdrant at HIGH tier).
// Every search is scoped to a single collection_id; faces from other collections
// must never surface (invariant G7).
type VectorIndex interface {
	// Upsert inserts or replaces the given face embeddings in the index.
	Upsert(ctx context.Context, faces []Face) error
	// Search returns at most k candidates within maxCosineDist of q, scoped to collectionID.
	Search(ctx context.Context, collectionID UUID, q Embedding, k int, maxCosineDist float32) ([]Candidate, error)
}

// QuotaLedger enforces the reserve-cap-reconcile quota cycle (invariant G4).
// Reserve creates a pending debit before a URL is minted; Commit trues-up from R2 truth.
type QuotaLedger interface {
	// Reserve creates a pending debit; returns ErrQuotaExceeded if the cap would be breached.
	Reserve(ctx context.Context, subject, collectionID UUID, bytes int64) (Reservation, error)
	// Commit trues-up the ledger with the real byte count after upload completes.
	Commit(ctx context.Context, reservationID UUID, realBytes int64) error
	// Expire sweeps reservations older than olderThan and returns the freed count.
	Expire(ctx context.Context, olderThan time.Duration) (int, error)
}

// RateLimiter enforces fixed-window or token-bucket per-key rate limits.
type RateLimiter interface {
	// Allow returns true if the caller is within the rate limit for key.
	Allow(ctx context.Context, key string, limit int, window time.Duration) (bool, error)
}

// Queue enqueues asynchronous background jobs for the ingest worker.
type Queue interface {
	// Enqueue adds an ingest job to the queue.
	Enqueue(ctx context.Context, job IngestJob) error
}

// Clock provides the current wall time, injectable for deterministic tests.
type Clock interface {
	// Now returns the current time.
	Now() time.Time
}

// IDGen produces new UUIDs, injectable for reproducible tests.
type IDGen interface {
	// New returns a new unique identifier.
	New() UUID
}

// Thumbnailer converts raw image bytes to WebP at a fixed longest-edge size.
type Thumbnailer interface {
	// Make decodes img, resizes to 320 px longest-edge, and returns WebP bytes.
	Make(img []byte) (webp []byte, w, h int, err error)
}
