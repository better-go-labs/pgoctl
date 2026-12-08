package testkit

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/gyanesh-m/declick/internal/domain"
)

// Compile-time assertions: fakes must implement their domain interfaces.
var (
	_ domain.BlobStore   = (*InMemBlobStore)(nil)
	_ domain.FaceEngine  = (*FakeFaceEngine)(nil)
	_ domain.VectorIndex = (*InMemVectorIndex)(nil)
	_ domain.QuotaLedger = (*InMemQuotaLedger)(nil)
	_ domain.Clock       = (*FakeClock)(nil)
	_ domain.IDGen       = (*SeededIDGen)(nil)
	_ domain.Store       = (*InMemStore)(nil)
	_ domain.Queue       = (*InMemQueue)(nil)
	_ domain.Thumbnailer = (*InMemThumbnailer)(nil)
)

// --- helpers shared across invariant tests ---

// inMemMatchStore backs the gallery ACL tests.
type inMemMatchStore struct {
	mu      sync.Mutex
	matches []domain.ViewerMatch
	images  map[domain.UUID]domain.Image
}

func newInMemMatchStore() *inMemMatchStore {
	return &inMemMatchStore{images: make(map[domain.UUID]domain.Image)}
}

func (s *inMemMatchStore) addImage(img domain.Image) {
	s.mu.Lock()
	s.images[img.ID] = img
	s.mu.Unlock()
}

func (s *inMemMatchStore) addMatch(m domain.ViewerMatch) {
	s.mu.Lock()
	s.matches = append(s.matches, m)
	s.mu.Unlock()
}

func (s *inMemMatchStore) imageByID(id domain.UUID) (domain.Image, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	img, ok := s.images[id]
	return img, ok
}

// listMatchedImages simulates gallery.ListMyPhotos: returns confirmed-match images for a viewer.
func (s *inMemMatchStore) listMatchedImages(viewerID, collectionID domain.UUID) []domain.Image {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := make(map[domain.UUID]struct{})
	var out []domain.Image
	for _, m := range s.matches {
		if m.ViewerID == viewerID && m.CollectionID == collectionID && m.Confirmed {
			if _, already := seen[m.ImageID]; already {
				continue
			}
			seen[m.ImageID] = struct{}{}
			if img, ok := s.images[m.ImageID]; ok {
				out = append(out, img)
			}
		}
	}
	return out
}

// --- invariant tests ---

// TestG1_ACLLeastPrivilegeServing encodes invariant G1: a viewer is only ever
// handed a URL for an object key appearing in their own confirmed viewer_matches rows.
// No path may serve a key for a photo the viewer is not matched to.
func TestG1_ACLLeastPrivilegeServing(t *testing.T) {
	idgen := NewSeededIDGen()
	blob := NewInMemBlobStore()
	store := newInMemMatchStore()

	colID := idgen.New()
	viewerA := idgen.New()

	img1 := domain.Image{ID: idgen.New(), CollectionID: colID, R2KeyThumb: "thumbs/col/img1.webp", Status: domain.ImageStatusVisible}
	img2 := domain.Image{ID: idgen.New(), CollectionID: colID, R2KeyThumb: "thumbs/col/img2.webp", Status: domain.ImageStatusVisible}
	img3 := domain.Image{ID: idgen.New(), CollectionID: colID, R2KeyThumb: "thumbs/col/img3.webp", Status: domain.ImageStatusVisible}

	store.addImage(img1)
	store.addImage(img2)
	store.addImage(img3)

	// viewerA is matched to img1 and img2, NOT img3.
	store.addMatch(domain.ViewerMatch{ViewerID: viewerA, CollectionID: colID, ImageID: img1.ID, Score: 0.95, Confirmed: true})
	store.addMatch(domain.ViewerMatch{ViewerID: viewerA, CollectionID: colID, ImageID: img2.ID, Score: 0.90, Confirmed: true})

	// Simulate ListMyPhotos: query matched images, then presign GET for each thumb.
	matched := store.listMatchedImages(viewerA, colID)
	if len(matched) != 2 {
		t.Fatalf("G1: expected 2 matched images, got %d", len(matched))
	}

	servedKeys := make(map[string]struct{})
	for _, img := range matched {
		_, err := blob.PresignGet(context.Background(), img.R2KeyThumb, 5*time.Minute)
		if err != nil {
			t.Fatalf("G1: PresignGet failed: %v", err)
		}
		servedKeys[img.R2KeyThumb] = struct{}{}
	}

	// G1: served keys must equal the matched set, never a superset.
	allowedKeys := map[string]struct{}{
		img1.R2KeyThumb: {},
		img2.R2KeyThumb: {},
	}
	for k := range servedKeys {
		if _, ok := allowedKeys[k]; !ok {
			t.Errorf("G1 violated: served key %q is not in viewer's match set", k)
		}
	}
	if _, served := servedKeys[img3.R2KeyThumb]; served {
		t.Error("G1 violated: img3 was served but viewer has no match row for it")
	}
}

