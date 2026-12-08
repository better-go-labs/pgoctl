package testkit

import (
	"context"
	"fmt"
	"testing"

	"pgregory.net/rapid"

	"github.com/gyanesh-m/declick/internal/domain"
)

// TestPropG4_ReserveCapNeverExceeded checks that any sequence of Reserve
// operations never causes TotalUsed to exceed the per-subject cap, even
// when the ledger is driven to its limit from multiple directions.
func TestPropG4_ReserveCapNeverExceeded(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		capBytes := rapid.Int64Range(10, 1000).Draw(t, "capBytes")
		idgen := NewSeededIDGen()
		clock := NewFakeClock(Fixed0)
		ledger := NewInMemQuotaLedger(capBytes, idgen, clock)
		ctx := context.Background()

		subjectID := idgen.New()
		colID := idgen.New()

		amounts := rapid.SliceOfN(rapid.Int64Range(1, 200), 1, 20).Draw(t, "amounts")
		for _, bytes := range amounts {
			_, err := ledger.Reserve(ctx, subjectID, colID, bytes)
			if err != nil && err != domain.ErrQuotaExceeded {
				t.Fatalf("unexpected Reserve error: %v", err)
			}
			used := ledger.TotalUsed(subjectID)
			if used > capBytes {
				t.Fatalf("G4 property violated: TotalUsed=%d exceeds cap=%d (attempt %d bytes)", used, capBytes, bytes)
			}
		}
	})
}

// TestPropG4_CommitNeverExceedsCapWhenRealLEDeclared checks that committing
// real sizes <= declared sizes never pushes TotalUsed above cap.
func TestPropG4_CommitNeverExceedsCapWhenRealLEDeclared(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		const capBytes int64 = 500
		idgen := NewSeededIDGen()
		clock := NewFakeClock(Fixed0)
		ledger := NewInMemQuotaLedger(capBytes, idgen, clock)
		ctx := context.Background()

		subjectID := idgen.New()
		colID := idgen.New()

		type pending struct {
			id    domain.UUID
			bytes int64
		}
		var reservations []pending

		numOps := rapid.IntRange(2, 20).Draw(t, "numOps")
		for i := 0; i < numOps; i++ {
			op := rapid.IntRange(0, 1).Draw(t, fmt.Sprintf("op%d", i))
			switch op {
			case 0: // Reserve
				bytes := rapid.Int64Range(1, 100).Draw(t, fmt.Sprintf("bytes%d", i))
				res, err := ledger.Reserve(ctx, subjectID, colID, bytes)
				if err != nil && err != domain.ErrQuotaExceeded {
					t.Fatalf("unexpected Reserve error: %v", err)
				}
				if err == nil {
					reservations = append(reservations, pending{id: res.ID, bytes: bytes})
				}
			case 1: // Commit with realBytes <= declaredBytes
				if len(reservations) == 0 {
					continue
				}
				idx := rapid.IntRange(0, len(reservations)-1).Draw(t, fmt.Sprintf("idx%d", i))
				r := reservations[idx]
				realBytes := rapid.Int64Range(1, r.bytes).Draw(t, fmt.Sprintf("real%d", i))
				if err := ledger.Commit(ctx, r.id, realBytes); err != nil {
					t.Fatalf("Commit failed: %v", err)
				}
				reservations = append(reservations[:idx], reservations[idx+1:]...)
			}

			used := ledger.TotalUsed(subjectID)
			if used > capBytes {
				t.Fatalf("G4 property violated: TotalUsed=%d exceeds cap=%d", used, capBytes)
			}
		}
	})
}

