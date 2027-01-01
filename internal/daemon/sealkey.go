// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-fabric-server/controllerapi"
	"thingfabric.dev/go-fabric-server/internal/sealfile"
)

// sealKeySize is the key's length: go-fabric's AES-256-GCM sealer takes 32
// bytes (controller/seal.go:29-36 at v0.28.0).
const sealKeySize = 32

// sealing is --seal-key-file and --seal-key-previous-file (#76): the one
// sealer of the controller's database and of every device node's store
// (controller.Config.Sealer is "the same sealer node.Store.Sealer takes",
// controller/controller.go:159-161 at v0.28.0), and the previous key the
// start reseals each store from. A nil *sealing is sealing off.
type sealing struct {
	path     string
	current  node.Sealer
	previous node.Sealer
	log      *slog.Logger

	mu sync.Mutex
	// created: this start wrote the key file; opened: a store opened under
	// it since. A first open that fails ErrUnseal under a key just created
	// means the store was sealed under a key that is gone, and the file is
	// removed again.
	created, opened bool
	// lost: that key file was removed again, so nothing more may be sealed
	// under the key (usable).
	lost bool
	// resealed are the node store files Reseal ran on in this run: an
	// erase starts a node on the same file again, which needs no second
	// try.
	resealed map[string]bool
	// previousPath and removePrevious are --seal-key-previous-file and
	// --seal-key-previous-remove; kept are the reasons this start keeps
	// the previous key file (a reseal that ended with an error, a store
	// that did not open).
	previousPath string
	removePrev   bool
	kept         []string
	// dir is --storage-path, whose stores and settings files
	// removePrevious checks; stores are the store files (fabric-server.db,
	// the device nodes') that opened under the current key in this start.
	dir    string
	stores map[string]bool
}

// openSealing reads the key files; nil without --seal-key-file. A missing
// key file is created with a new random key (go-fabric's reference
// controller does the same, examples/reference-controller/cli/sealkey.go:22-87
// at v0.28.0); the previous key's file must exist. A key file readable by
// group or others is refused.
func openSealing(c Config, log *slog.Logger) (*sealing, error) {
	if c.SealKeyPreviousRemove && c.SealKeyPreviousFile == "" {
		return nil, errors.New("--seal-key-previous-remove needs --seal-key-previous-file, the key file it removes after the rotation")
	}
	if c.SealKeyFile == "" {
		if c.SealKeyPreviousFile != "" {
			return nil, errors.New("--seal-key-previous-file needs --seal-key-file, the key the stores move to")
		}
		return nil, nil
	}
	key, err := readSealKey(c.SealKeyFile, log)
	if errors.Is(err, errBlankKey) {
		if err = dropBlankKey(c, log); err == nil {
			err = fs.ErrNotExist
		}
	}
	created := false
	if errors.Is(err, fs.ErrNotExist) {
		key, err = createSealKey(c.SealKeyFile)
		created = err == nil
	}
	if err != nil {
		return nil, fmt.Errorf("--seal-key-file: %w", err)
	}
	if !created {
		keyDurable(c.SealKeyFile, log)
	}
	s := &sealing{
		path: c.SealKeyFile, log: log, created: created, resealed: map[string]bool{}, previousPath: c.SealKeyPreviousFile, removePrev: c.SealKeyPreviousRemove,
		dir: c.StoragePath, stores: map[string]bool{},
	}
	if s.current, err = controller.NewAESGCMSealer(key); err != nil {
		return nil, fmt.Errorf("--seal-key-file: %w", err)
	}
	if created {
		log.Warn("fabricserver.seal.key_created", slog.String("path", c.SealKeyFile),
			slog.String("reason", "a new key: keep a copy outside the storage directory's backup; without it the sealed stores do not open"))
	}
	if c.SealKeyPreviousFile != "" {
		prev, err := readSealKey(c.SealKeyPreviousFile, log)
		if err != nil {
			return nil, fmt.Errorf("--seal-key-previous-file: %w", err)
		}
		keyDurable(c.SealKeyPreviousFile, log)
		if bytes.Equal(prev, key) {
			return nil, errors.New("--seal-key-previous-file holds the key of --seal-key-file: nothing to rotate")
		}
		if s.previous, err = controller.NewAESGCMSealer(prev); err != nil {
			return nil, fmt.Errorf("--seal-key-previous-file: %w", err)
		}
	}
	return s, nil
}