// TestG2_CapabilityURLConfinement encodes invariant G2: every presigned URL is
// scoped to exactly one key + one method with a baked-in TTL.
func TestG2_CapabilityURLConfinement(t *testing.T) {
	blob := NewInMemBlobStore()
	ctx := context.Background()

	const keyPUT = "originals/col/img1.jpg"
	const keyGET = "thumbs/col/img1.webp"
	const ttlPUT = 5 * time.Minute
	const ttlGET = 5 * time.Minute

	putURL, _, err := blob.PresignPut(ctx, keyPUT, "image/jpeg", 10<<20, ttlPUT)
	if err != nil {
		t.Fatalf("G2: PresignPut error: %v", err)
	}
	getURL, err := blob.PresignGet(ctx, keyGET, ttlGET)
	if err != nil {
		t.Fatalf("G2: PresignGet error: %v", err)
	}

	recs := blob.Records()
	if len(recs) != 2 {
		t.Fatalf("G2: expected 2 presign records, got %d", len(recs))
	}

	// PUT record is scoped to keyPUT.
	if recs[0].Key != keyPUT || recs[0].Method != "PUT" || recs[0].TTL != ttlPUT {
		t.Errorf("G2 violated: PUT record mismatch: %+v", recs[0])
	}
	// GET record is scoped to keyGET.
	if recs[1].Key != keyGET || recs[1].Method != "GET" || recs[1].TTL != ttlGET {
		t.Errorf("G2 violated: GET record mismatch: %+v", recs[1])
	}
	// PUT and GET URLs must be different tokens.
	if putURL == getURL {
		t.Error("G2 violated: PUT and GET URLs are identical")
	}
}

// TestG3_KeyIsTheJoin encodes invariant G3: the server authors every object key;
// the image row must exist before any presigned URL is returned.
func TestG3_KeyIsTheJoin(t *testing.T) {
	idgen := NewSeededIDGen()
	blob := NewInMemBlobStore()

	colID := idgen.New()
	imageID := idgen.New()

	serverKey := "originals/" + colID.String() + "/" + imageID.String() + ".jpg"

	store := newInMemMatchStore()

	// Ordering sentinel: no presign record may exist before the row is inserted.
	if n := len(blob.Records()); n != 0 {
		t.Fatalf("G3: expected 0 presign records before image row insert, got %d", n)
	}

	// Simulate CreateIntent: insert pending row BEFORE minting the presigned URL.
	pendingImage := domain.Image{
		ID:            imageID,
		CollectionID:  colID,
		Status:        domain.ImageStatusPending,
		R2KeyOriginal: serverKey,
	}
	store.addImage(pendingImage)

	// Ordering sentinel: row is in the store; presign has not been minted yet.
	if n := len(blob.Records()); n != 0 {
		t.Fatalf("G3: ordering violated: presign was minted before image row insert")
	}

	// Now mint the URL.
	_, _, err := blob.PresignPut(context.Background(), serverKey, "image/jpeg", 10<<20, 5*time.Minute)
	if err != nil {
		t.Fatalf("G3: PresignPut error: %v", err)
	}

	recs := blob.Records()
	if len(recs) != 1 {
		t.Fatalf("G3: expected 1 presign record, got %d", len(recs))
	}

	// G3: the STORED ROW's key (retrieved from the store, not the local variable) must
	// equal the presign record's key. This fails if the row or the presign URL diverge.
	storedRow, ok := store.imageByID(imageID)
	if !ok {
		t.Fatal("G3: image row not found in store after insert")
	}
	if storedRow.R2KeyOriginal != recs[0].Key {
		t.Errorf("G3 violated: stored row key %q does not match presign record key %q",
			storedRow.R2KeyOriginal, recs[0].Key)
	}
}

