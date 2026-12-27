// SPDX-License-Identifier: AGPL-3.0-or-later

// Package local implements storage.Storage against a local filesystem
// rooted at a configurable absolute path. Keys are interpreted as
// slash-separated paths relative to the root; the implementation
// translates them to filesystem paths via filepath.FromSlash and
// guards against parent traversal.
package local

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/blackforge/embookshelf/internal/storage"
)

// LocalFS is a Storage backed by an OS filesystem.
var _ storage.Storage = (*LocalFS)(nil)

type LocalFS struct {
	root string
}

// New returns a LocalFS rooted at root. root must be absolute.
func New(root string) (*LocalFS, error) {
	if !filepath.IsAbs(root) {
		return nil, fmt.Errorf("local: root must be absolute, got %q", root)
	}
	return &LocalFS{root: filepath.Clean(root)}, nil
}

// Capabilities reports the features LocalFS supports. None of the
// optional capabilities are implemented in Plan A.
func (fs *LocalFS) Capabilities() storage.Capability { return 0 }

// resolve translates a slash-separated key into an absolute filesystem
// path under fs.root, rejecting anything that would escape the root.
func (fs *LocalFS) resolve(key string) (string, error) {
	clean := filepath.Clean(filepath.FromSlash(key))
	abs := filepath.Join(fs.root, clean)
	rel, err := filepath.Rel(fs.root, abs)
	if err != nil || rel == ".." || (len(rel) >= 3 && rel[:3] == ".."+string(filepath.Separator)) {
		return "", storage.ErrInvalidKey
	}
	return abs, nil
}

func (fs *LocalFS) List(ctx context.Context, prefix string) (storage.Iterator, error) {
	prefixAbs, err := fs.resolve(prefix)
	if err != nil {
		return nil, err
	}
	st, statErr := os.Stat(prefixAbs)
	if statErr != nil {
		if os.IsNotExist(statErr) {
			return &localIter{done: true}, nil
		}
		return nil, statErr
	}
	if !st.IsDir() {
		// Listing a single file yields just that one entry.
		return &localIter{
			fs:      fs,
			pending: []string{prefixAbs},
		}, nil
	}
	return &localIter{
		fs:      fs,
		pending: []string{prefixAbs},
	}, nil
}

// localIter is a depth-first iterator over a directory tree. It reads
// each directory eagerly via os.ReadDir and pushes children onto a
// stack; for very large trees this is O(depth) memory rather than
// O(total entries), at the cost of one ReadDir call per directory.
//
// What it cannot read it steps over and names at the end, in a
// storage.UnreadError: one lost+found at the top of a drive must not hide
// the books beside it.
type localIter struct {
	fs      *LocalFS
	pending []string
	unread  storage.UnreadError
	done    bool
	closed  bool
}

// skip records a path that could not be read.
func (it *localIter) skip(abs string, err error) error {
	key, relErr := filepath.Rel(it.fs.root, abs)
	if relErr != nil {
		return relErr
	}
	if it.unread.Err == nil {
		it.unread.Err = err
	}
	it.unread.Keys = append(it.unread.Keys, filepath.ToSlash(key))
	return nil
}

func (it *localIter) Next(ctx context.Context) (storage.ObjectInfo, error) {
	if it.closed {
		return storage.ObjectInfo{}, fmt.Errorf("iterator closed")
	}
	for !it.done {
		if err := ctx.Err(); err != nil {
			return storage.ObjectInfo{}, err
		}
		if len(it.pending) == 0 {
			it.done = true
			if it.unread.Err != nil {
				return storage.ObjectInfo{}, &it.unread
			}
			return storage.ObjectInfo{}, io.EOF
		}
		// Pop.
		n := len(it.pending) - 1
		next := it.pending[n]
		it.pending = it.pending[:n]

		st, err := os.Stat(next)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			if err := it.skip(next, err); err != nil {
				return storage.ObjectInfo{}, err
			}
			continue
		}
		if st.IsDir() {
			entries, err := os.ReadDir(next)
			if err != nil {
				if err := it.skip(next, err); err != nil {
					return storage.ObjectInfo{}, err
				}
				continue
			}
			for _, e := range entries {
				it.pending = append(it.pending, filepath.Join(next, e.Name()))
			}
			continue
		}
		rel, err := filepath.Rel(it.fs.root, next)
		if err != nil {
			return storage.ObjectInfo{}, err
		}
		return storage.ObjectInfo{
			Key:     filepath.ToSlash(rel),
			Size:    st.Size(),
			ModTime: st.ModTime(),
		}, nil
	}
	return storage.ObjectInfo{}, io.EOF
}