// readSealKey reads a key file: 64 hex digits, surrounding white space
// ignored (the reference's format, go-fabric v0.32.0
// examples/reference-controller/cli/sealkey.go:54-66), owner-only; one of
// another user is logged.
func readSealKey(path string, log *slog.Logger) ([]byte, error) {
	b, fi, err := readSecretFile(path)
	if err != nil {
		return nil, err
	}
	warnForeignOwner(path, fi, "fabricserver.seal.key_foreign_owner", log)
	if blank(b) {
		return nil, fmt.Errorf("%s: %w", path, errBlankKey)
	}
	key, err := hex.DecodeString(string(bytes.TrimSpace(b)))
	if err != nil || len(key) != sealKeySize {
		return nil, fmt.Errorf("%s: want %d bytes as %d hex digits", path, sealKeySize, 2*sealKeySize)
	}
	return key, nil
}

// errBlankKey is readSealKey's answer to a file without content.
var errBlankKey = errors.New("the key file has no content")

// dropBlankKey removes a blank --seal-key-file, so that a new key is created,
// when nothing in --storage-path can be sealed under the key it held; else the
// file stays and the error names the way out.
func dropBlankKey(c Config, log *slog.Logger) error {
	at, err := maybeSealed(c.StoragePath)
	if err != nil {
		return err
	}
	if at != "" {
		return fmt.Errorf("%s: %w, and %s may be sealed under the key it held: put the copy of the key there; if it never held one (a power cut during its creation), remove the file and the next start creates a key", c.SealKeyFile, errBlankKey, filepath.Join(c.StoragePath, at))
	}
	removed, err := removeBlank(c.SealKeyFile)
	if err == nil && !removed {
		err = fmt.Errorf("%s: %w", c.SealKeyFile, errBlankKey)
	}
	if err != nil {
		return err
	}
	log.Warn("fabricserver.seal.key_blank", slog.String("path", c.SealKeyFile),
		slog.String("reason", "the key file has no content, as a power cut during its creation leaves it, and nothing is stored that it could have sealed: a new key is created"))
	return nil
}

// maybeSealed names a file of the storage directory dir that can hold
// something sealed: a database or its snapshot with any content, or a sealed
// settings file; "" when there is none.
func maybeSealed(dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	for _, e := range entries {
		name := e.Name()
		switch {
		case strings.HasSuffix(strings.TrimSuffix(name, snapshotSuffix), ".db"):
			if fi, err := e.Info(); err != nil || fi.Size() > 0 {
				return name, nil //nolint:nilerr // a file whose size is unknown may hold something
			}
		case slices.Contains(settingsFiles, name):
			if b, err := os.ReadFile(filepath.Join(dir, name)); err != nil || sealfile.IsSealed(b) { //nolint:gosec // the operator's --storage-path
				return name, nil //nolint:nilerr // as above
			}
		}
	}
	return "", nil
}

// syncSecret is syncSecretFile; a variable so a test can watch it and make it
// fail.
var syncSecret = syncSecretFile

// syncSecretFile makes the file at path and its name durable. Windows syncs no
// file opened for reading.
func syncSecretFile(path string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	f, err := os.Open(path) //nolint:gosec // G304: the operator names the file
	if err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return syncDir(filepath.Dir(path))
}