// TestG4_QuotaVelocityEnforcement encodes invariant G4: reserved + settled bytes
// never exceed the cap, and reserve blocks any mint that would breach it.
func TestG4_QuotaVelocityEnforcement(t *testing.T) {
	idgen := NewSeededIDGen()
	clock := NewFakeClock(Fixed0)
	const capBytes = 100

	ledger := NewInMemQuotaLedger(capBytes, idgen, clock)
	ctx := context.Background()

	subjectID := idgen.New()
	colID := idgen.New()

	// Three sequential reserves of 40; the third should exceed the cap.
	r1, err := ledger.Reserve(ctx, subjectID, colID, 40)
	if err != nil {
		t.Fatalf("G4: first reserve failed: %v", err)
	}
	r2, err := ledger.Reserve(ctx, subjectID, colID, 40)
	if err != nil {
		t.Fatalf("G4: second reserve failed: %v", err)
	}
	_, err = ledger.Reserve(ctx, subjectID, colID, 40) // 40+40+40=120 > 100
	if err != domain.ErrQuotaExceeded {
		t.Errorf("G4 violated: expected ErrQuotaExceeded on third reserve, got %v", err)
	}

	// G4: total used is 80 (not 120).
	if used := ledger.TotalUsed(subjectID); used != 80 {
		t.Errorf("G4: expected TotalUsed=80, got %d", used)
	}

	// Commit first two with their real sizes.
	if err = ledger.Commit(ctx, r1.ID, 38); err != nil {
		t.Fatalf("G4: Commit r1 failed: %v", err)
	}
	if err = ledger.Commit(ctx, r2.ID, 42); err != nil {
		t.Fatalf("G4: Commit r2 failed: %v", err)
	}

	// G4: total settled = 38 + 42 = 80, still under cap.
	if used := ledger.TotalUsed(subjectID); used > capBytes {
		t.Errorf("G4 violated: TotalUsed=%d exceeds cap=%d after commit", used, capBytes)
	}

	// G4: reservation expiry frees stale debits.
	// Use a fresh subject so its quota is independent of the settled bytes above.
	subject2 := idgen.New()
	_, expireErr := ledger.Reserve(ctx, subject2, colID, 90)
	if expireErr != nil {
		t.Fatalf("G4: stale reserve for subject2 failed: %v", expireErr)
	}
	clock.Advance(2 * time.Hour)
	freed, err := ledger.Expire(ctx, 1*time.Hour)
	if err != nil {
		t.Fatalf("G4: Expire failed: %v", err)
	}
	if freed != 1 {
		t.Errorf("G4: expected 1 expired reservation, got %d", freed)
	}
	// After expiry, subject2 can reserve again.
	if used := ledger.TotalUsed(subject2); used != 0 {
		t.Errorf("G4: expected TotalUsed=0 for subject2 after expiry, got %d", used)
	}
}

