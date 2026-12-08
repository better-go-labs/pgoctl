package testkit

import (
	"math"
	"time"

	"github.com/gyanesh-m/declick/internal/domain"
)

// Fixed0 is an epoch reference used in test fixtures.
var Fixed0 = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// MakeUnitEmbedding returns an L2-normalised 512-d embedding with component v
// in every position, normalised so the dot product with itself equals 1.
// Useful for constructing known-distance pairs without real model output.
func MakeUnitEmbedding(v float32) domain.Embedding {
	norm := math.Sqrt(float64(512) * float64(v) * float64(v))
	if norm == 0 {
		return domain.Embedding{}
	}
	var e domain.Embedding
	scaled := float32(float64(v) / norm)
	for i := range e {
		e[i] = scaled
	}
	return e
}

// GoldenPerson identifies a person in the golden collection fixture.
type GoldenPerson int

const (
	// PersonAlice is the first person in the golden collection.
	PersonAlice GoldenPerson = iota
	// PersonBob is the second person in the golden collection.
	PersonBob
	// PersonStranger is an outsider who appears in no collection photo.
	PersonStranger
)

// GoldenEmbedding returns the canonical L2-normalised embedding for a person.
// Alice and Bob have embeddings with cosine distance > 0.4 from each other and
// < 0.1 from themselves, so strict threshold 0.3 separates them cleanly.
func GoldenEmbedding(p GoldenPerson) domain.Embedding {
	switch p {
	case PersonAlice:
		return MakeUnitEmbedding(1.0)
	case PersonBob:
		// Bob's embedding is orthogonal to Alice: dot product = 0, distance = 1.0
		var e domain.Embedding
		e[0] = 1.0 // first component only; L2-norm = 1
		return e
	case PersonStranger:
		// Stranger is anti-correlated with Alice: dot product < 0, distance > 1.0
		return MakeUnitEmbedding(-1.0)
	}
	return domain.Embedding{}
}

// GoldenImageBytes returns a placeholder byte slice representing a fixture image.
// The bytes are unique per ID so FakeFaceEngine can distinguish images.
func GoldenImageBytes(imageNum int) []byte {
	b := make([]byte, 8)
	for i := range b {
		b[i] = byte(imageNum*7 + i)
	}
	return b
}

// GoldenCollection is a canned fixture set for end-to-end harness testing.
// It contains two collections (A and B), three people (Alice, Bob, Stranger),
// and a predetermined ground truth for who appears in which photo.
type GoldenCollection struct {
	// IDs
	CollectionA domain.UUID
	CollectionB domain.UUID
	ViewerAlice domain.UUID
	ViewerBob   domain.UUID
	OwnerID     domain.UUID

	// Images in Collection A: Alice appears in Img1A and Img2A; Bob in Img3A.
	Img1A domain.Image
	Img2A domain.Image
	Img3A domain.Image

	// Images in Collection B: Alice appears in Img1B.
	Img1B domain.Image

	// Faces paired to their source images.
	FaceAliceImg1A domain.Face
	FaceAliceImg2A domain.Face
	FaceBobImg3A   domain.Face
	FaceAliceImg1B domain.Face

	// SelfieAlice is the fixture image bytes for Alice's selfie.
	SelfieAlice []byte
	// SelfieBob is the fixture image bytes for Bob's selfie.
	SelfieBob []byte
	// SelfieStranger is a stranger's selfie, expected to match nothing.
	SelfieStranger []byte
}

// NewGoldenCollection builds and returns the golden fixture using idgen for deterministic IDs.
func NewGoldenCollection(idgen domain.IDGen) GoldenCollection {
	now := Fixed0

	ownerID := idgen.New()
	colA := idgen.New()
	colB := idgen.New()
	viewerAlice := idgen.New()
	viewerBob := idgen.New()

	img1AID := idgen.New()
	img2AID := idgen.New()
	img3AID := idgen.New()
	img1BID := idgen.New()

	face1AID := idgen.New()
	face2AID := idgen.New()
	face3AID := idgen.New()
	face1BID := idgen.New()

	embAlice := GoldenEmbedding(PersonAlice)
	embBob := GoldenEmbedding(PersonBob)

	img1A := domain.Image{
		ID: img1AID, CollectionID: colA, UploadedBy: ownerID,
		Status:        domain.ImageStatusVisible,
		R2KeyOriginal: "originals/colA/img1.jpg", R2KeyThumb: "thumbs/colA/img1.webp",
		UploadedAt: now,
	}
	img2A := domain.Image{
		ID: img2AID, CollectionID: colA, UploadedBy: ownerID,
		Status:        domain.ImageStatusVisible,
		R2KeyOriginal: "originals/colA/img2.jpg", R2KeyThumb: "thumbs/colA/img2.webp",
		UploadedAt: now,
	}
	img3A := domain.Image{
		ID: img3AID, CollectionID: colA, UploadedBy: ownerID,
		Status:        domain.ImageStatusVisible,
		R2KeyOriginal: "originals/colA/img3.jpg", R2KeyThumb: "thumbs/colA/img3.webp",
		UploadedAt: now,
	}
	img1B := domain.Image{
		ID: img1BID, CollectionID: colB, UploadedBy: ownerID,
		Status:        domain.ImageStatusVisible,
		R2KeyOriginal: "originals/colB/img1.jpg", R2KeyThumb: "thumbs/colB/img1.webp",
		UploadedAt: now,
	}

	return GoldenCollection{
		CollectionA: colA,
		CollectionB: colB,
		ViewerAlice: viewerAlice,
		ViewerBob:   viewerBob,
		OwnerID:     ownerID,
		Img1A:       img1A,
		Img2A:       img2A,
		Img3A:       img3A,
		Img1B:       img1B,
		FaceAliceImg1A: domain.Face{
			ID: face1AID, ImageID: img1AID, CollectionID: colA,
			Embedding: embAlice, Quality: 0.95,
		},
		FaceAliceImg2A: domain.Face{
			ID: face2AID, ImageID: img2AID, CollectionID: colA,
			Embedding: embAlice, Quality: 0.90,
		},
		FaceBobImg3A: domain.Face{
			ID: face3AID, ImageID: img3AID, CollectionID: colA,
			Embedding: embBob, Quality: 0.88,
		},
		FaceAliceImg1B: domain.Face{
			ID: face1BID, ImageID: img1BID, CollectionID: colB,
			Embedding: embAlice, Quality: 0.92,
		},
		SelfieAlice:    GoldenImageBytes(1),
		SelfieBob:      GoldenImageBytes(2),
		SelfieStranger: GoldenImageBytes(3),
	}
}