// keyDurable syncs a key file that was there already, before anything is
// sealed under it: the add-on's start script or the user may have written it a
// moment ago, and a store's synced write must not outlive its key at a power
// cut. A file system that refuses the sync (a read-only secret) is logged and
// no reason to stop.
func keyDurable(path string, log *slog.Logger) {
	if err := syncSecret(path); err != nil {
		log.Warn("fabricserver.seal.key_unsynced", slog.String("path", path), slog.Any("error", err),
			slog.String("reason", "the key file could not be forced to the disk: keep a copy of it, a power cut could lose a key written just now"))
	}
}

// createSealKey writes a new random key to path, which must not exist,
// with mode 0600, through createSecret: the file and its directory are
// synced before the controller seals anything with the key, as the token's
// file.
func createSealKey(path string) ([]byte, error) {
	key := make([]byte, sealKeySize)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := createSecret(path, []byte(hex.EncodeToString(key)+"\n")); err != nil {
		return nil, err
	}
	return key, nil
}

// sealer is the sealer for controller.Config.Sealer and node.Store.Sealer;
// nil when sealing is off.
func (s *sealing) sealer() node.Sealer {
	if s == nil {
		return nil
	}
	return s.current
}

// previousSealer is --seal-key-previous-file's sealer; nil without one.
func (s *sealing) previousSealer() node.Sealer {
	if s == nil || s.previous == nil {
		return nil
	}
	return s.previous
}

// files are the keys of the settings files (server.json, nodes.json,
// internal/sealfile): the current and the previous sealer; none when
// sealing is off.
func (s *sealing) files() sealfile.Keys {
	return sealfile.Keys{Current: s.sealer(), Previous: s.previousSealer()}
}

// resealController moves the controller's database from the previous key
// to the current one before controller.New opens it; existed is whether
// the file was there before controller.OpenDB (Reseal needs the schemas a
// New applied, go-fabric controller/reseal.go:35-38 at v0.32.0). A file an
// older release wrote has older ones, which Reseal refuses without touching it:
// open then opens and closes the controller once under the previous key, which
// brings them up, and the reseal follows.
func (s *sealing) resealController(ctx context.Context, db *sql.DB, name string, existed bool, open func(context.Context, node.Sealer) error) error {
	if s == nil || s.previous == nil || !existed {
		return nil
	}
	err := controllerReseal(ctx, db, s.previous, s.current)
	if err != nil && !errors.Is(err, controller.ErrScrubIncomplete) && !errors.Is(err, controller.ErrUnseal) && !passing(err) {
		s.log.Info("fabricserver.seal.schema_first", slog.String("store", name), slog.String("reason", err.Error()))
		if oerr := open(ctx, s.previous); oerr != nil {
			return fmt.Errorf("%s: rotating the seal key: %w; opening it under the previous key first: %w", name, err, oerr)
		}
		err = controllerReseal(ctx, db, s.previous, s.current)
	}
	return s.outcome(name, err)
}

// resealNode moves a device node's store file from the previous key to
// the current one before node.New opens it, once per file and run. The
// file is opened as go-fabric's facade test opens it for node.Reseal
// (node/facade_reseal_test.go:60-61 at v0.28.0), not with
// controller.OpenDB, which would switch it to WAL.
func (s *sealing) resealNode(ctx context.Context, path string) error {
	if s == nil || s.previous == nil {
		return nil
	}
	s.mu.Lock()
	done := s.resealed[path]
	s.mu.Unlock()
	if done {
		return nil
	}
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	u := url.URL{Scheme: "file", OmitHost: true, Path: path, RawQuery: "_pragma=foreign_keys(1)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	defer func() { _ = db.Close() }()
	if err := s.outcome(path, nodeReseal(ctx, db, s.previous, s.current)); err != nil {
		return err
	}
	s.mu.Lock()
	s.resealed[path] = true
	s.mu.Unlock()
	return nil
}

// usable refuses the key once its file was removed (explain): what a later open
// sealed under it would be lost with the process.
func (s *sealing) usable() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lost {
		return fmt.Errorf("--seal-key-file: %s was created by this start and removed again, as what is stored is sealed under another key: put that key there and restart the daemon", s.path)
	}
	return nil
}

