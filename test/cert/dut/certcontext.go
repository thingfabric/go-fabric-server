// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"

	"thingfabric.dev/go-fabric/datatype"

	"thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/internal/daemon"
)

// certContextFile is the file with the group keys of a case, which the
// adapter writes into the storage directory before the start (matter.js
// support/chip-testing/src/matter-server/matter-server-cert-context.ts:15
// at 3724f2949). matterjs-server reads it itself, for certification runs only
// (packages/ws-controller/src/controller/certContext.ts:7-8); the daemon does
// not, so this command gives it the groups through /ws.
const certContextFile = "cert-context.json"

// certContextError is a refusal of the file, in matterjs-server's words: the
// adapter finds it in the output by them (matter.js
// support/chip-testing/src/matter-server/matter-server-cert-context.ts:83-84
// at 3724f2949).
type certContextError struct{ text string }

func (e *certContextError) Error() string { return e.text }

func refuse(what, path string, err error) error {
	return &certContextError{what + " group key configuration " + path + ": " + err.Error()}
}

// certContext is the file's content
// (packages/ws-controller/src/controller/certContext.ts:44-57); a field besides
// these is refused.
type certContext struct {
	KeySets     *[]certKeySet `json:"keySets"`
	GroupKeyMap *[]certGroup  `json:"groupKeyMap"`
	Comment     any           `json:"_comment"`
}

type certKeySet struct {
	GroupKeySetID   uint16  `json:"groupKeySetId"`
	SecurityPolicy  string  `json:"groupKeySecurityPolicy"`
	EpochKey0       *string `json:"epochKey0"`
	EpochStartTime0 *uint64 `json:"epochStartTime0"`
	EpochKey1       *string `json:"epochKey1"`
	EpochStartTime1 *uint64 `json:"epochStartTime1"`
	EpochKey2       *string `json:"epochKey2"`
	EpochStartTime2 *uint64 `json:"epochStartTime2"`
	Label           any     `json:"label"`
	Comment         any     `json:"_comment"`
}

type certGroup struct {
	GroupID       datatype.GroupID `json:"groupId"`
	GroupKeySetID uint16           `json:"groupKeySetId"`
	AddressPolicy *string          `json:"addressPolicy"`
	Label         any              `json:"label"`
	Comment       any              `json:"_comment"`
}

// certGroups are the groups of a file, nil without one.
type certGroups struct {
	path    string
	keySets int
	groups  []client.Group
	stdout  io.Writer
}

// loadCertContext reads the file from the storage directory, nil when there is
// none. As matterjs-server does, it takes the file only with
// --disable-auto-subscription and says so otherwise
// (packages/ws-controller/src/controller/certContext.ts:257-287).
func loadCertContext(cfg daemon.Config, stdout io.Writer) (*certGroups, error) {
	path := filepath.Join(cfg.StoragePath, certContextFile)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil, nil //nolint:nilnil // no file is no groups
	}
	if !cfg.DisableAutoSubscription {
		_, _ = fmt.Fprintf(stdout, "%s ignored: only read with --disable-auto-subscription\n", path)
		return nil, nil //nolint:nilnil // as above
	}
	raw, err := os.ReadFile(path) //nolint:gosec // G304: the adapter's storage directory
	if err != nil {
		return nil, refuse("Cannot read", path, err)
	}
	groups, keySets, err := parseCertContext(raw)
	if err != nil {
		return nil, refuse("Invalid", path, err)
	}
	return &certGroups{path: path, keySets: keySets, groups: groups, stdout: stdout}, nil
}

