// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	doorlockdef "thingfabric.dev/go-fabric/cluster/spec/doorlock"
	"thingfabric.dev/go-fabric/device"
	"thingfabric.dev/go-fabric/store"
)

// lockRecords is the node's store as one declared lock reaches it: its users,
// credentials and schedules, kept under the device's key. A declaration builds
// a lock beside the one the node serves under the same key, and drops it again
// when nothing changed; only the served one saves, so none writes what it
// loaded earlier over a newer code, or brings back what was deleted.
//
// Records that do not load leave a lock without any: no code opens it. They
// stay as they are in the store until the device is forgotten, since the reason
// may pass (a store that was busy, a sealing key given again): the next
// declaration builds the lock again, and replaces the served one once they load.
type lockRecords struct {
	store doorlockdef.AuthStore
	// prev are the records of the lock served under the key when this one was
	// built, seen its saves when this one loaded.
	prev *lockRecords
	seen int
	// bad is why the stored records are not used; set while the lock is built.
	bad error

	mu     sync.Mutex
	served bool
	saves  int
}

var _ doorlockdef.AuthStore = (*lockRecords)(nil)

var (
	errLockNotServed = errors.New("bridgeapi: the lock is being replaced or removed")
	errLockRecords   = errors.New("bridgeapi: the lock's stored records do not load")
)

// unusable reports whether the stored records are left aside. A device without
// a lock has nil records.
func (r *lockRecords) unusable() bool { return r != nil && r.bad != nil }

// GetSetting implements [doorlockdef.AuthStore].
func (r *lockRecords) GetSetting(ctx context.Context, key store.SettingKey) (value string, ok bool, err error) {
	if r.unusable() {
		return "", false, nil
	}
	return r.store.GetSetting(ctx, key)
}

// CreateSetting implements [doorlockdef.AuthStore].
func (r *lockRecords) CreateSetting(ctx context.Context, key store.SettingKey, value string) (stored string, created bool, err error) {
	if r.unusable() {
		return value, true, nil
	}
	return r.store.CreateSetting(ctx, key, value)
}

// LoadDoorLockAuth implements [doorlockdef.AuthStore]. A stored user is an
// occupied one, so a status or type of no occupied user is refused here;
// go-fabric's lock refuses the other values no enum has (lock.ErrConfig).
func (r *lockRecords) LoadDoorLockAuth(ctx context.Context, key string) (store.DoorLockAuth, bool, error) {
	if r.unusable() {
		return store.DoorLockAuth{}, true, nil
	}
	if r.prev != nil {
		r.prev.mu.Lock()
		r.seen = r.prev.saves
		r.prev.mu.Unlock()
	}
	auth, saved, err := r.store.LoadDoorLockAuth(ctx, key)
	if err != nil {
		return store.DoorLockAuth{}, false, err
	}
	for _, u := range auth.Users {
		switch doorlockdef.UserStatusEnum(u.UserStatus) {
		case doorlockdef.UserStatusOccupiedEnabled, doorlockdef.UserStatusOccupiedDisabled:
		default:
			return store.DoorLockAuth{}, false, fmt.Errorf("lock user %d: status %d is not one of an occupied user", u.UserIndex, u.UserStatus)
		}
		if u.UserType > uint8(doorlockdef.UserTypeRemoteOnlyUser) {
			return store.DoorLockAuth{}, false, fmt.Errorf("lock user %d: no user type %d", u.UserIndex, u.UserType)
		}
	}
	return auth, saved, nil
}

// SaveDoorLockAuth implements [doorlockdef.AuthStore].
func (r *lockRecords) SaveDoorLockAuth(ctx context.Context, key string, auth store.DoorLockAuth) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case !r.served:
		return errLockNotServed
	case r.bad != nil:
		return errLockRecords
	}
	r.saves++
	return r.store.SaveDoorLockAuth(ctx, key, auth)
}

// serve says whether the lock is the one the node serves; a save in progress
// ends first. A device without a lock has nil records.
func (r *lockRecords) serve(on bool) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.served = on
	r.mu.Unlock()
}

// stale reports whether the lock's predecessor saved after this one loaded.
func (r *lockRecords) stale() bool {
	if r.prev == nil {
		return false
	}
	r.prev.mu.Lock()
	defer r.prev.mu.Unlock()
	return r.prev.saves != r.seen
}

