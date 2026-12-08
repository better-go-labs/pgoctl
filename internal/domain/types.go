package domain

import (
	"fmt"
	"time"
)

// UUID is a 128-bit unique identifier (RFC 4122 layout).
type UUID [16]byte

// String returns the hyphenated hex representation of the UUID.
func (u UUID) String() string {
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		u[0:4], u[4:6], u[6:8], u[8:10], u[10:16])
}

// Embedding is a 512-dimensional L2-normalised face embedding, cosine-ready.
type Embedding [512]float32

// BoundingBox describes a detected face region within an image.
type BoundingBox struct {
	X, Y, W, H int
}

// CollectionMode is the visibility and contribution mode of a collection.
type CollectionMode string

const (
	// CollectionModePrivate is owner-only; no external contributors.
	CollectionModePrivate CollectionMode = "private"
	// CollectionModeEvent is open for joined participants to contribute photos.
	CollectionModeEvent CollectionMode = "event"
)

// ImageStatus is the ingest lifecycle state of an uploaded photo.
type ImageStatus string

const (
	// ImageStatusPending means the image row exists but bytes have not arrived.
	ImageStatusPending ImageStatus = "pending"
	// ImageStatusUploaded means bytes arrived; ingest worker not yet complete.
	ImageStatusUploaded ImageStatus = "uploaded"
	// ImageStatusVisible means ingest succeeded; the image is served to matched viewers.
	ImageStatusVisible ImageStatus = "visible"
	// ImageStatusRejected means ingest failed permanently (bad magic bytes, decode error, etc.).
	ImageStatusRejected ImageStatus = "rejected"
)

// Collection is a named set of photos managed by an owner.
type Collection struct {
	ID                UUID
	OwnerUserID       UUID
	ShareToken        string
	Mode              CollectionMode
	JoinCode          string
	ContributionsOpen bool
	Moderation        string // "open" | "approve_first"
	MaxEventBytes     int64
	Title             string
	CreatedAt         time.Time
}

// Image is a single uploaded photo within a collection.
type Image struct {
	ID            UUID
	CollectionID  UUID
	UploadedBy    UUID
	Status        ImageStatus
	R2KeyOriginal string
	R2KeyThumb    string
	ContentHash   string
	DeclaredSize  int64
	RealSize      int64
	Width, Height int
	UploadedAt    time.Time
}

// Face is a detected face within an image with its embedding vector.
// CollectionID is denormalised from the parent image for efficient scoped NN queries.
type Face struct {
	ID           UUID
	ImageID      UUID
	CollectionID UUID
	Box          BoundingBox
	Embedding    Embedding
	Quality      float32
}

// Viewer is a gallery visitor (anonymous or claimed) scoped to a single collection.
type Viewer struct {
	ID               UUID
	AnonSessionToken string
	CollectionID     UUID
	Reference        *Embedding // nil until selfie is enrolled
	ClaimedUserID    *UUID
	ConsentAt        *time.Time
	ConsentVersion   string
}

// ViewerMatch is one row in the viewer_matches ACL table.
// The table IS the access-control gate: a viewer only sees images in their confirmed rows.
type ViewerMatch struct {
	ViewerID     UUID
	CollectionID UUID
	ImageID      UUID
	Score        float32
	Confirmed    bool
}

// Reservation is a pending quota debit created before a presigned URL is minted.
type Reservation struct {
	ID           UUID
	Subject      UUID
	CollectionID UUID
	Bytes        int64
	CreatedAt    time.Time
}

// User is a registered owner who has claimed their identity via email and password.
type User struct {
	ID           UUID
	Email        string
	PasswordHash string
	CreatedAt    time.Time
}

// Event holds the event-mode lifecycle fields that overlay a Collection with mode=event.
type Event struct {
	CollectionID UUID
	OpenAt       time.Time
	CloseAt      *time.Time
}

// Participant is a viewer who has joined an event-mode collection via the join code.
type Participant struct {
	ViewerID     UUID
	CollectionID UUID
	JoinedAt     time.Time
}

// Consent is an audit record capturing when and what version a viewer consented to.
type Consent struct {
	ViewerID   UUID
	Version    string
	RecordedAt time.Time
}

// Progress is the ingest completion state of a collection, returned by GetProgress (L23).
type Progress struct {
	Total     int
	Processed int
	Remaining int
	Percent   float64
	ETASecs   int64
}
