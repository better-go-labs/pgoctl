// Package uploads handles upload intent creation and post-upload reconciliation.
package uploads

import (
	"context"
	"errors"
	"log/slog"

	"github.com/gyanesh-m/declick/internal/domain"
)

// Reconciler performs the post-upload reconciliation step (LLD L05).
// It is triggered by an R2 object-created event or by POST /uploads/:id/done.
type Reconciler struct {
	store   domain.Store
	storage domain.BlobStore
	quota   domain.QuotaLedger
	queue   domain.Queue
	log     *slog.Logger
}

// NewReconciler constructs a Reconciler with the given dependencies.
func NewReconciler(
	store domain.Store,
	storage domain.BlobStore,
	quota domain.QuotaLedger,
	queue domain.Queue,
	log *slog.Logger,
) *Reconciler {
	return &Reconciler{
		store:   store,
		storage: storage,
		quota:   quota,
		queue:   queue,
		log:     log,
	}
}

// Reconcile processes a completed upload identified by r2Key.
// reservationID is the pending quota debit created when the upload URL was minted.
// The call is idempotent: re-delivering the same event produces the same result.
func (r *Reconciler) Reconcile(ctx context.Context, r2Key string, reservationID domain.UUID) error {
	img, err := r.store.GetImageByKey(ctx, r2Key)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			r.log.WarnContext(ctx, "reconcile: orphan key; dropping", "key", r2Key)
			return nil
		}
		return err
	}

	realSize, etag, err := r.storage.Head(ctx, r2Key)
	if err != nil {
		return err
	}

	if err = r.quota.Commit(ctx, reservationID, realSize); err != nil && !errors.Is(err, domain.ErrNotFound) {
		// ErrNotFound means the reservation was already committed (idempotent re-delivery).
		return err
	}

	if err = r.store.MarkUploaded(ctx, img.ID, realSize, etag); err != nil && !errors.Is(err, domain.ErrNotFound) {
		return err
	}

	return r.queue.Enqueue(ctx, domain.IngestJob{
		ImageID:      img.ID,
		CollectionID: img.CollectionID,
		R2Key:        r2Key,
	})
}
