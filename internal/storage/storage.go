// SPDX-License-Identifier: AGPL-3.0-or-later

// Package storage defines a backend-agnostic interface for reading and
// writing book bytes and sidecar files. Implementations live in
// subpackages (local, s3). The DB layer never touches files directly —
// it calls this interface.
//
// Keys are slash-separated paths relative to the backend's configured
// root. The interface is intentionally minimal; capability-gated
// extensions (presigned URLs, storage class, change notifications) are
// declared via Capability bits and live on backend-specific types
// returned by type assertion.
package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"
)

// Source is the random-access byte view of an object. Returned by
// Storage.Open. Distinct from Storage.Get (which returns a sequential
// io.ReadCloser) — Source is for callers that need to seek to read a
// container format's directory or footer.
//
// Size is the total object size in bytes. Implementations must return
// the same value for repeated calls.
//
// The read contract (#343): ReadAt carries no context — io.ReaderAt has
// none — so a remote implementation must bound every single read
// itself; a stalled endpoint has to surface as an error, never as a
// caller hung forever (#332, the S3 adapter; storagetest's
// RunSourceReadBound is the conformance arm). The local adapter returns
// a bare *os.File and carries no deadline: over a network filesystem
// (NFS/SMB as a library root) a read can hang exactly as an unbounded
// S3 read did — a known gap, stated here rather than silently assumed
// away, because the fix belongs to whoever mounts such a root.
type Source interface {
	io.ReaderAt
	io.Closer
	Size() int64
}

// ObjectInfo is the metadata returned by List and Head.
type ObjectInfo struct {
	// Key is the object's key relative to the backend root.
	Key string
	// Size is the object size in bytes. -1 means unknown.
	Size int64
	// ETag is an opaque change token. "" when the backend does not
	// expose one (e.g., LocalFS). Never use ETag as a content hash.
	ETag string
	// ModTime is the object's last-modified time.
	ModTime time.Time
	// ContentType is best-effort. "" when unknown. Backends may not
	// persist this faithfully.
	ContentType string
}

// Capability is a bitset of optional features a backend may advertise.
// Callers gate optional code paths with Storage.Capabilities() & Cap*.
type Capability uint32

const (
	// CapPresign indicates the backend can issue presigned URLs.
	CapPresign Capability = 1 << iota
	// CapObjectStore indicates the backend is a remote object store
	// rather than a local filesystem.
	//
	// It is the one capability callers read to answer a question about
	// *keys* rather than about features: an object store owns its own
	// per-library prefix, so a stored location is already the key it
	// answers to, while the local backend is rooted at "/" for the whole
	// instance and a location has to be resolved against the library
	// root first (ADR-0030 §1).
	//
	// Read from the adapter, not from libraries.backend_id. The
	// storage-v2 backfill gave every pre-existing local library a
	// kind=local backend row, so that column says "a backend row exists",
	// which is not the same question (#202).
	CapObjectStore
)

// The bitset once carried five more bits — storage class, versioning,
// change notification, conditional writes and range reads — plus the
// option families and conformance arms behind them, with zero
// production readers between them. One adapter is a hypothetical seam;
// those had none, and they were deleted rather than kept warm (#342).
// The one real range need (http.ServeContent) goes through Open's
// ReaderAt, not Get.

// PutResult is returned by Storage.Put.
type PutResult struct {
	ETag      string
	VersionID string
}

// MoveResult is returned by PrefixMover.MovePrefixDetailed. It is the
// adapter's report of what the move left for its caller to finish.
//
// The split is deliberate: the adapter owns the mechanics of relocating
// bytes, but it cannot own rollback, because only the caller has a
// database transaction to roll back against. So the adapter states what
// it wrote and what is still there, and the caller applies its own
// policy to both lists.
type MoveResult struct {
	// Written lists destination keys created. A caller whose own
	// transaction then fails schedules these for reclamation.
	Written []string
	// Reclaim lists source keys still present after the move. A caller
	// schedules these once its transaction commits. Empty when the move
	// was atomic and the sources are already gone.
	Reclaim []string
}

// UnreadError ends a List that could not look inside some of its folders.
// Every object outside them has been yielded.
type UnreadError struct {
	// Keys are the folders, in the shape List yields keys.
	Keys []string
	// Err is why the first of them could not be read.
	Err error
}

func (e *UnreadError) Error() string {
	return fmt.Sprintf("storage: could not read %q: %v", e.Keys, e.Err)
}

func (e *UnreadError) Unwrap() error { return e.Err }

// Iterator yields objects from List. Callers must Close it.
type Iterator interface {
	// Next returns the next object. Returns io.EOF when the iteration
	// is exhausted. Returning a non-EOF error invalidates the iterator;
	// callers should still Close. An *UnreadError is the end of a listing
	// that is complete but for the keys it names.
	Next(ctx context.Context) (ObjectInfo, error)
	// Close releases iterator resources. Safe to call multiple times.
	Close() error
}

// Storage is the backend-agnostic interface. All keys are relative to
// the backend's configured root and use forward slashes regardless of
// host OS.
type Storage interface {
	// Capabilities reports which optional features this backend supports.
	Capabilities() Capability

	// List walks the backend recursively under prefix. An empty prefix
	// lists from the root. Iteration order is unspecified.
	List(ctx context.Context, prefix string) (Iterator, error)

	// Head returns metadata for a single key. Returns ErrNotFound when
	// the key does not exist.
	Head(ctx context.Context, key string) (ObjectInfo, error)

	// Get returns a stream for the given key. The returned ReadCloser
	// must be Closed by the caller. Returns ErrNotFound when missing.
	Get(ctx context.Context, key string) (io.ReadCloser, error)

	// Put writes r to key. The reader is consumed in full (no length
	// hint required). WithContentType is the one option: LocalFS ignores
	// it, S3 persists it.
	Put(ctx context.Context, key string, r io.Reader, opts ...PutOption) (PutResult, error)

	// Delete removes a key. Removing a missing key is not an error.
	Delete(ctx context.Context, key string) error

	// MovePrefix relocates every object under oldPrefix to newPrefix.
	// Returns ErrNotFound, having written nothing, when no object lives
	// under oldPrefix.
	//
	// Backends disagree about whether the sources survive. An atomic
	// backend (LocalFS renames the directory) leaves nothing behind and
	// this method is its whole story; a copy-based backend (S3 has no
	// rename) leaves the sources live and reports the details — what it
	// wrote, what still exists — through the PrefixMover extension,
	// which a caller with a transaction to compensate asserts for
	// (ADR-0005; the Written/Reclaim shape moved off this interface in
	// #345, since only one adapter and one caller ever had anything to
	// say through it).
	MovePrefix(ctx context.Context, oldPrefix, newPrefix string) error

	// Open returns a random-access view of the object at key. Returns
	// ErrNotFound when missing. Callers must Close the returned Source.
	Open(ctx context.Context, key string) (Source, error)
}

// Sentinel errors. Backends wrap their underlying error with
// errors.Join(ErrXxx, original) so callers can use errors.Is.
var (
	ErrNotFound   = errors.New("storage: not found")
	ErrInvalidKey = errors.New("storage: invalid key")
)
