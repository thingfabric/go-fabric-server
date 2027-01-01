// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

// Package otastore is the server's OTA image store on disk:
// the files of go-fabric's image store (softwareupdate.Images) under
// <storage-path>/ota/, written to a temporary name, synced and renamed, so
// a crash leaves no half image under a real name, and read in place, so a
// BDX transfer and a ledger download never hold an image whole in memory.
// It implements softwareupdate.Blobs and its streaming side,
// softwareupdate.BlobStreamer (go-fabric controller/softwareupdate/images.go:121-164
// at v0.34.0), and keeps the staging directory of the uploads
// (<storage-path>/ota/uploads/).
package otastore

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"thingfabric.dev/go-fabric/bdx"
	"thingfabric.dev/go-fabric/controller/softwareupdate"
)

// UploadsDir is the staging directory of the uploads inside the store's
// directory.
const UploadsDir = "uploads"

// tempPrefix starts the name of a file being written. No name of go-fabric's
// store starts with a dot (<vid hex>.<pid hex>.<mode>.<version>, and its
// .meta and .origin records), so a temporary file never shadows one.
const tempPrefix = ".tmp-"

// Store is the image files under one directory. Safe for concurrent use:
// every write goes to a temporary file of its own and replaces the file
// by a rename, so two writers of one name never mix their bytes and a
// reader sees the old file or the new one, whole. The store serialises
// the renames of its commits itself (two renames onto one name at once
// fail on Windows); go-fabric's store serialises the writers of one name
// besides (controller/softwareupdate/images.go:263-318 at v0.34.0).
//
// An open file on Windows: a file being read (OpenBlob, a BDX transfer;
// Get, while it reads) cannot be replaced or removed there, where Unix
// lets the reader keep the old file. Commit onto such a name then fails
// with the rename's error, the temporary file removed and the file being
// read left as it was (an upload of an image under the name being served
// — its vendor, product, mode and version — is answered "Failed to store
// OTA image" and can be repeated once the transfer ended); Delete fails
// the same way. No retry loop here: the reader may hold the file for the
// whole transfer.
type Store struct {
	dir string
	// orphans is why leftovers of an earlier run are still there (Orphans).
	orphans error
	// commitMu serialises the commits' renames (Commit).
	commitMu sync.Mutex
}

var (
	_ softwareupdate.Blobs        = (*Store)(nil)
	_ softwareupdate.BlobStreamer = (*Store)(nil)
)

// Open opens the store under dir: the directory and its staging directory
// are created owner-only (0700) when missing and must be directories of
// this process's user; the temporary files a crash left behind, and the
// staged uploads of an earlier run, are removed; one that cannot be removed is
// no error ([Store.Orphans]).
func Open(dir string) (*Store, error) {
	if err := PrepareDir(dir); err != nil {
		return nil, err
	}
	if err := PrepareDir(filepath.Join(dir, UploadsDir)); err != nil {
		return nil, err
	}
	s := &Store{dir: dir}
	s.orphans = s.removeOrphans()
	return s, nil
}

// Orphans is why files of an earlier run could not be removed at Open; nil when
// none is left.
func (s *Store) Orphans() error { return s.orphans }

// Dir is the store's directory.
func (s *Store) Dir() string { return s.dir }

// UploadDir is the staging directory of the uploads.
func (s *Store) UploadDir() string { return filepath.Join(s.dir, UploadsDir) }

// PrepareDir creates dir owner-only (0700) when missing and refuses it when
// it is a link, a file or another user's: whoever owned the target would
// decide where the images and uploads go. A port of matterjs-server's
// #prepareStagingDir (packages/ws-controller/src/controller/OtaUploadRegistry.ts:293-309
// at 8e5c5ea4), here for the store's directory too; narrowing a directory
// too open is this package's own.
func PrepareDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("otastore: %w", err)
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("otastore: %w", err)
	}
	if !fi.IsDir() {
		return fmt.Errorf("otastore: %s is not a directory", dir)
	}
	if uid, ok := fileOwner(fi); ok && uid != os.Getuid() {
		return fmt.Errorf("otastore: %s is owned by uid %d, not by this process (uid %d)", dir, uid, os.Getuid())
	}
	if fi.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(dir, 0o700); err != nil { //nolint:gosec // a directory: owner rwx, nobody else
			return fmt.Errorf("otastore: %w", err)
		}
	}
	return nil
}

// IsStagedUpload reports whether name is a staged upload's file name: the
// 32 hex digits of an upload id and .ota, as matterjs-server names it
// (STAGED_UPLOAD_NAME, packages/ws-controller/src/controller/OtaUploadRegistry.ts:27
// at 8e5c5ea4).
func IsStagedUpload(name string) bool {
	id, ok := strings.CutSuffix(name, ".ota")
	if !ok || len(id) != 32 {
		return false
	}
	for _, c := range id {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// removeOrphans removes the temporary files of writes a crash cut short
// and the staged uploads of an earlier run, the latter as matterjs-server's
// cleanupOrphans (OtaUploadRegistry.ts:264-286 at 8e5c5ea4).
func (s *Store) removeOrphans() error {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return fmt.Errorf("otastore: %w", err)
	}
	var errs []error
	for _, e := range entries {
		if e.Type().IsRegular() && strings.HasPrefix(e.Name(), tempPrefix) {
			errs = append(errs, removeFile(filepath.Join(s.dir, e.Name())))
		}
	}
	staged, err := os.ReadDir(s.UploadDir())
	if err != nil {
		return fmt.Errorf("otastore: %w", err)
	}
	for _, e := range staged {
		if e.Type().IsRegular() && IsStagedUpload(e.Name()) {
			errs = append(errs, removeFile(filepath.Join(s.UploadDir(), e.Name())))
		}
	}
	return errors.Join(errs...)
}

func removeFile(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("otastore: %w", err)
	}
	return nil
}