// keepLock gives the lock among decls the node's store; nil records without a
// lock, or without a node.
func (s *Server) keepLock(key string, decls []device.Declaration) *lockRecords {
	n := s.node.Load()
	if n == nil {
		return nil
	}
	for i, decl := range decls {
		d, ok := decl.(doorlockdef.Declare)
		if !ok {
			continue
		}
		r := &lockRecords{store: n.Store()}
		s.mu.Lock()
		if prev := s.devices[key]; prev != nil {
			r.prev = prev.records
		}
		s.mu.Unlock()
		d.AuthStore = r
		decls[i] = d
		return r
	}
	return nil
}

// newDevice is device.New, whose lock starts without records when the stored
// ones do not load: a damaged record is one lock without codes, not a
// declaration refused with every device in it.
func newDevice(ctx context.Context, typ *device.Type, opts device.Options, decls []device.Declaration, r *lockRecords) (*device.Device, error) {
	dev, err := device.New(ctx, typ, opts, decls...)
	if r == nil {
		return dev, err
	}
	if err == nil {
		// Records the lock refuses can leave the generated server in its
		// place, which has no host methods and carries out no command.
		srv, serr := device.ServerOf[doorlockdef.Server](dev)
		if serr != nil || srv.Host() != nil {
			return dev, err
		}
		r.bad = errors.New("the lock refused its records")
	} else {
		r.bad = err
	}
	again, retryErr := device.New(ctx, typ, opts, decls...)
	if retryErr != nil {
		// The declaration is what is refused, not the records.
		r.bad = nil
		return dev, err
	}
	return again, nil
}

// wipeLock deletes the lock records kept under key, damaged ones too. A key
// that never had any is left alone.
func (s *Server) wipeLock(ctx context.Context, key string) error {
	n := s.node.Load()
	if n == nil {
		return nil
	}
	st := n.Store()
	auth, saved, err := st.LoadDoorLockAuth(ctx, key)
	if err == nil && (!saved || len(auth.Users)+len(auth.Credentials)+len(auth.WeekDaySchedules)+len(auth.YearDaySchedules)+len(auth.HolidaySchedules) == 0) {
		return nil
	}
	if err := st.SaveDoorLockAuth(ctx, key, store.DoorLockAuth{}); err != nil {
		return fmt.Errorf("delete the lock records of %s: %w", key, err)
	}
	return nil
}

// handOver moves the lock records from the devices served to those declared,
// before the batch: a replaced lock saves no more, and its successor is built
// again when it saved meanwhile; the lock of a key that is dropped saves no
// more. An error leaves the served devices as they were.
func (s *Server) handOver(ctx context.Context, devs []*bridged, old map[string]*bridged) (err error) {
	named := map[string]bool{}
	var undo []func()
	defer func() {
		if err != nil {
			for _, f := range undo {
				f()
			}
		}
	}()
	for i, b := range devs {
		named[b.key] = true
		prev := old[b.key]
		if prev != nil {
			if b.states(prev) {
				continue
			}
			prev.records.serve(false)
			undo = append(undo, func() { prev.records.serve(true) })
		}
		if b.records == nil {
			continue
		}
		if b.records.stale() {
			next, err := b.rebuild(ctx)
			if err != nil {
				return err
			}
			b.release()
			b, devs[i] = next, next
		}
		b.rebuild, b.records.prev = nil, nil
		if bad := b.records.bad; bad != nil {
			s.log.Error("fabricserver.bridge.lock_records", slog.String("device", b.key), slog.Any("error", bad), slog.String("hint", "the lock accepts no code; its records are kept and read again at the client's next declaration and at a restart. Only when they are damaged for good: forget deletes the lock's users, codes and schedules"))
		}
		b.records.serve(true)
		undo = append(undo, func() { b.records.serve(false) })
	}
	for key, prev := range old {
		if named[key] || prev.records == nil {
			continue
		}
		prev.records.serve(false)
		undo = append(undo, func() { prev.records.serve(true) })
	}
	return nil
}

// wipeUnlocked deletes the lock records of every declared key whose device is
// no lock, so a lock declared under it later starts without codes. It follows
// the batch, since a lock the node did not let go keeps its codes, and a device
// it failed for is tried again by the next declaration, as after a crash in
// between by the first one of the next run.
func (s *Server) wipeUnlocked(ctx context.Context) error {
	var open []*bridged
	s.mu.Lock()
	for _, key := range s.order {
		if b := s.devices[key]; b.records == nil && !b.wiped {
			open = append(open, b)
		}
	}
	s.mu.Unlock()
	var errs []error
	for _, b := range open {
		err := s.wipeLock(ctx, b.key)
		b.wiped = err == nil
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}
