// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package otastore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"thingfabric.dev/go-fabric/bdx/otaimage"
	"thingfabric.dev/go-fabric/controller/softwareupdate"
)

func open(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func perm(t *testing.T, path string) fs.FileMode {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()
}

// TestStoreFiles: Put, Get, List, Delete and the refused names, the
// modes on disk, and a reopened store listing what the first wrote.
func TestStoreFiles(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "ota")
	s := open(t, dir)
	if runtime.GOOS != "windows" {
		if p := perm(t, dir); p != 0o700 {
			t.Errorf("dir mode %v, want 0700", p)
		}
		if p := perm(t, s.UploadDir()); p != 0o700 {
			t.Errorf("uploads mode %v, want 0700", p)
		}
	}
	for _, c := range []struct{ name, data string }{
		{"fff1.8001.local.2", "image"},
		{"fff1.8001.local.2.meta", "1"},
		{"fff1.8001.prod.3", "other"},
	} {
		if err := s.Put(ctx, c.name, []byte(c.data)); err != nil {
			t.Fatal(err)
		}
		got, err := s.Get(ctx, c.name)
		if err != nil || string(got) != c.data {
			t.Fatalf("Get %s = %q, %v", c.name, got, err)
		}
		if runtime.GOOS != "windows" {
			if p := perm(t, filepath.Join(dir, c.name)); p != 0o600 {
				t.Errorf("%s mode %v, want 0600", c.name, p)
			}
		}
	}
	if err := s.Put(ctx, "fff1.8001.local.2", []byte("replaced")); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(ctx, "fff1.8001.local.2"); string(got) != "replaced" {
		t.Errorf("Put does not replace: %q", got)
	}
	for _, bad := range []string{"", ".hidden", "../x", "a/b", `a\b`, ".tmp-1"} {
		if err := s.Put(ctx, bad, nil); err == nil {
			t.Errorf("Put %q accepted", bad)
		}
		if _, err := s.Get(ctx, bad); err == nil {
			t.Errorf("Get %q accepted", bad)
		}
		if err := s.Delete(ctx, bad); err == nil {
			t.Errorf("Delete %q accepted", bad)
		}
		if _, err := s.OpenBlob(ctx, bad); err == nil {
			t.Errorf("OpenBlob %q accepted", bad)
		}
	}
	if _, err := s.Get(ctx, "fff1.8001.local.9"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing Get: %v, want fs.ErrNotExist", err)
	}
	if _, err := s.OpenBlob(ctx, "fff1.8001.local.9"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing OpenBlob: %v, want fs.ErrNotExist", err)
	}
	if err := s.Delete(ctx, "fff1.8001.prod.3"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, "fff1.8001.prod.3"); err != nil {
		t.Errorf("a second Delete: %v", err)
	}
	want := []string{"fff1.8001.local.2", "fff1.8001.local.2.meta"}
	if got, err := s.List(ctx); err != nil || !slices.Equal(got, want) {
		t.Errorf("List = %v, %v; want %v", got, err, want)
	}
	if got, err := open(t, dir).List(ctx); err != nil || !slices.Equal(got, want) {
		t.Errorf("List after reopening = %v, %v; want %v", got, err, want)
	}
}