// controllerReseal and nodeReseal are controller.Reseal and node.Reseal;
// variables so a test can make a reseal fail.
var (
	controllerReseal = controller.Reseal
	nodeReseal       = node.Reseal
)

// outcome maps a Reseal's result (controller/reseal.go:16-39,
// node/facade.go:132-153 at v0.28.0): nil is rotated — also a never-sealed
// store without a secret in clear (an uncommissioned node's, measured);
// ErrUnseal leaves the file as it was — already under the current key, a
// never-sealed store with a secret in clear (controller/reseal.go:29-31),
// or under neither, which the open under the current key then tells; ErrScrubIncomplete is
// rotated with the scrub owed, which the next open runs.
func (s *sealing) outcome(name string, err error) error {
	switch {
	case err == nil:
		s.log.Info("fabricserver.seal.rotated", slog.String("store", name))
		return nil
	case errors.Is(err, controller.ErrScrubIncomplete):
		s.log.Warn("fabricserver.seal.rotated", slog.String("store", name), slog.Any("error", err))
		s.keep(name + ": rotated with the scrub owed")
		return nil
	case errors.Is(err, controller.ErrUnseal):
		s.log.Info("fabricserver.seal.not_rotated", slog.String("store", name),
			slog.String("reason", "not sealed under --seal-key-previous-file's key; the open under --seal-key-file decides"))
		return nil
	}
	return fmt.Errorf("%s: rotating the seal key: %w", name, err)
}

// keep records why this start keeps the previous key file
// (removePrevious).
func (s *sealing) keep(reason string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.kept = append(s.kept, reason)
	s.mu.Unlock()
}

// checkFile opens the settings file at path, when there is one, under
// the start's keys and discards the content: a file sealed under neither
// key, or sealed without a key, is refused before a store is rewritten.
func (s *sealing) checkFile(path string) error {
	b, err := os.ReadFile(path) //nolint:gosec // the operator's --storage-path
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return err
	}
	_, _, err = sealfile.Open(path, b, s.files())
	return err
}

// storeOpened records that the store file path opened under the current
// key (controller.New, node.New with the sealer): removePrevious counts it
// as rotated.
func (s *sealing) storeOpened(path string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.stores[filepath.Clean(path)] = true
	s.mu.Unlock()
}

// settingsFiles are the sealed settings files of --storage-path
// (internal/sealfile): the controller half's, the registry's and the
// default node's passcode.
var settingsFiles = []string{controllerapi.SettingsFile, registryFile, bridgeCredentialsFile}

// unproven lists what in --storage-path this start did not prove to be
// under the current key: a store file (*.db) that did
// not open in this start — a half that is off, a node that did not start,
// a file no half names — and a sealed settings file that does not open
// under the current key alone. Only an open under the key proves a store:
// controller.Reseal and node.Reseal answer ErrUnseal alike for a store
// already under the current key and for one under neither. The
// directory is listed, not globbed: a pattern built from --storage-path
// matches nothing when the path holds a metacharacter ("fabric[prod]"),
// and an empty list would retire the key.
func (s *sealing) unproven() []string {
	var out []string
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return []string{err.Error()}
	}
	s.mu.Lock()
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".db") {
			continue
		}
		if !s.stores[filepath.Clean(filepath.Join(s.dir, e.Name()))] {
			out = append(out, e.Name()+" did not open in this start")
		}
	}
	s.mu.Unlock()
	for _, name := range settingsFiles {
		path := filepath.Join(s.dir, name)
		b, err := os.ReadFile(path) //nolint:gosec // the operator's --storage-path
		switch {
		case errors.Is(err, fs.ErrNotExist):
			continue
		case err != nil:
			out = append(out, name+": "+err.Error())
			continue
		}
		if _, _, err := sealfile.Open(path, b, sealfile.Keys{Current: s.current}); err != nil {
			out = append(out, name+" is not under --seal-key-file's key")
		}
	}
	return out
}