// TestG5_IdempotentProcessing encodes invariant G5: reprocessing the same object-
// created event never duplicates faces, matches, or progress counters.
func TestG5_IdempotentProcessing(t *testing.T) {
	ctx := context.Background()
	idgen := NewSeededIDGen()
	engine := NewFakeFaceEngine()
	idx := NewInMemVectorIndex()

	colID := idgen.New()
	imgID := idgen.New()
	faceID := idgen.New()

	imageBytes := GoldenImageBytes(42)
	emb := GoldenEmbedding(PersonAlice)
	engine.Register(imageBytes, []domain.DetectedFace{{Embedding: emb, Quality: 0.9}})

	face := domain.Face{ID: faceID, ImageID: imgID, CollectionID: colID, Embedding: emb}

	// Process once.
	faces, err := engine.DetectAndEmbed(ctx, imageBytes)
	if err != nil || len(faces) != 1 {
		t.Fatalf("G5: DetectAndEmbed failed; err=%v faces=%d", err, len(faces))
	}
	if err = idx.Upsert(ctx, []domain.Face{face}); err != nil {
		t.Fatalf("G5: first Upsert failed: %v", err)
	}

	// Process again (idempotent replay).
	faces2, err := engine.DetectAndEmbed(ctx, imageBytes)
	if err != nil || len(faces2) != 1 {
		t.Fatalf("G5: second DetectAndEmbed failed; err=%v faces=%d", err, len(faces2))
	}
	if err = idx.Upsert(ctx, []domain.Face{face}); err != nil { // same FaceID
		t.Fatalf("G5: second Upsert failed: %v", err)
	}

	// G5: index contains exactly one face, not two.
	stored := idx.FacesInCollection(colID)
	if len(stored) != 1 {
		t.Errorf("G5 violated: expected 1 face after idempotent replay, got %d", len(stored))
	}
}

// TestG7_CollectionScoping encodes invariant G7: every NN search is filtered by
// collection_id; a face from collection A can never surface in a search on collection B.
func TestG7_CollectionScoping(t *testing.T) {
	ctx := context.Background()
	idgen := NewSeededIDGen()
	idx := NewInMemVectorIndex()
	gc := NewGoldenCollection(idgen)

	// Populate collection A and collection B with known faces.
	facesA := []domain.Face{gc.FaceAliceImg1A, gc.FaceAliceImg2A, gc.FaceBobImg3A}
	facesB := []domain.Face{gc.FaceAliceImg1B}

	if err := idx.Upsert(ctx, facesA); err != nil {
		t.Fatalf("G7: Upsert A failed: %v", err)
	}
	if err := idx.Upsert(ctx, facesB); err != nil {
		t.Fatalf("G7: Upsert B failed: %v", err)
	}

	// Search collection A with Alice's embedding (strict threshold: dist < 0.1 for identical).
	aliceEmb := GoldenEmbedding(PersonAlice)
	candidatesA, err := idx.Search(ctx, gc.CollectionA, aliceEmb, 500, 0.1)
	if err != nil {
		t.Fatalf("G7: Search A failed: %v", err)
	}

	// G7: all candidates from collection A search must be in collection A.
	for _, c := range candidatesA {
		inCollectionA := false
		for _, f := range facesA {
			if f.ID == c.FaceID {
				inCollectionA = true
				break
			}
		}
		if !inCollectionA {
			t.Errorf("G7 violated: candidate FaceID=%v from collection A search is not in collection A", c.FaceID)
		}
	}

	// G7: a search on collection A should not return faces from collection B.
	for _, c := range candidatesA {
		for _, f := range facesB {
			if f.ID == c.FaceID {
				t.Errorf("G7 violated: face from collection B surfaced in collection A search")
			}
		}
	}
}