// TestPropG5_UpsertIdempotent checks that upserting any multiset of face IDs
// (including repeated replays of the same face) always yields exactly the
// unique set of face IDs in the index.
func TestPropG5_UpsertIdempotent(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		ctx := context.Background()
		idx := NewInMemVectorIndex()
		idgen := NewSeededIDGen()

		colID := idgen.New()

		numFaces := rapid.IntRange(1, 8).Draw(t, "numFaces")
		faces := make([]domain.Face, numFaces)
		for i := range faces {
			faces[i] = domain.Face{
				ID:           idgen.New(),
				ImageID:      idgen.New(),
				CollectionID: colID,
				Embedding:    GoldenEmbedding(PersonAlice),
				Quality:      0.9,
			}
		}

		// Upsert the full set, then replay a random subset multiple times.
		if err := idx.Upsert(ctx, faces); err != nil {
			t.Fatalf("initial Upsert failed: %v", err)
		}

		numReplays := rapid.IntRange(1, 5).Draw(t, "replays")
		for r := 0; r < numReplays; r++ {
			indices := rapid.SliceOfN(rapid.IntRange(0, numFaces-1), 1, numFaces).Draw(t, fmt.Sprintf("subset%d", r))
			batch := make([]domain.Face, 0, len(indices))
			for _, fi := range indices {
				batch = append(batch, faces[fi])
			}
			if err := idx.Upsert(ctx, batch); err != nil {
				t.Fatalf("replay Upsert failed: %v", err)
			}
		}

		stored := idx.FacesInCollection(colID)
		if len(stored) != numFaces {
			t.Errorf("G5 property violated: expected %d unique faces after replays, got %d", numFaces, len(stored))
		}
	})
}

// TestPropG8_ThresholdAlwaysRespected checks that for any randomly generated
// threshold, Search never returns a candidate whose cosine distance exceeds it.
// Uses Alice (dist=0 from query) and Bob (dist=1 from Alice query) as fixtures.
func TestPropG8_ThresholdAlwaysRespected(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		ctx := context.Background()
		idx := NewInMemVectorIndex()
		idgen := NewSeededIDGen()

		colID := idgen.New()

		numAlice := rapid.IntRange(1, 5).Draw(t, "numAlice")
		for i := 0; i < numAlice; i++ {
			f := domain.Face{
				ID: idgen.New(), ImageID: idgen.New(),
				CollectionID: colID, Embedding: GoldenEmbedding(PersonAlice),
			}
			if err := idx.Upsert(ctx, []domain.Face{f}); err != nil {
				t.Fatalf("Upsert Alice failed: %v", err)
			}
		}
		numBob := rapid.IntRange(1, 5).Draw(t, "numBob")
		for i := 0; i < numBob; i++ {
			f := domain.Face{
				ID: idgen.New(), ImageID: idgen.New(),
				CollectionID: colID, Embedding: GoldenEmbedding(PersonBob),
			}
			if err := idx.Upsert(ctx, []domain.Face{f}); err != nil {
				t.Fatalf("Upsert Bob failed: %v", err)
			}
		}

		threshold := rapid.Float32Range(0.001, 2.0).Draw(t, "threshold")
		hits, err := idx.Search(ctx, colID, GoldenEmbedding(PersonAlice), 100, threshold)
		if err != nil {
			t.Fatalf("Search failed: %v", err)
		}

		for _, h := range hits {
			dist := float32(1.0) - h.Score
			if dist > threshold+1e-5 {
				t.Errorf("G8 property violated: hit distance %.6f exceeds threshold %.6f", dist, threshold)
			}
		}
	})
}

// TestPropG8_DedupeStableUnderReorder checks that any permutation of the face
// set in the index yields the same set of matching image IDs for a fixed query.
func TestPropG8_DedupeStableUnderReorder(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		ctx := context.Background()
		idgen := NewSeededIDGen()
		gc := NewGoldenCollection(idgen)

		faces := []domain.Face{
			gc.FaceAliceImg1A,
			gc.FaceAliceImg2A,
			gc.FaceBobImg3A,
		}
		permuted := rapid.Permutation(faces).Draw(t, "permuted")

		idx := NewInMemVectorIndex()
		if err := idx.Upsert(ctx, permuted); err != nil {
			t.Fatalf("Upsert failed: %v", err)
		}

		hits, err := idx.Search(ctx, gc.CollectionA, GoldenEmbedding(PersonAlice), 100, 0.1)
		if err != nil {
			t.Fatalf("Search failed: %v", err)
		}

		imageSet := make(map[domain.UUID]struct{})
		for _, h := range hits {
			imageSet[h.ImageID] = struct{}{}
		}
		if len(imageSet) != 2 {
			t.Errorf("G8 property violated: expected 2 distinct Alice image IDs under any permutation, got %d", len(imageSet))
		}

		for _, h := range hits {
			if h.FaceID == gc.FaceBobImg3A.ID {
				t.Error("G8 property violated: Bob appeared in Alice's match results")
			}
		}
	})
}

