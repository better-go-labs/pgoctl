package testkit

import (
	"context"
	"testing"
	"time"

	"github.com/gyanesh-m/declick/internal/domain"
)

// --- InMemBlobStore ---

func TestInMemBlobStore_HeadMissing(t *testing.T) {
	b := NewInMemBlobStore()
	_, _, err := b.Head(context.Background(), "missing")
	if err != domain.ErrNotFound {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestInMemBlobStore_HeadAfterPut(t *testing.T) {
	b := NewInMemBlobStore()
	b.Put("k", []byte("hello"))
	size, etag, err := b.Head(context.Background(), "k")
	if err != nil {
		t.Fatal(err)
	}
	if size != 5 {
		t.Fatalf("want 5, got %d", size)
	}
	if etag == "" {
		t.Fatal("empty etag")
	}
}

func TestInMemBlobStore_PutObject(t *testing.T) {
	b := NewInMemBlobStore()
	err := b.PutObject(context.Background(), "k", "image/jpeg", []byte("data"))
	if err != nil {
		t.Fatal(err)
	}
	rc, err := b.Get(context.Background(), "k")
	if err != nil {
		t.Fatal(err)
	}
	rc.Close()
}

func TestInMemBlobStore_PresignedKeys(t *testing.T) {
	b := NewInMemBlobStore()
	_, _, _ = b.PresignPut(context.Background(), "k1", "image/jpeg", 100, time.Hour)
	_, _ = b.PresignGet(context.Background(), "k2", time.Minute)
	puts := b.PresignedKeys("PUT")
	gets := b.PresignedKeys("GET")
	if _, ok := puts["k1"]; !ok {
		t.Error("k1 not in PUT keys")
	}
	if _, ok := gets["k2"]; !ok {
		t.Error("k2 not in GET keys")
	}
	if len(puts) != 1 || len(gets) != 1 {
		t.Errorf("unexpected extra keys: puts=%d gets=%d", len(puts), len(gets))
	}
}

// --- InMemStore ---

func newUUID(b byte) domain.UUID {
	var id domain.UUID
	id[0] = b
	return id
}

func makeImage(id, coll domain.UUID) domain.Image {
	return domain.Image{
		ID:            id,
		CollectionID:  coll,
		R2KeyOriginal: "r2/" + id.String(),
	}
}

func TestInMemStore_InsertGetImage(t *testing.T) {
	s := NewInMemStore()
	ctx := context.Background()
	id := newUUID(1)
	coll := newUUID(2)
	img := makeImage(id, coll)

	if err := s.InsertImage(ctx, img); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetImage(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != id {
		t.Errorf("want %v, got %v", id, got.ID)
	}
}

func TestInMemStore_InsertDuplicate(t *testing.T) {
	s := NewInMemStore()
	ctx := context.Background()
	id := newUUID(3)
	coll := newUUID(4)
	img := makeImage(id, coll)
	s.InsertImage(ctx, img) //nolint:errcheck
	if err := s.InsertImage(ctx, img); err != domain.ErrDuplicate {
		t.Fatalf("want ErrDuplicate, got %v", err)
	}
}

func TestInMemStore_GetImageMissing(t *testing.T) {
	s := NewInMemStore()
	_, err := s.GetImage(context.Background(), newUUID(99))
	if err != domain.ErrNotFound {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestInMemStore_MarkUploaded(t *testing.T) {
	s := NewInMemStore()
	ctx := context.Background()
	id := newUUID(5)
	coll := newUUID(6)
	s.InsertImage(ctx, makeImage(id, coll)) //nolint:errcheck
	if err := s.MarkUploaded(ctx, id, 1024, "etag-abc"); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetImage(ctx, id)
	if got.RealSize != 1024 || got.ContentHash != "etag-abc" {
		t.Errorf("unexpected image state: %+v", got)
	}
}

func TestInMemStore_MarkUploadedMissing(t *testing.T) {
	s := NewInMemStore()
	err := s.MarkUploaded(context.Background(), newUUID(99), 0, "")
	if err != domain.ErrNotFound {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestInMemStore_GetImageByKey(t *testing.T) {
	s := NewInMemStore()
	ctx := context.Background()
	id := newUUID(7)
	coll := newUUID(8)
	img := makeImage(id, coll)
	s.InsertImage(ctx, img) //nolint:errcheck
	got, err := s.GetImageByKey(ctx, img.R2KeyOriginal)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != id {
		t.Errorf("want %v, got %v", id, got.ID)
	}
}

func TestInMemStore_GetImageByKeyMissing(t *testing.T) {
	s := NewInMemStore()
	_, err := s.GetImageByKey(context.Background(), "no-such-key")
	if err != domain.ErrNotFound {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestInMemStore_GetImageByContentHash(t *testing.T) {
	s := NewInMemStore()
	ctx := context.Background()
	id := newUUID(9)
	coll := newUUID(10)
	s.InsertImage(ctx, makeImage(id, coll)) //nolint:errcheck
	s.MarkVisible(ctx, id, "hash-xyz")      //nolint:errcheck
	got, err := s.GetImageByContentHash(ctx, coll, "hash-xyz")
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != id {
		t.Errorf("want %v, got %v", id, got.ID)
	}
}

func TestInMemStore_GetImageByContentHashMissing(t *testing.T) {
	s := NewInMemStore()
	_, err := s.GetImageByContentHash(context.Background(), newUUID(0), "no-hash")
	if err != domain.ErrNotFound {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestInMemStore_SetStatus(t *testing.T) {
	s := NewInMemStore()
	ctx := context.Background()
	id := newUUID(11)
	coll := newUUID(12)
	s.InsertImage(ctx, makeImage(id, coll)) //nolint:errcheck
	if err := s.SetStatus(ctx, id, domain.ImageStatusVisible); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetImage(ctx, id)
	if got.Status != domain.ImageStatusVisible {
		t.Errorf("unexpected status %v", got.Status)
	}
}

func TestInMemStore_SetStatusMissing(t *testing.T) {
	s := NewInMemStore()
	err := s.SetStatus(context.Background(), newUUID(99), domain.ImageStatusVisible)
	if err != domain.ErrNotFound {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestInMemStore_MarkVisible(t *testing.T) {
	s := NewInMemStore()
	ctx := context.Background()
	id := newUUID(13)
	coll := newUUID(14)
	s.InsertImage(ctx, makeImage(id, coll)) //nolint:errcheck
	if err := s.MarkVisible(ctx, id, "h1"); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetImage(ctx, id)
	if got.Status != domain.ImageStatusVisible || got.ContentHash != "h1" {
		t.Errorf("unexpected state: %+v", got)
	}
}

func TestInMemStore_MarkVisibleMissing(t *testing.T) {
	s := NewInMemStore()
	err := s.MarkVisible(context.Background(), newUUID(99), "h")
	if err != domain.ErrNotFound {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestInMemStore_SetThumbKey(t *testing.T) {
	s := NewInMemStore()
	ctx := context.Background()
	id := newUUID(15)
	coll := newUUID(16)
	s.InsertImage(ctx, makeImage(id, coll)) //nolint:errcheck
	if err := s.SetThumbKey(ctx, id, "thumb/k", 320, 240); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetImage(ctx, id)
	if got.R2KeyThumb != "thumb/k" || got.Width != 320 || got.Height != 240 {
		t.Errorf("unexpected thumb state: %+v", got)
	}
}

func TestInMemStore_SetThumbKeyMissing(t *testing.T) {
	s := NewInMemStore()
	err := s.SetThumbKey(context.Background(), newUUID(99), "k", 1, 1)
	if err != domain.ErrNotFound {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestInMemStore_InsertFaces(t *testing.T) {
	s := NewInMemStore()
	ctx := context.Background()
	imgID := newUUID(17)
	faceID := newUUID(18)
	faces := []domain.Face{{ID: faceID, ImageID: imgID}}
	if err := s.InsertFaces(ctx, faces); err != nil {
		t.Fatal(err)
	}
	got := s.FacesFor(imgID)
	if len(got) != 1 || got[0].ID != faceID {
		t.Errorf("unexpected faces: %+v", got)
	}
}

func TestInMemStore_StubMethods(t *testing.T) {
	s := NewInMemStore()
	ctx := context.Background()
	id := newUUID(0)
	if err := s.SetViewerReference(ctx, id, domain.Embedding{}); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertMatches(ctx, nil); err != nil {
		t.Fatal(err)
	}
	imgs, cur, err := s.ListMatchedImages(ctx, id, id, "", 10)
	if err != nil || imgs != nil || cur != "" {
		t.Fatalf("unexpected: %v %v %v", imgs, cur, err)
	}
	if err := s.MigrateViewerToUser(ctx, id, id); err != nil {
		t.Fatal(err)
	}
}

func TestInMemStore_BumpIngestCountersAndGetProgress(t *testing.T) {
	s := NewInMemStore()
	ctx := context.Background()
	coll := newUUID(19)
	imgID := newUUID(20)
	s.InsertImage(ctx, domain.Image{ID: imgID, CollectionID: coll}) //nolint:errcheck
	if err := s.BumpIngestCounters(ctx, coll, 1); err != nil {
		t.Fatal(err)
	}
	prog, err := s.GetProgress(ctx, coll)
	if err != nil {
		t.Fatal(err)
	}
	if prog.Total != 1 || prog.Processed != 1 || prog.Remaining != 0 || prog.Percent != 100 {
		t.Errorf("unexpected progress: %+v", prog)
	}
}

func TestInMemStore_GetProgressEmpty(t *testing.T) {
	s := NewInMemStore()
	prog, err := s.GetProgress(context.Background(), newUUID(21))
	if err != nil {
		t.Fatal(err)
	}
	if prog.Total != 0 || prog.Percent != 0 {
		t.Errorf("unexpected progress: %+v", prog)
	}
}

// --- InMemQueue ---

func TestInMemQueue_EnqueueAndJobs(t *testing.T) {
	q := NewInMemQueue()
	ctx := context.Background()
	job := domain.IngestJob{ImageID: newUUID(22), CollectionID: newUUID(23), R2Key: "r2/k"}
	if err := q.Enqueue(ctx, job); err != nil {
		t.Fatal(err)
	}
	jobs := q.Jobs()
	if len(jobs) != 1 || jobs[0].R2Key != "r2/k" {
		t.Errorf("unexpected jobs: %+v", jobs)
	}
}

// --- InMemThumbnailer ---

func TestInMemThumbnailer_DefaultStub(t *testing.T) {
	th := NewInMemThumbnailer()
	webp, w, h, err := th.Make([]byte("some-image"))
	if err != nil {
		t.Fatal(err)
	}
	if len(webp) == 0 || w != 1 || h != 1 {
		t.Errorf("unexpected stub: webp=%d w=%d h=%d", len(webp), w, h)
	}
}

func TestInMemThumbnailer_RegisteredResult(t *testing.T) {
	th := NewInMemThumbnailer()
	img := []byte("img-bytes")
	th.Register(img, []byte("webp-data"), 640, 480, nil)
	webp, w, h, err := th.Make(img)
	if err != nil {
		t.Fatal(err)
	}
	if string(webp) != "webp-data" || w != 640 || h != 480 {
		t.Errorf("unexpected: webp=%s w=%d h=%d", webp, w, h)
	}
}

func TestInMemThumbnailer_RegisteredError(t *testing.T) {
	th := NewInMemThumbnailer()
	img := []byte("bad-img")
	th.Register(img, nil, 0, 0, domain.ErrNotFound)
	_, _, _, err := th.Make(img)
	if err != domain.ErrNotFound {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

// --- FakeClock Advance ---

func TestFakeClock_Advance(t *testing.T) {
	base := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	c := NewFakeClock(base)
	c.Advance(time.Hour)
	if c.Now() != base.Add(time.Hour) {
		t.Errorf("clock not advanced correctly: %v", c.Now())
	}
}