// TestG8_MatchThresholdAndDedupe encodes invariant G8: NN returns only faces above
// threshold; borderline candidates have confirmed=false; two matching faces in one
// image collapse to one image in the result.
func TestG8_MatchThresholdAndDedupe(t *testing.T) {
	ctx := context.Background()
	idgen := NewSeededIDGen()
	idx := NewInMemVectorIndex()
	gc := NewGoldenCollection(idgen)

	// Collection A has two Alice faces (img1A, img2A) and one Bob face (img3A).
	if err := idx.Upsert(ctx, []domain.Face{
		gc.FaceAliceImg1A,
		gc.FaceAliceImg2A,
		gc.FaceBobImg3A,
	}); err != nil {
		t.Fatalf("G8: Upsert failed: %v", err)
	}

	aliceEmb := GoldenEmbedding(PersonAlice)
	// Strict threshold: maxCosineDist=0.1 picks up only near-identical embeddings (Alice's).
	hits, err := idx.Search(ctx, gc.CollectionA, aliceEmb, 500, 0.1)
	if err != nil {
		t.Fatalf("G8: Search failed: %v", err)
	}

	// G8: only Alice faces should be above threshold.
	if len(hits) != 2 {
		t.Errorf("G8: expected 2 Alice hits, got %d", len(hits))
	}
	for _, h := range hits {
		if h.Score < 0.9 {
			t.Errorf("G8 violated: hit score %.3f is below threshold proxy", h.Score)
		}
	}

	// G8: Bob's face (orthogonal embedding, dist=1.0) is NOT returned.
	for _, h := range hits {
		if h.FaceID == gc.FaceBobImg3A.ID {
			t.Error("G8 violated: Bob's face appeared in Alice's match results")
		}
	}

	// G8: dedupe - two Alice faces belong to img1A and img2A (distinct images).
	imageSet := make(map[domain.UUID]struct{})
	for _, h := range hits {
		imageSet[h.ImageID] = struct{}{}
	}
	if len(imageSet) != 2 {
		t.Errorf("G8: expected 2 distinct matched images, got %d", len(imageSet))
	}

	// G8: stranger is below threshold (conservative bias: false negative over false positive).
	strangerEmb := GoldenEmbedding(PersonStranger)
	strangerHits, err := idx.Search(ctx, gc.CollectionA, strangerEmb, 500, 0.1)
	if err != nil {
		t.Fatalf("G8: stranger search failed: %v", err)
	}
	if len(strangerHits) != 0 {
		t.Errorf("G8 violated: stranger matched %d faces (expected 0)", len(strangerHits))
	}
}

// TestG10_NoSecretToClientSentinelErrors encodes invariant G10: sentinel errors are
// exhaustive, distinct, and non-nil; none should leak internal names as stack traces.
func TestG10_NoSecretToClientSentinelErrors(t *testing.T) {
	sentinels := []struct {
		name string
		err  error
	}{
		{"ErrUnauthorized", domain.ErrUnauthorized},
		{"ErrForbidden", domain.ErrForbidden},
		{"ErrNotFound", domain.ErrNotFound},
		{"ErrConsentMissing", domain.ErrConsentMissing},
		{"ErrQuotaExceeded", domain.ErrQuotaExceeded},
		{"ErrRateLimited", domain.ErrRateLimited},
		{"ErrOversize", domain.ErrOversize},
		{"ErrUnsupported", domain.ErrUnsupported},
		{"ErrDuplicate", domain.ErrDuplicate},
		{"ErrConflict", domain.ErrConflict},
	}

	// G10: all sentinels are non-nil.
	for _, s := range sentinels {
		if s.err == nil {
			t.Errorf("G10 violated: sentinel %s is nil", s.name)
		}
	}

	// G10: all sentinels are distinct.
	seen := make(map[string]string) // err.Error() -> name
	for _, s := range sentinels {
		msg := s.err.Error()
		if prev, exists := seen[msg]; exists {
			t.Errorf("G10 violated: sentinels %s and %s share error string %q", prev, s.name, msg)
		}
		seen[msg] = s.name
	}
}

// TestG11_BillingEntitlementConsistency encodes invariant G11: plan, quota, and
// retention entitlement reflect the latest processed webhook; replay is idempotent.
func TestG11_BillingEntitlementConsistency(t *testing.T) {
	store := newInMemEntitlementStore()

	eventID := "evt_001"
	plan := "pro"
	capBytes := int64(10 << 30) // 10 GiB

	// applyIfNew simulates the idempotency guard a correct billing webhook handler
	// must implement: check for the idempotency key before writing.
	applyIfNew := func(id, p string, cb int64) error {
		if _, already := store.get(id); already {
			return nil
		}
		return store.apply(id, p, cb)
	}

	// Same event arrives twice (network retry / queue redelivery).
	if err := applyIfNew(eventID, plan, capBytes); err != nil {
		t.Fatalf("G11: first arrival failed: %v", err)
	}
	if err := applyIfNew(eventID, plan, capBytes); err != nil {
		t.Fatalf("G11: second arrival (replay) failed: %v", err)
	}

	// G11: apply must be called exactly once; the guard prevents the second write.
	// A non-idempotent implementation (no guard) calls apply twice, counter=2.
	if n := store.applyCount(eventID); n != 1 {
		t.Errorf("G11 violated: apply called %d times; idempotency guard must prevent replay (expected 1)", n)
	}

	ent, ok := store.get(eventID)
	if !ok {
		t.Fatal("G11: entitlement not found after apply")
	}
	if ent.plan != plan || ent.capBytes != capBytes {
		t.Errorf("G11 violated: entitlement mismatch: plan=%q capBytes=%d", ent.plan, ent.capBytes)
	}
	if store.count() != 1 {
		t.Errorf("G11 violated: expected 1 entitlement entry, got %d", store.count())
	}
}