// TestStoreCrashLeftovers: a write cut short leaves a temporary file and
// no file under the real name; the next Open removes it, and the staged
// uploads of the earlier run, and keeps everything else (for the uploads,
// matterjs-server's cleanupOrphans tests,
// packages/ws-controller/test/OtaUploadRegistryTest.ts:323-341 at 8e5c5ea4).
func TestStoreCrashLeftovers(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "ota")
	s := open(t, dir)
	w, err := s.CreateBlob(ctx, "fff1.8001.local.2")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("half an image")); err != nil {
		t.Fatal(err)
	}
	// The crash: neither Commit nor Abort; a crashed process holds no
	// handle (Windows cannot remove an open file).
	defer func() { _ = w.(*writer).f.Close() }()
	if _, err := s.Get(ctx, "fff1.8001.local.2"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("an uncommitted write is visible: %v", err)
	}
	if got, _ := s.List(ctx); len(got) != 0 {
		t.Fatalf("List shows %v during a write", got)
	}
	staged := filepath.Join(s.UploadDir(), "0123456789abcdef0123456789abcdef.ota")
	kept := filepath.Join(s.UploadDir(), "notes.txt")
	for _, p := range []string{staged, kept} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Put(ctx, "fff1.8001.local.1", []byte("whole")); err != nil {
		t.Fatal(err)
	}
	_ = w.(*writer).f.Close()
	s = open(t, dir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), tempPrefix) {
			t.Errorf("leftover %s not removed", e.Name())
		}
	}
	if _, err := os.Stat(staged); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("staged upload not removed: %v", err)
	}
	if _, err := os.Stat(kept); err != nil {
		t.Errorf("a file that is no staged upload was removed: %v", err)
	}
	if got, _ := s.Get(ctx, "fff1.8001.local.1"); string(got) != "whole" {
		t.Errorf("the committed file is %q", got)
	}
}

// TestStoreAbort: an aborted write leaves the file as it was and no
// temporary file; a write after Commit or Abort is refused.
func TestStoreAbort(t *testing.T) {
	ctx := context.Background()
	s := open(t, filepath.Join(t.TempDir(), "ota"))
	if err := s.Put(ctx, "a.b.local.1", []byte("old")); err != nil {
		t.Fatal(err)
	}
	w, err := s.CreateBlob(ctx, "a.b.local.1")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("new"))
	if err := w.Abort(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := w.Abort(t.Context()); err != nil {
		t.Errorf("a second Abort: %v", err)
	}
	if _, err := w.Write([]byte("x")); err == nil {
		t.Error("a write after Abort")
	}
	if err := w.Commit(t.Context()); err == nil {
		t.Error("a Commit after Abort")
	}
	if got, _ := s.Get(ctx, "a.b.local.1"); string(got) != "old" {
		t.Errorf("after Abort %q, want old", got)
	}
	entries, _ := os.ReadDir(s.Dir())
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), tempPrefix) {
			t.Errorf("Abort left %s", e.Name())
		}
	}
}

