package ingest_test

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"testing"

	"github.com/gyanesh-m/declick/internal/domain"
	"github.com/gyanesh-m/declick/internal/ingest"
	"github.com/gyanesh-m/declick/internal/testkit"
)

// jpegMagic is a minimal valid JPEG magic header for test images.
var jpegMagic = []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 0x4A, 0x46, 0x49, 0x46, 0x00, 0x01}

// notImageBytes is data that fails magic byte validation.
var notImageBytes = []byte("not-an-image-at-all-data-padding")

func newTestProcessor(
	store domain.Store,
	blob *testkit.InMemBlobStore,
	thumbs *testkit.InMemThumbnailer,
	engine *testkit.FakeFaceEngine,
	vector domain.VectorIndex,
	idgen domain.IDGen,
) *ingest.Processor {
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	return ingest.NewProcessor(store, blob, thumbs, engine, vector, idgen, log)
}

// makeUploadedImage inserts an image with status=uploaded into the store and
// puts imgBytes into the blob store under r2Key.
func makeUploadedImage(
	ctx context.Context,
	t *testing.T,
	store *testkit.InMemStore,
	blob *testkit.InMemBlobStore,
	imgID, colID domain.UUID,
	r2Key string,
	imgBytes []byte,
) {
	t.Helper()
	img := domain.Image{
		ID:            imgID,
		CollectionID:  colID,
		Status:        domain.ImageStatusUploaded,
		R2KeyOriginal: r2Key,
		RealSize:      int64(len(imgBytes)),
	}
	if err := store.InsertImage(ctx, img); err != nil {
		t.Fatalf("setup InsertImage: %v", err)
	}
	blob.Put(r2Key, imgBytes)
}

// TestProcess_G5_IdempotentRedelivery verifies that processing the same job twice
// leaves exactly one face in the vector index and bumps processed counter once (G5).
func TestProcess_G5_IdempotentRedelivery(t *testing.T) {
	ctx := context.Background()
	idgen := testkit.NewSeededIDGen()

	store := testkit.NewInMemStore()
	blob := testkit.NewInMemBlobStore()
	thumbs := testkit.NewInMemThumbnailer()
	engine := testkit.NewFakeFaceEngine()
	vector := testkit.NewInMemVectorIndex()

	colID := idgen.New()
	imgID := idgen.New()
	const r2Key = "originals/col/face.jpg"

	imgBytes := append(append([]byte{}, jpegMagic...), testkit.GoldenImageBytes(10)...)
	engine.Register(imgBytes, []domain.DetectedFace{
		{Embedding: testkit.GoldenEmbedding(testkit.PersonAlice), Quality: 0.9},
	})
	makeUploadedImage(ctx, t, store, blob, imgID, colID, r2Key, imgBytes)

	proc := newTestProcessor(store, blob, thumbs, engine, vector, idgen)

	// First processing.
	if err := proc.Process(ctx, domain.IngestJob{ImageID: imgID, CollectionID: colID, R2Key: r2Key}); err != nil {
		t.Fatalf("first Process: %v", err)
	}

	// Verify visible after first run.
	img, err := store.GetImage(ctx, imgID)
	if err != nil {
		t.Fatalf("GetImage: %v", err)
	}
	if img.Status != domain.ImageStatusVisible {
		t.Fatalf("expected visible after first process, got %q", img.Status)
	}

	// Second delivery (G5: must be a no-op).
	if err = proc.Process(ctx, domain.IngestJob{ImageID: imgID, CollectionID: colID, R2Key: r2Key}); err != nil {
		t.Fatalf("second Process: %v", err)
	}

	// G5: exactly one face in the vector index (not two).
	faces := vector.FacesInCollection(colID)
	if len(faces) != 1 {
		t.Errorf("G5: expected 1 face after idempotent redelivery, got %d", len(faces))
	}

	// G5: progress counter bumped exactly once.
	prog, err := store.GetProgress(ctx, colID)
	if err != nil {
		t.Fatalf("GetProgress: %v", err)
	}
	if prog.Processed != 1 {
		t.Errorf("G5: expected processed=1, got %d", prog.Processed)
	}
}

// TestProcess_OrphanDrop verifies that Process returns ErrNotFound when the image
// row does not exist (indicates the job was delivered for a non-existent image).
func TestProcess_OrphanDrop(t *testing.T) {
	ctx := context.Background()
	idgen := testkit.NewSeededIDGen()

	store := testkit.NewInMemStore()
	blob := testkit.NewInMemBlobStore()

	proc := newTestProcessor(store, blob, testkit.NewInMemThumbnailer(), testkit.NewFakeFaceEngine(), testkit.NewInMemVectorIndex(), idgen)

	err := proc.Process(ctx, domain.IngestJob{
		ImageID:      idgen.New(),
		CollectionID: idgen.New(),
		R2Key:        "originals/col/missing.jpg",
	})
	if !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("expected ErrNotFound for missing image row, got %v", err)
	}
}