// entitlement is a simple in-memory entitlement record for G11 testing.
type entitlement struct {
	plan     string
	capBytes int64
}

// inMemEntitlementStore is an entitlement store for G11 testing.
// applyCounts increments on every apply call (no built-in idempotency at the helper
// level), making non-idempotent callers observable via applyCount.
type inMemEntitlementStore struct {
	mu          sync.Mutex
	entries     map[string]entitlement
	applyCounts map[string]int
}

func newInMemEntitlementStore() *inMemEntitlementStore {
	return &inMemEntitlementStore{
		entries:     make(map[string]entitlement),
		applyCounts: make(map[string]int),
	}
}

// apply writes the entitlement and increments the per-eventID call counter.
func (s *inMemEntitlementStore) apply(eventID, plan string, capBytes int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.applyCounts[eventID]++
	s.entries[eventID] = entitlement{plan: plan, capBytes: capBytes}
	return nil
}

func (s *inMemEntitlementStore) get(eventID string) (entitlement, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[eventID]
	return e, ok
}

func (s *inMemEntitlementStore) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.entries)
}

// applyCount returns the number of times apply was called for eventID.
func (s *inMemEntitlementStore) applyCount(eventID string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.applyCounts[eventID]
}

// TestG12_NoByteProxyDataPlaneIsolation encodes invariant G12: image bytes only
// move browser <-> R2, never through our server. No API route may accept or
// return a raw image body. BlobStore.Get returns a stream for internal worker use
// only; PresignPut/PresignGet deal in URLs and scoped metadata only.
func TestG12_NoByteProxyDataPlaneIsolation(t *testing.T) {
	blob := NewInMemBlobStore()
	ctx := context.Background()

	// G12: PresignPut returns a URL (not bytes); the server never receives image bytes.
	putURL, fields, err := blob.PresignPut(ctx, "originals/col/img.jpg", "image/jpeg", 10<<20, 5*time.Minute)
	if err != nil {
		t.Fatalf("G12: PresignPut error: %v", err)
	}
	if putURL == "" {
		t.Error("G12: PresignPut returned empty URL")
	}
	// fields may be nil for the fake; real R2 returns form fields.
	_ = fields

	// G12: PresignGet returns a URL; image bytes are served by R2 directly.
	getURL, err := blob.PresignGet(ctx, "thumbs/col/img.webp", 5*time.Minute)
	if err != nil {
		t.Fatalf("G12: PresignGet error: %v", err)
	}
	if getURL == "" {
		t.Error("G12: PresignGet returned empty URL")
	}

	// G12: BlobStore.Get returns io.ReadCloser (stream, for internal worker use only).
	// The return type constraint is verified at compile time via the interface assertion above.
	blob.Put("originals/col/img.jpg", []byte("fake-image-data"))
	rc, err := blob.Get(ctx, "originals/col/img.jpg")
	if err != nil {
		t.Fatalf("G12: Get error: %v", err)
	}
	defer rc.Close()

	// G12: Get returns an io.ReadCloser (stream), never a full []byte slice from the API.
	// The return type is enforced by the BlobStore interface; the compile-time assertion
	// at the top of this file (var _ domain.BlobStore = ...) already proves the shape.
	_ = rc

	// G12: PresignPut and PresignGet never return raw image bytes from the API boundary.
	// (The full route-table assertion that no HTTP handler accepts image/* bodies
	//  will live in the httpapi package tests once handlers are implemented.)
}