// TestStoreConcurrentWriters: writers of one name, not serialised by the
// caller, each commit whole; the file is one of their contents, never a
// mix, and no temporary file is left. The store serialises the renames
// (two at once onto one name fail on Windows).
func TestStoreConcurrentWriters(t *testing.T) {
	ctx := context.Background()
	s := open(t, filepath.Join(t.TempDir(), "ota"))
	const writers = 8
	contents := make([][]byte, writers)
	for i := range contents {
		contents[i] = bytes.Repeat([]byte{byte('a' + i)}, 64<<10)
	}
	var wg sync.WaitGroup
	for i := range writers {
		wg.Go(func() {
			if err := s.Put(ctx, "a.b.local.1", contents[i]); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	got, err := s.Get(ctx, "a.b.local.1")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(contents, func(c []byte) bool { return bytes.Equal(c, got) }) {
		t.Error("the file mixes the writers' bytes")
	}
	if names, _ := s.List(ctx); !slices.Equal(names, []string{"a.b.local.1"}) {
		t.Errorf("List = %v", names)
	}
}

// pattern is a reader of n bytes generated on the fly, never held whole.
type pattern struct{ n, off int64 }

func (p *pattern) Read(b []byte) (int, error) {
	if p.off >= p.n {
		return 0, io.EOF
	}
	if rest := p.n - p.off; int64(len(b)) > rest {
		b = b[:rest]
	}
	for i := range b {
		b[i] = byte((p.off + int64(i)) * 7)
	}
	p.off += int64(len(b))
	return len(b), nil
}

// TestStoreStreamsLargeFiles: a 200 MiB file goes in through CreateBlob
// and out through OpenBlob in chunks, and the heap does not grow by
// anything near its size.
func TestStoreStreamsLargeFiles(t *testing.T) {
	if testing.Short() {
		t.Skip("writes 200 MiB")
	}
	const size = 200 << 20
	ctx := context.Background()
	s := open(t, filepath.Join(t.TempDir(), "ota"))
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	w, err := s.CreateBlob(ctx, "a.b.prod.1")
	if err != nil {
		t.Fatal(err)
	}
	in := sha256.New()
	if _, err := io.CopyBuffer(io.MultiWriter(w, in), &pattern{n: size}, make([]byte, 1<<20)); err != nil {
		t.Fatal(err)
	}
	if err := w.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	b, err := s.OpenBlob(ctx, "a.b.prod.1")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.(io.Closer).Close() }()
	if b.Size() != size {
		t.Fatalf("Size %d, want %d", b.Size(), size)
	}
	out := sha256.New()
	if _, err := io.CopyBuffer(out, io.NewSectionReader(b, 0, b.Size()), make([]byte, 1<<20)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(in.Sum(nil), out.Sum(nil)) {
		t.Fatal("the bytes read back differ")
	}
	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	if grown := int64(after.HeapInuse) - int64(before.HeapInuse); grown > 32<<20 {
		t.Errorf("heap grew by %d bytes for a %d-byte file", grown, size)
	}
}

func testImage(t *testing.T, version uint32) []byte {
	t.Helper()
	img, err := otaimage.Create(otaimage.CreateOptions{
		VendorID: 0xFFF1, ProductID: 0x8001, SoftwareVersion: version, SoftwareVersionString: "v" + string(rune('0'+version)),
		Payload: bytes.Repeat([]byte{0x5A, 0xA5}, 4096),
	})
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// TestStoreUnderImages: go-fabric's image store over this one keeps a
// local image across a restart (a new store and a new softwareupdate.Images
// over the same directory) and opens it in place for BDX.
func TestStoreUnderImages(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "ota")
	img := testImage(t, 2)
	info, err := softwareupdate.UpdateInfoFromImage(bytes.NewReader(img), softwareupdate.LocalImageOptions{})
	if err != nil {
		t.Fatal(err)
	}
	images := softwareupdate.NewImages(softwareupdate.ImagesConfig{Blobs: open(t, dir)})
	st, err := images.Store(ctx, img, softwareupdate.ModeLocal, &info)
	if err != nil {
		t.Fatal(err)
	}
	images = softwareupdate.NewImages(softwareupdate.ImagesConfig{Blobs: open(t, dir)})
	found := images.Find(ctx, softwareupdate.FindOptions{})
	if len(found) != 1 || found[0].Filename != st.Filename || found[0].SoftwareVersion != 2 || found[0].Mode != softwareupdate.ModeLocal {
		t.Fatalf("Find after a restart = %+v, want %s", found, st.Filename)
	}
	b, err := images.Open(ctx, st.Filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := b.(*blob); !ok {
		t.Errorf("Open returned %T, not the file read in place", b)
	}
	got := make([]byte, b.Size())
	if _, err := b.ReadAt(got, 0); err != nil && !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	if c, ok := b.(io.Closer); ok {
		_ = c.Close()
	}
	if !bytes.Equal(got, img) {
		t.Error("the opened image differs from the stored one")
	}
	if n, err := images.Delete(ctx, softwareupdate.DeleteOptions{Filename: st.Filename}); err != nil || n != 1 {
		t.Errorf("Delete = %d, %v", n, err)
	}
	if names, _ := open(t, dir).List(ctx); len(names) != 0 {
		t.Errorf("files left after Delete: %v", names)
	}
}

// TestPrepareDirRefuses: a file, or a link, where the directory belongs
// is refused, and a directory too open is narrowed to 0700.
func TestPrepareDirRefuses(t *testing.T) {
	base := t.TempDir()
	file := filepath.Join(base, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := PrepareDir(file); err == nil {
		t.Error("a file accepted as the directory")
	}
	if _, err := Open(file); err == nil {
		t.Error("Open over a file")
	}
	if runtime.GOOS == "windows" {
		return
	}
	target := filepath.Join(base, "target")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := PrepareDir(link); err == nil {
		t.Error("a link accepted as the directory")
	}
	open := filepath.Join(base, "open")
	if err := os.Mkdir(open, 0o755); err != nil { //nolint:gosec // the test's too-open directory
		t.Fatal(err)
	}
	if err := PrepareDir(open); err != nil {
		t.Fatal(err)
	}
	if p := perm(t, open); p != 0o700 {
		t.Errorf("mode %v after PrepareDir, want 0700", p)
	}
}

func TestIsStagedUpload(t *testing.T) {
	for name, want := range map[string]bool{
		"0123456789abcdef0123456789abcdef.ota":  true,
		"0123456789ABCDEF0123456789abcdef.ota":  false,
		"0123456789abcdef0123456789abcde.ota":   false,
		"0123456789abcdef0123456789abcdef.otax": false,
		"0123456789abcdef0123456789abcdef":      false,
		"zz23456789abcdef0123456789abcdef.ota":  false,
	} {
		if got := IsStagedUpload(name); got != want {
			t.Errorf("IsStagedUpload(%q) = %v, want %v", name, got, want)
		}
	}
}

// TestStoreReplaceWhileRead: a name stored again while a reader has it
// open (a BDX transfer). Unix: the commit succeeds and the reader keeps
// reading the old bytes. Windows: the file cannot be replaced while open;
// the commit fails, the reader's file is left as it was and no temporary
// file stays (the semantics Store's doc names).
func TestStoreReplaceWhileRead(t *testing.T) {
	ctx := context.Background()
	s := open(t, filepath.Join(t.TempDir(), "ota"))
	if err := s.Put(ctx, "a.b.local.1", []byte("old")); err != nil {
		t.Fatal(err)
	}
	b, err := s.OpenBlob(ctx, "a.b.local.1")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.(io.Closer).Close() }()
	err = s.Put(ctx, "a.b.local.1", []byte("new"))
	buf := make([]byte, 3)
	if _, rerr := b.ReadAt(buf, 0); rerr != nil && !errors.Is(rerr, io.EOF) {
		t.Fatal(rerr)
	}
	if string(buf) != "old" {
		t.Errorf("the reader reads %q, want old", buf)
	}
	want := "new"
	if runtime.GOOS == "windows" {
		if err == nil {
			t.Fatal("replaced a file open for reading on Windows")
		}
		want = "old"
	} else if err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(ctx, "a.b.local.1"); string(got) != want {
		t.Errorf("after the commit %q, want %q", got, want)
	}
	entries, _ := os.ReadDir(s.Dir())
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), tempPrefix) {
			t.Errorf("left %s", e.Name())
		}
	}
}

// TestStoreLeftoverThatStays: a staged upload that cannot be removed is no
// reason not to open.
func TestStoreLeftoverThatStays(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs directory permissions that bind")
	}
	dir := filepath.Join(t.TempDir(), "ota")
	s := open(t, dir)
	if err := s.Orphans(); err != nil {
		t.Fatal(err)
	}
	staged := filepath.Join(s.UploadDir(), "0123456789abcdef0123456789abcdef.ota")
	if err := os.WriteFile(staged, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(s.UploadDir(), 0o500); err != nil { //nolint:gosec // a directory needs its x bit
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(s.UploadDir(), 0o700) }) //nolint:gosec // as above
	s = open(t, dir)
	if err := s.Orphans(); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("Orphans: %v", err)
	}
	if err := s.Put(context.Background(), "fff1.8001.local.1", []byte("whole")); err != nil {
		t.Fatal(err)
	}
}