// reportUnsealed names, on a start with a key, what in --storage-path the key
// may not cover: the stores and settings files unproven lists, and a settings
// file still in clear. A file is sealed when its half runs, so a half that is
// off, or a node that did not start, keeps what it wrote before the key was
// set. Run calls it after the opens.
func (s *sealing) reportUnsealed() {
	if s == nil || s.dir == "" {
		return
	}
	left := s.unproven()
	for _, name := range settingsFiles {
		if b, err := os.ReadFile(filepath.Join(s.dir, name)); err == nil && !sealfile.IsSealed(b) { //nolint:gosec // the operator's --storage-path
			left = append(left, name+" is in clear")
		}
	}
	if len(left) > 0 {
		s.log.Warn("fabricserver.seal.incomplete", slog.Any("files", left),
			slog.String("reason", "this start did not seal these: a file is sealed when the half it belongs to runs; run once with that half on, or remove what is no longer needed"))
	}
}

// removePrevious removes the --seal-key-previous-file file with
// --seal-key-previous-remove, once everything in
// --storage-path is under the current key: Run calls it after the opens
// and before serving, so a start that ends earlier leaves the file and
// the next one finishes the rotation. A reseal that ended with an error,
// a store that did not open in this start (a half that is off, a node
// that did not start) or a settings file not under the current key keeps
// it (fabricserver.seal.previous_kept, with the reasons); the next start
// with the file finishes the rotation. Removing is the one step that
// cannot be undone, so the check is of the directory, not of this start's
// halves.
func (s *sealing) removePrevious() {
	if s == nil || !s.removePrev || s.previousPath == "" {
		return
	}
	s.mu.Lock()
	kept := slices.Clone(s.kept)
	s.mu.Unlock()
	if s.dir == "" {
		kept = append(kept, "no --storage-path to check")
	} else {
		kept = append(kept, s.unproven()...)
	}
	if len(kept) > 0 {
		s.log.Warn("fabricserver.seal.previous_kept", slog.String("path", s.previousPath), slog.String("reason", strings.Join(kept, "; ")))
		return
	}
	if err := os.Remove(s.previousPath); err != nil {
		s.log.Warn("fabricserver.seal.previous_kept", slog.String("path", s.previousPath), slog.String("reason", err.Error()))
		return
	}
	s.log.Info("fabricserver.seal.previous_removed", slog.String("path", s.previousPath))
}

// explain turns an open's sealing error into the operator's message; a
// store that opened marks the key as in use. Nothing is ever deleted but
// a key file this start created and no store opened under.
func (s *sealing) explain(err error) error {
	if s != nil && err == nil {
		s.mu.Lock()
		s.opened = true
		s.mu.Unlock()
		return nil
	}
	switch {
	case err == nil:
		return nil
	case errors.Is(err, controller.ErrUnseal), errors.Is(err, sealfile.ErrWrongKey):
		if s == nil {
			return err
		}
		s.mu.Lock()
		remove := s.created && !s.opened
		s.created = false
		s.lost = s.lost || remove
		s.mu.Unlock()
		if remove {
			if rerr := os.Remove(s.path); rerr == nil {
				return fmt.Errorf("the database is sealed under a key that is not --seal-key-file's; the key file %s this start created is removed again: %w", s.path, err)
			}
		}
		return fmt.Errorf("the database is sealed under another key than --seal-key-file's (%s): %w", s.path, err)
	case errors.Is(err, controller.ErrNoSealer), errors.Is(err, sealfile.ErrNoKey):
		return fmt.Errorf("the database is sealed: set --seal-key-file to its key: %w", err)
	}
	return err
}