// TestPropG11_EntitlementIdempotent checks that applying any event any number
// of times through an idempotency guard always results in exactly one write per
// unique event ID.
func TestPropG11_EntitlementIdempotent(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		store := newInMemEntitlementStore()

		numEvents := rapid.IntRange(1, 10).Draw(t, "numEvents")
		type ev struct {
			id       string
			capBytes int64
		}
		events := make([]ev, numEvents)
		for i := range events {
			events[i] = ev{
				id:       fmt.Sprintf("evt_%04d", i),
				capBytes: int64(10 << 20),
			}
		}

		applyIfNew := func(e ev) error {
			if _, already := store.get(e.id); already {
				return nil
			}
			return store.apply(e.id, "pro", e.capBytes)
		}

		for _, e := range events {
			replays := rapid.IntRange(1, 5).Draw(t, fmt.Sprintf("replays_%s", e.id))
			for r := 0; r < replays; r++ {
				if err := applyIfNew(e); err != nil {
					t.Fatalf("applyIfNew failed: %v", err)
				}
			}
		}

		for _, e := range events {
			if n := store.applyCount(e.id); n != 1 {
				t.Errorf("G11 property violated: event %s applied %d times, expected 1", e.id, n)
			}
		}
		if n := store.count(); n != numEvents {
			t.Errorf("G11 property violated: expected %d entitlements, got %d", numEvents, n)
		}
	})
}

// TestPropG4_CommitKeepsInvariant checks that committing with realBytes <= declared
// keeps TotalUsed within cap, and that after a sole commit TotalUsed settles to realBytes.
func TestPropG4_CommitKeepsInvariant(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		capB := rapid.Int64Range(2, 10_000).Draw(rt, "cap")
		declared := rapid.Int64Range(1, capB).Draw(rt, "declared")
		realB := rapid.Int64Range(0, declared).Draw(rt, "real")

		idgen := NewSeededIDGen()
		clock := NewFakeClock(Fixed0)
		ledger := NewInMemQuotaLedger(capB, idgen, clock)
		ctx := context.Background()

		subjectID := idgen.New()
		colID := idgen.New()

		r, err := ledger.Reserve(ctx, subjectID, colID, declared)
		if err != nil {
			rt.Skip()
		}
		if err = ledger.Commit(ctx, r.ID, realB); err != nil {
			rt.Fatalf("G4 property: Commit failed: %v", err)
		}
		used := ledger.TotalUsed(subjectID)
		if used > capB {
			rt.Fatalf("G4 property violated: TotalUsed=%d > cap=%d after commit (declared=%d real=%d)",
				used, capB, declared, realB)
		}
		if used != realB {
			rt.Fatalf("G4 property violated: TotalUsed=%d != real=%d after sole commit", used, realB)
		}
	})
}