func (it *localIter) Close() error {
	it.closed = true
	it.pending = nil
	return nil
}

func (fs *LocalFS) Head(ctx context.Context, key string) (storage.ObjectInfo, error) {
	abs, err := fs.resolve(key)
	if err != nil {
		return storage.ObjectInfo{}, err
	}
	st, err := os.Stat(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return storage.ObjectInfo{}, errors.Join(storage.ErrNotFound, err)
		}
		return storage.ObjectInfo{}, err
	}
	return storage.ObjectInfo{
		Key:     key,
		Size:    st.Size(),
		ModTime: st.ModTime(),
	}, nil
}

func (fs *LocalFS) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	abs, err := fs.resolve(key)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, errors.Join(storage.ErrNotFound, err)
		}
		return nil, err
	}
	return f, nil
}

// Put writes r to key atomically using write-temp-then-rename.
// LocalFS ignores WithContentType (no xattr storage).
func (fs *LocalFS) Put(ctx context.Context, key string, r io.Reader, opts ...storage.PutOption) (storage.PutResult, error) {
	abs, err := fs.resolve(key)
	if err != nil {
		return storage.PutResult{}, err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return storage.PutResult{}, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(abs), filepath.Base(abs)+".*.tmp")
	if err != nil {
		return storage.PutResult{}, err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()

	if _, err := io.Copy(tmp, r); err != nil {
		_ = tmp.Close()
		return storage.PutResult{}, err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return storage.PutResult{}, err
	}
	if err := tmp.Close(); err != nil {
		return storage.PutResult{}, err
	}
	if err := os.Rename(tmpName, abs); err != nil {
		return storage.PutResult{}, err
	}
	return storage.PutResult{}, nil
}
func (fs *LocalFS) Delete(ctx context.Context, key string) error {
	abs, err := fs.resolve(key)
	if err != nil {
		return err
	}
	if err := os.Remove(abs); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// localSource wraps *os.File with Size() so it satisfies storage.Source.
// *os.File already provides ReadAt + Close.
type localSource struct {
	*os.File
	size int64
}

func (s *localSource) Size() int64 { return s.size }

// Open returns a random-access view of the object at key. Returns
// ErrNotFound when missing. Callers must Close the returned Source.
func (fs *LocalFS) Open(ctx context.Context, key string) (storage.Source, error) {
	abs, err := fs.resolve(key)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, errors.Join(storage.ErrNotFound, err)
		}
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return &localSource{File: f, size: st.Size()}, nil
}

// MovePrefix relocates everything under oldPrefix to newPrefix with a
// single rename(2) on the directory, after creating the destination's
// parent. That is atomic on a local filesystem, so both halves of the
// MoveResult come back empty: there is no partial write to reclaim and
// no source left behind for the caller to schedule a delete for.
//
// The rename is deliberately not a copy-then-unlink fallback for the
// cross-filesystem case. A library's folders live under one root, so a
// prefix move never crosses a device; if one somehow did, EXDEV is a
// real answer the caller should see rather than a reason to silently
// duplicate a whole book folder.
func (fs *LocalFS) MovePrefix(ctx context.Context, oldPrefix, newPrefix string) error {
	srcAbs, err := fs.resolve(oldPrefix)
	if err != nil {
		return err
	}
	dstAbs, err := fs.resolve(newPrefix)
	if err != nil {
		return err
	}
	if _, err := os.Stat(srcAbs); err != nil {
		if os.IsNotExist(err) {
			return errors.Join(storage.ErrNotFound, err)
		}
		return err
	}
	if srcAbs == dstAbs {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dstAbs), 0o755); err != nil {
		return err
	}
	return os.Rename(srcAbs, dstAbs)
}