// path is the file of name; a name that is not a plain file name of the
// store's is refused.
func (s *Store) path(name string) (string, error) {
	if name == "" || name != filepath.Base(name) || strings.HasPrefix(name, ".") || strings.ContainsAny(name, `/\`) {
		return "", fmt.Errorf("otastore: invalid file name %q", name)
	}
	return filepath.Join(s.dir, name), nil
}

// Put implements softwareupdate.Blobs: data replaces the file name whole.
func (s *Store) Put(ctx context.Context, name string, data []byte) error {
	w, err := s.CreateBlob(ctx, name)
	if err != nil {
		return err
	}
	if _, err := w.Write(data); err != nil {
		_ = w.Abort(context.WithoutCancel(ctx))
		return err
	}
	return w.Commit(ctx)
}

// Get implements softwareupdate.Blobs; a missing file wraps fs.ErrNotExist.
func (s *Store) Get(_ context.Context, name string) ([]byte, error) {
	p, err := s.path(name)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p) //nolint:gosec // p is a plain name under the store's directory (Store.path)
	if err != nil {
		return nil, fmt.Errorf("otastore: %w", err)
	}
	return b, nil
}

// Delete implements softwareupdate.Blobs; a missing file is no error.
func (s *Store) Delete(_ context.Context, name string) error {
	p, err := s.path(name)
	if err != nil {
		return err
	}
	return removeFile(p)
}

// List implements softwareupdate.Blobs: the store's files, sorted, without
// the temporary files and the staging directory.
func (s *Store) List(context.Context) ([]string, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, fmt.Errorf("otastore: %w", err)
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.Type().IsRegular() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		out = append(out, e.Name())
	}
	slices.Sort(out)
	return out, nil
}

// CreateBlob implements softwareupdate.BlobStreamer: the bytes go to a
// temporary file (0600) of the store's directory; Commit syncs it and
// renames it to name, Abort removes it.
func (s *Store) CreateBlob(_ context.Context, name string) (softwareupdate.BlobWriter, error) {
	p, err := s.path(name)
	if err != nil {
		return nil, err
	}
	var suffix [8]byte
	_, _ = rand.Read(suffix[:])
	tmp := filepath.Join(s.dir, tempPrefix+hex.EncodeToString(suffix[:]))
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // a random name under the store's directory
	if err != nil {
		return nil, fmt.Errorf("otastore: %w", err)
	}
	return &writer{f: f, tmp: tmp, dst: p, s: s}, nil
}

// OpenBlob implements softwareupdate.BlobStreamer: the file, read in place;
// the caller closes it (bdx.Blob and io.Closer).
func (s *Store) OpenBlob(_ context.Context, name string) (bdx.Blob, error) {
	p, err := s.path(name)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(p) //nolint:gosec // p is a plain name under the store's directory (Store.path)
	if err != nil {
		return nil, fmt.Errorf("otastore: %w", err)
	}
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("otastore: %w", err)
	}
	return &blob{File: f, size: fi.Size()}, nil
}

// blob is an open file of the store: io.ReaderAt, Size and io.Closer.
type blob struct {
	*os.File
	size int64
}

func (b *blob) Size() int64 { return b.size }

// writer is one file being written.
type writer struct {
	f        *os.File
	tmp, dst string
	s        *Store
	done     bool
}

func (w *writer) Write(p []byte) (int, error) {
	if w.done {
		return 0, errors.New("otastore: write after commit or abort")
	}
	n, err := w.f.Write(p)
	if err != nil {
		return n, fmt.Errorf("otastore: %w", err)
	}
	return n, nil
}

// Commit syncs the file, renames it over name and syncs the directory, so
// the rename survives a crash.
func (w *writer) Commit(context.Context) error {
	if w.done {
		return errors.New("otastore: commit after commit or abort")
	}
	w.done = true
	if err := w.f.Sync(); err != nil {
		_ = w.f.Close()
		_ = os.Remove(w.tmp)
		return fmt.Errorf("otastore: %w", err)
	}
	if err := w.f.Close(); err != nil {
		_ = os.Remove(w.tmp)
		return fmt.Errorf("otastore: %w", err)
	}
	w.s.commitMu.Lock()
	defer w.s.commitMu.Unlock()
	if err := os.Rename(w.tmp, w.dst); err != nil {
		_ = os.Remove(w.tmp)
		return fmt.Errorf("otastore: %w", err)
	}
	if err := syncDir(w.s.dir); err != nil {
		// The rename is not known durable: the image is taken back, so a
		// failed Commit always leaves no file under the name.
		_ = os.Remove(w.dst)
		return err
	}
	return nil
}

// Abort removes the temporary file; nothing after Commit.
func (w *writer) Abort(context.Context) error {
	if w.done {
		return nil
	}
	w.done = true
	_ = w.f.Close()
	return removeFile(w.tmp)
}

// syncDir syncs a directory's entries; a platform that cannot sync a
// directory (Windows) is no error.
func syncDir(dir string) error {
	d, err := os.Open(dir) //nolint:gosec // the store's own directory
	if err != nil {
		return fmt.Errorf("otastore: %w", err)
	}
	defer func() { _ = d.Close() }()
	if err := d.Sync(); err != nil && !errors.Is(err, os.ErrInvalid) && !isUnsupported(err) {
		return fmt.Errorf("otastore: %w", err)
	}
	return nil
}