// parseCertContext reads the file's content by matterjs-server's rules
// (packages/ws-controller/src/controller/certContext.ts:80-239). What set_group
// checks itself — the ids, the keys, the policies' names — is left to it.
func parseCertContext(raw []byte) (groups []client.Group, keySets int, err error) {
	var file certContext
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&file); err != nil {
		return nil, 0, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, 0, errors.New("more than one JSON value")
	}
	if file.KeySets == nil || file.GroupKeyMap == nil {
		return nil, 0, errors.New("keySets and groupKeyMap must be arrays")
	}
	sets := map[uint16]client.Group{}
	for i, ks := range *file.KeySets {
		at := fmt.Sprintf("keySets[%d]", i)
		if _, twice := sets[ks.GroupKeySetID]; twice {
			return nil, 0, fmt.Errorf("%s duplicates key set %d", at, ks.GroupKeySetID)
		}
		if ks.SecurityPolicy == "" {
			return nil, 0, fmt.Errorf("%s.groupKeySecurityPolicy is required", at)
		}
		epochs, err := ks.epochs()
		if err != nil {
			return nil, 0, fmt.Errorf("%s: %w", at, err)
		}
		sets[ks.GroupKeySetID] = client.Group{KeySetID: ks.GroupKeySetID, KeySecurityPolicy: ks.SecurityPolicy, Epochs: epochs}
	}
	seen := map[datatype.GroupID]bool{}
	for i, g := range *file.GroupKeyMap {
		at := fmt.Sprintf("groupKeyMap[%d]", i)
		group, defined := sets[g.GroupKeySetID]
		switch {
		case !g.GroupID.IsApplication():
			return nil, 0, fmt.Errorf("%s.groupId must be an application group id", at)
		case !defined:
			return nil, 0, fmt.Errorf("%s names key set %d, which keySets does not define", at, g.GroupKeySetID)
		case seen[g.GroupID]:
			return nil, 0, fmt.Errorf("%s duplicates group %d", at, g.GroupID)
		}
		seen[g.GroupID] = true
		group.GroupID = uint16(g.GroupID)
		if g.AddressPolicy != nil {
			switch *g.AddressPolicy {
			case "IanaAddr":
				group.AddressPolicy = client.GroupAddressIANA
			case "PerGroupId":
				group.AddressPolicy = client.GroupAddressPerGroup
			default:
				return nil, 0, fmt.Errorf("%s.addressPolicy must be one of IanaAddr, PerGroupId", at)
			}
		}
		groups = append(groups, group)
	}
	return groups, len(sets), nil
}

// epochs are the key set's epochs in their slots' order, which is that of
// their start times.
func (ks *certKeySet) epochs() ([]client.GroupEpoch, error) {
	slots := []struct {
		key   *string
		start *uint64
	}{{ks.EpochKey0, ks.EpochStartTime0}, {ks.EpochKey1, ks.EpochStartTime1}, {ks.EpochKey2, ks.EpochStartTime2}}
	var out []client.GroupEpoch
	for i, slot := range slots {
		switch {
		case (slot.key == nil) != (slot.start == nil):
			return nil, fmt.Errorf("epochKey%d and epochStartTime%d must be set together", i, i)
		case slot.key == nil && i == 0:
			return nil, errors.New("epochKey0 is required")
		case slot.key == nil:
			continue
		case len(out) != i:
			return nil, fmt.Errorf("epochKey%d needs epochKey%d", i, i-1)
		}
		key, err := hex.DecodeString(*slot.key)
		if err != nil {
			return nil, fmt.Errorf("epochKey%d must be a hex string", i)
		}
		start := epochStart(*slot.start)
		if i > 0 && start <= out[i-1].StartTime {
			return nil, fmt.Errorf("epochStartTime%d must be greater than epochStartTime%d", i, i-1)
		}
		out = append(out, client.GroupEpoch{Key: key, StartTime: start})
	}
	return out, nil
}

// matterEpoch is the Matter epoch, 2000-01-01, in Unix microseconds.
var matterEpoch = uint64(time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC).UnixMicro()) //nolint:gosec // G115: after 1970

// epochStart is a start time of the file in Unix microseconds: one before 2000
// counts from the Matter epoch
// (packages/ws-controller/src/controller/certContext.ts:121-127).
func epochStart(us uint64) uint64 {
	if us < matterEpoch {
		return matterEpoch + us
	}
	return us
}

// install gives the daemon that serves at addr the groups of the file through
// /ws, removes those the file does not name — the daemon keeps its groups over
// a restart, matterjs-server starts without any — and writes the line the
// adapter waits for (matter.js
// support/chip-testing/src/matter-server/matter-server-cert-context.ts:81 at
// 3724f2949).
func (g *certGroups) install(ctx context.Context, addr net.Addr) error {
	if g == nil {
		return nil
	}
	c, err := client.Dial(ctx, "ws://"+addr.String()+"/ws", client.Options{NoListen: true})
	if err != nil {
		return refuse("Cannot install", g.path, err)
	}
	defer func() { _ = c.Close() }()
	held, err := c.GetGroups(ctx)
	if err != nil {
		return refuse("Cannot install", g.path, err)
	}
	for i := range held {
		if err := c.RemoveGroup(ctx, held[i].GroupID); err != nil {
			return refuse("Cannot install", g.path, err)
		}
	}
	for i := range g.groups {
		if err := c.SetGroup(ctx, g.groups[i]); err != nil {
			return refuse("Cannot install", g.path, err)
		}
	}
	_, _ = fmt.Fprintf(g.stdout, "Loaded group key configuration from %s: %d key sets, %d groups\n", g.path, g.keySets, len(g.groups))
	return nil
}