// TestPropG5_MDistinctFacesYieldMEntries checks that M distinct face IDs
// each upserted N times result in exactly M faces in the collection.
func TestPropG5_MDistinctFacesYieldMEntries(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		m := rapid.IntRange(1, 20).Draw(rt, "m")
		n := rapid.IntRange(1, 10).Draw(rt, "n")

		idgen := NewSeededIDGen()
		idx := NewInMemVectorIndex()
		ctx := context.Background()

		colID := idgen.New()

		var faces []domain.Face
		for i := 0; i < m; i++ {
			faces = append(faces, domain.Face{
				ID:           idgen.New(),
				ImageID:      idgen.New(),
				CollectionID: colID,
				Embedding:    GoldenEmbedding(PersonAlice),
				Quality:      0.9,
			})
		}

		for i := 0; i < n; i++ {
			if err := idx.Upsert(ctx, faces); err != nil {
				rt.Fatalf("G5 property: Upsert round %d failed: %v", i, err)
			}
		}

		stored := idx.FacesInCollection(colID)
		if len(stored) != m {
			rt.Fatalf("G5 property violated: expected %d faces after %d rounds, got %d", m, n, len(stored))
		}
	})
}

// TestPropG8_CollectionScopingNeverLeaks checks that Search never returns
// a face from a different collection regardless of embedding distance or threshold.
func TestPropG8_CollectionScopingNeverLeaks(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		threshold := rapid.Float32Range(0.0, 1.5).Draw(rt, "threshold")
		numDecoy := rapid.IntRange(1, 20).Draw(rt, "numDecoy")

		idgen := NewSeededIDGen()
		idx := NewInMemVectorIndex()
		ctx := context.Background()

		colA := idgen.New()
		colB := idgen.New()

		target := domain.Face{
			ID: idgen.New(), ImageID: idgen.New(), CollectionID: colA,
			Embedding: GoldenEmbedding(PersonAlice), Quality: 0.9,
		}
		if err := idx.Upsert(ctx, []domain.Face{target}); err != nil {
			rt.Fatalf("G8 property: Upsert target failed: %v", err)
		}

		var decoys []domain.Face
		for i := 0; i < numDecoy; i++ {
			decoys = append(decoys, domain.Face{
				ID: idgen.New(), ImageID: idgen.New(), CollectionID: colB,
				Embedding: GoldenEmbedding(PersonAlice), Quality: 0.9,
			})
		}
		if err := idx.Upsert(ctx, decoys); err != nil {
			rt.Fatalf("G8 property: Upsert decoys failed: %v", err)
		}

		decoyIDs := make(map[domain.UUID]struct{}, numDecoy)
		for _, d := range decoys {
			decoyIDs[d.ID] = struct{}{}
		}

		hits, err := idx.Search(ctx, colA, GoldenEmbedding(PersonAlice), 500, threshold)
		if err != nil {
			rt.Fatalf("G8 property: Search failed: %v", err)
		}
		for _, h := range hits {
			if _, isDecoy := decoyIDs[h.FaceID]; isDecoy {
				rt.Fatalf("G8 property violated: colB decoy FaceID=%v leaked into colA search", h.FaceID)
			}
		}
	})
}

// TestPropG11_MDistinctEventsAreIndependent checks that M distinct event IDs,
// each replayed N times, produce exactly M entitlement entries each with applyCount == 1.
func TestPropG11_MDistinctEventsAreIndependent(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		m := rapid.IntRange(1, 10).Draw(rt, "m")
		n := rapid.IntRange(1, 20).Draw(rt, "n")

		store := newInMemEntitlementStore()

		applyIfNew := func(id, p string, cb int64) error {
			if _, already := store.get(id); already {
				return nil
			}
			return store.apply(id, p, cb)
		}

		for i := 0; i < m; i++ {
			eventID := fmt.Sprintf("evt_%04d", i)
			for j := 0; j < n; j++ {
				if err := applyIfNew(eventID, "pro", 1<<30); err != nil {
					rt.Fatalf("G11 property: apply event %s rep %d failed: %v", eventID, j, err)
				}
			}
		}

		if total := store.count(); total != m {
			rt.Fatalf("G11 property violated: store.count()=%d, expected %d", total, m)
		}
		for i := 0; i < m; i++ {
			eventID := fmt.Sprintf("evt_%04d", i)
			if count := store.applyCount(eventID); count != 1 {
				rt.Fatalf("G11 property violated: event %s applyCount=%d (expected 1)", eventID, count)
			}
		}
	})
}
