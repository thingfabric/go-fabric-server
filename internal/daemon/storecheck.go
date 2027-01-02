// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"time"

	"thingfabric.dev/go-fabric-ui/fabricui"
)

// storeCheck looks for a database that is missing or empty although the
// storage directory holds what an earlier run left of it: a partial restore, a
// repaired file system, a storage that is not mounted. Opened as it is, it
// would become a new installation without the devices or the fabrics, and
// nothing would say so.
type storeCheck struct {
	c   Config
	log *slog.Logger
}

// storeMissingCode is the pages' warning code of such a start
// (fabricui.Warning.Code).
const storeMissingCode = "store_missing"

// check is called before the store is opened for the first time in this run.
// signs are the files, beside the store's own companions, that only a run with
// that store leaves. One with a sign is warned of and starts as a new one; with
// --require-existing-store any missing store is an error.
func (s storeCheck) check(store string, signs ...string) error {
	path := filepath.Join(s.c.StoragePath, store)
	what := "is missing"
	switch fi, err := os.Stat(path); {
	case err == nil && fi.Size() > 0, err != nil && !errors.Is(err, fs.ErrNotExist):
		return nil
	case err == nil:
		what = "is empty"
	}
	if s.c.RequireExistingStore {
		return fmt.Errorf("the database %s %s and --require-existing-store (%s) is set: check that the storage is mounted and complete, or restore a backup; to begin with a new database, turn the setting off for one start", path, what, env("require-existing-store"))
	}
	sign := s.sign(append([]string{store + ".lock", store + ".pid", store + "-wal", store + "-journal"}, signs...))
	if sign == "" {
		return nil
	}
	s.report(path, what, sign+" is there")
	return nil
}

// named is check for a store that nodes.json names, which is its sign.
func (s storeCheck) named(store string) error {
	path := filepath.Join(s.c.StoragePath, store)
	if fi, err := os.Stat(path); !s.c.RequireExistingStore && (err == nil && fi.Size() == 0 || errors.Is(err, fs.ErrNotExist)) {
		s.report(path, "is missing or empty", registryFile+" names it")
		return nil
	}
	return s.check(store)
}

// sign is the first of names that is in the storage directory; "" for none.
func (s storeCheck) sign(names []string) string {
	i := slices.IndexFunc(names, func(name string) bool {
		_, err := os.Lstat(filepath.Join(s.c.StoragePath, name))
		return err == nil
	})
	if i < 0 {
		return ""
	}
	return names[i]
}

func (s storeCheck) report(path, what, sign string) {
	const hint = "it starts as a new one, without the devices and fabrics it held: if that is not intended, stop the daemon, check that the storage is mounted and complete and restore a backup; --require-existing-store refuses such a start"
	s.log.Warn("fabricserver.store.missing", slog.String("path", path), slog.String("reason", "the database "+what+" although "+sign), slog.String("hint", hint))
	s.c.parts.note(fabricui.Warning{Code: storeMissingCode, Message: "the database " + path + " " + what + " although " + sign + ": " + hint, Since: time.Now()})
}
