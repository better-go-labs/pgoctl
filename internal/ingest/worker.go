// Package ingest implements the image ingest worker (LLD L05).
package ingest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"

	"github.com/gyanesh-m/declick/internal/domain"
)

// Processor runs the ingest pipeline for a single image (LLD L05, invariant G5).
// Every step is idempotent: re-delivering the same IngestJob is safe.
type Processor struct {
	store   domain.Store
	storage domain.BlobStore
	thumbs  domain.Thumbnailer
	engine  domain.FaceEngine
	vector  domain.VectorIndex
	idgen   domain.IDGen
	log     *slog.Logger
}

// NewProcessor constructs a Processor with the given dependencies.
func NewProcessor(
	store domain.Store,
	storage domain.BlobStore,
	thumbs domain.Thumbnailer,
	engine domain.FaceEngine,
	vector domain.VectorIndex,
	idgen domain.IDGen,
	log *slog.Logger,
) *Processor {
	return &Processor{
		store:   store,
		storage: storage,
		thumbs:  thumbs,
		engine:  engine,
		vector:  vector,
		idgen:   idgen,
		log:     log,
	}
}

// Process runs the full ingest pipeline for job. It is safe to call multiple
// times with the same job: if the image is already visible it returns nil
// immediately (G5 at-least-once dedupe).
//
// Retry policy (caller responsibility):
//   - storage.Get, thumbs.Make, faceengine.DetectAndEmbed: retryable.
//   - magic-byte failure, content-hash duplicate: terminal (no retry).
//   - dead-letter after 5 attempts.
func (p *Processor) Process(ctx context.Context, job domain.IngestJob) error {
	img, err := p.store.GetImage(ctx, job.ImageID)
	if err != nil {
		return fmt.Errorf("ingest: get image: %w", err)
	}
	if img.Status == domain.ImageStatusVisible {
		return nil // already processed; idempotent no-op (G5)
	}

	rc, err := p.storage.Get(ctx, job.R2Key)
	if err != nil {
		return fmt.Errorf("ingest: storage.Get: %w", err)
	}
	defer func() { _ = rc.Close() }()

	imgBytes, err := io.ReadAll(rc)
	if err != nil {
		return fmt.Errorf("ingest: read bytes: %w", err)
	}

	if err = validateMagicBytes(imgBytes); err != nil {
		p.log.WarnContext(ctx, "ingest: invalid magic bytes; rejecting", "image_id", job.ImageID, "key", job.R2Key)
		if setErr := p.store.SetStatus(ctx, job.ImageID, domain.ImageStatusRejected); setErr != nil {
			p.log.ErrorContext(ctx, "ingest: set rejected status failed", "image_id", job.ImageID, "err", setErr)
		}
		return nil // terminal: no retry
	}

	contentHash := computeHash(imgBytes)
	_, dupErr := p.store.GetImageByContentHash(ctx, job.CollectionID, contentHash)
	if dupErr == nil {
		// A visible image with the same hash already exists in this collection.
		p.log.WarnContext(ctx, "ingest: content-hash duplicate; rejecting", "image_id", job.ImageID, "hash", contentHash)
		if setErr := p.store.SetStatus(ctx, job.ImageID, domain.ImageStatusRejected); setErr != nil {
			p.log.ErrorContext(ctx, "ingest: set rejected status failed", "image_id", job.ImageID, "err", setErr)
		}
		return domain.ErrDuplicate // terminal: no retry
	}
	if !errors.Is(dupErr, domain.ErrNotFound) {
		return fmt.Errorf("ingest: content-hash lookup: %w", dupErr)
	}

	webp, w, h, err := p.thumbs.Make(imgBytes)
	if err != nil {
		return fmt.Errorf("ingest: thumbs.Make: %w", err) // retryable
	}

	thumbKey := thumbR2Key(job.R2Key)
	if err = p.storage.PutObject(ctx, thumbKey, "image/webp", webp); err != nil {
		return fmt.Errorf("ingest: put thumb: %w", err) // retryable
	}

	if err = p.store.SetThumbKey(ctx, job.ImageID, thumbKey, w, h); err != nil {
		return fmt.Errorf("ingest: set thumb key: %w", err)
	}

	faces, err := p.engine.DetectAndEmbed(ctx, imgBytes)
	if err != nil {
		return fmt.Errorf("ingest: detect and embed: %w", err) // retryable
	}

	domainFaces := make([]domain.Face, 0, len(faces))
	for _, df := range faces {
		domainFaces = append(domainFaces, domain.Face{
			ID:           p.idgen.New(),
			ImageID:      job.ImageID,
			CollectionID: job.CollectionID,
			Box:          df.Box,
			Embedding:    df.Embedding,
			Quality:      df.Quality,
		})
	}

	// InsertFaces + vector.Upsert in sequence; both are idempotent on re-delivery.
	if err = p.store.InsertFaces(ctx, domainFaces); err != nil {
		return fmt.Errorf("ingest: insert faces: %w", err)
	}
	if len(domainFaces) > 0 {
		if err = p.vector.Upsert(ctx, domainFaces); err != nil {
			return fmt.Errorf("ingest: vector upsert: %w", err) // retryable
		}
	}

	if err = p.store.MarkVisible(ctx, job.ImageID, contentHash); err != nil {
		return fmt.Errorf("ingest: mark visible: %w", err)
	}
	if err = p.store.BumpIngestCounters(ctx, job.CollectionID, 1); err != nil {
		return fmt.Errorf("ingest: bump counters: %w", err)
	}

	return nil
}

// validateMagicBytes checks that data begins with a recognised image header.
// Supported: JPEG, PNG, WebP, HEIC (via ftyp box).
func validateMagicBytes(data []byte) error {
	if len(data) < 12 {
		return domain.ErrUnsupported
	}
	switch {
	case data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF:
		return nil // JPEG
	case bytes.HasPrefix(data, []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}):
		return nil // PNG
	case bytes.HasPrefix(data, []byte("RIFF")) && len(data) >= 12 && bytes.Equal(data[8:12], []byte("WEBP")):
		return nil // WebP
	case len(data) >= 12 && bytes.Equal(data[4:8], []byte("ftyp")):
		return nil // HEIC / AVIF (ISO BMFF container)
	}
	return domain.ErrUnsupported
}

// computeHash returns the hex-encoded SHA-256 of data.
func computeHash(data []byte) string {
	sum := sha256.Sum256(data)
	return fmt.Sprintf("%x", sum)
}

// thumbR2Key derives the thumbnail R2 key from the original key.
// e.g. "originals/col/img.jpg" -> "thumbs/col/img.webp"
func thumbR2Key(originalKey string) string {
	// Replace "originals/" prefix with "thumbs/" and strip the extension.
	const origPrefix = "originals/"
	const thumbPrefix = "thumbs/"
	if len(originalKey) > len(origPrefix) && originalKey[:len(origPrefix)] == origPrefix {
		base := originalKey[len(origPrefix):]
		// Strip last extension.
		for i := len(base) - 1; i >= 0; i-- {
			if base[i] == '.' {
				return thumbPrefix + base[:i] + ".webp"
			}
		}
		return thumbPrefix + base + ".webp"
	}
	return thumbPrefix + originalKey + ".webp"
}