// TestProcess_RejectInvalidMagicBytes verifies that an image with invalid magic
// bytes is set to rejected status and Process returns nil (no retry, terminal).
func TestProcess_RejectInvalidMagicBytes(t *testing.T) {
	ctx := context.Background()
	idgen := testkit.NewSeededIDGen()

	store := testkit.NewInMemStore()
	blob := testkit.NewInMemBlobStore()

	colID := idgen.New()
	imgID := idgen.New()
	const r2Key = "originals/col/bad.txt"
	makeUploadedImage(ctx, t, store, blob, imgID, colID, r2Key, notImageBytes)

	proc := newTestProcessor(store, blob, testkit.NewInMemThumbnailer(), testkit.NewFakeFaceEngine(), testkit.NewInMemVectorIndex(), idgen)

	// Process should return nil (terminal; no retry).
	if err := proc.Process(ctx, domain.IngestJob{ImageID: imgID, CollectionID: colID, R2Key: r2Key}); err != nil {
		t.Fatalf("expected nil for terminal magic-byte failure, got %v", err)
	}

	img, err := store.GetImage(ctx, imgID)
	if err != nil {
		t.Fatalf("GetImage: %v", err)
	}
	if img.Status != domain.ImageStatusRejected {
		t.Errorf("expected status rejected, got %q", img.Status)
	}
}

// TestProcess_ContentHashDedupe verifies that a second image with the same bytes
// is rejected as ErrDuplicate (terminal), leaving the original visible.
func TestProcess_ContentHashDedupe(t *testing.T) {
	ctx := context.Background()
	idgen := testkit.NewSeededIDGen()

	store := testkit.NewInMemStore()
	blob := testkit.NewInMemBlobStore()
	thumbs := testkit.NewInMemThumbnailer()
	engine := testkit.NewFakeFaceEngine()
	vector := testkit.NewInMemVectorIndex()

	colID := idgen.New()
	img1ID := idgen.New()
	img2ID := idgen.New()
	imgBytes := append(append([]byte{}, jpegMagic...), testkit.GoldenImageBytes(5)...)

	makeUploadedImage(ctx, t, store, blob, img1ID, colID, "originals/col/orig.jpg", imgBytes)
	makeUploadedImage(ctx, t, store, blob, img2ID, colID, "originals/col/dup.jpg", imgBytes) // same content

	proc := newTestProcessor(store, blob, thumbs, engine, vector, idgen)

	// Process first image successfully.
	if err := proc.Process(ctx, domain.IngestJob{ImageID: img1ID, CollectionID: colID, R2Key: "originals/col/orig.jpg"}); err != nil {
		t.Fatalf("first image Process: %v", err)
	}

	// Process duplicate: must return ErrDuplicate (terminal).
	err := proc.Process(ctx, domain.IngestJob{ImageID: img2ID, CollectionID: colID, R2Key: "originals/col/dup.jpg"})
	if !errors.Is(err, domain.ErrDuplicate) {
		t.Fatalf("expected ErrDuplicate for content-hash dup, got %v", err)
	}

	// Duplicate image must be rejected.
	dup, getErr := store.GetImage(ctx, img2ID)
	if getErr != nil {
		t.Fatalf("GetImage dup: %v", getErr)
	}
	if dup.Status != domain.ImageStatusRejected {
		t.Errorf("expected dup status rejected, got %q", dup.Status)
	}
}

// TestProcess_EmptyFacesStillVisible verifies that an image with no detectable
// faces still becomes visible (G5: empty faces is a valid terminal state).
func TestProcess_EmptyFacesStillVisible(t *testing.T) {
	ctx := context.Background()
	idgen := testkit.NewSeededIDGen()

	store := testkit.NewInMemStore()
	blob := testkit.NewInMemBlobStore()
	thumbs := testkit.NewInMemThumbnailer()
	engine := testkit.NewFakeFaceEngine() // returns empty slice for unregistered images
	vector := testkit.NewInMemVectorIndex()

	colID := idgen.New()
	imgID := idgen.New()
	imgBytes := append(append([]byte{}, jpegMagic...), testkit.GoldenImageBytes(99)...)
	// Do NOT register imgBytes with engine -> DetectAndEmbed returns empty slice.
	makeUploadedImage(ctx, t, store, blob, imgID, colID, "originals/col/noface.jpg", imgBytes)

	proc := newTestProcessor(store, blob, thumbs, engine, vector, idgen)

	if err := proc.Process(ctx, domain.IngestJob{ImageID: imgID, CollectionID: colID, R2Key: "originals/col/noface.jpg"}); err != nil {
		t.Fatalf("Process empty-face image: %v", err)
	}

	img, err := store.GetImage(ctx, imgID)
	if err != nil {
		t.Fatalf("GetImage: %v", err)
	}
	if img.Status != domain.ImageStatusVisible {
		t.Errorf("expected visible for empty-face image, got %q", img.Status)
	}

	// No faces in vector index.
	faces := vector.FacesInCollection(colID)
	if len(faces) != 0 {
		t.Errorf("expected 0 faces for empty-face image, got %d", len(faces))
	}

	prog, err := store.GetProgress(ctx, colID)
	if err != nil {
		t.Fatalf("GetProgress: %v", err)
	}
	if prog.Processed != 1 {
		t.Errorf("expected processed=1 for empty-face image, got %d", prog.Processed)
	}
}
