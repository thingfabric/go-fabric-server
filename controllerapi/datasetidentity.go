// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"thingfabric.dev/go-fabric/thread"
)

// This file is the server's own: matterjs-server names a stored dataset by
// its network name and Extended PAN ID only (docs/by_design.md B30). The
// dataset is read by go-fabric's thread.DecodeDataset, the codec its
// commissioner reads one with.

// DatasetIdentity is what a Thread operational dataset says about its
// network without its secrets. It is an allow-list: the network key, the
// PSKc and every field not named here stay out, so a value of this type may
// be logged and answered. A field the dataset does not carry is empty or
// nil.
type DatasetIdentity struct {
	// Unreadable marks stored bytes that are no operational dataset; every
	// other field is empty then.
	Unreadable bool
	// Damaged marks a dataset that decodes but is not well formed
	// (wellFormed): a field may hold bytes of another one, a key's among
	// them, so every other field is empty.
	Damaged     bool
	NetworkName string
	Channel     *uint16
	PANID       *uint16
	// ExtPANID is upper-case hex, as get_all_credentials writes extPanId.
	ExtPANID string
	// ActiveTimestamp is the 64-bit value of the dataset, the one go-fabric's
	// diagnostic report states as thread_active_timestamp. Its upper 48 bits
	// are ActiveSeconds.
	ActiveTimestamp *uint64
}

// invalidTimestamp is OpenThread's invalid timestamp, every bit set.
// OpenThread's comparison ranks it below every valid one
// (Timestamp::Compare in its meshcop part, at bc967cb5e).
const invalidTimestamp = math.MaxUint64

// ActiveSeconds is the seconds part of the active timestamp, the number
// OpenThread's command line prints as "Active Timestamp"; false without a
// valid timestamp.
func (d DatasetIdentity) ActiveSeconds() (uint64, bool) {
	if d.ActiveTimestamp == nil || *d.ActiveTimestamp == invalidTimestamp {
		return 0, false
	}
	return *d.ActiveTimestamp >> 16, true
}

// datasetIdentityHex is datasetIdentity for the hex string the store holds.
func datasetIdentityHex(s string) DatasetIdentity {
	ds, err := thread.DecodeDatasetHex(s)
	if err != nil {
		return DatasetIdentity{Unreadable: true}
	}
	return datasetIdentity(ds.Raw)
}

// datasetIdentity reads a dataset's identity.
func datasetIdentity(blob []byte) DatasetIdentity {
	ds, err := thread.DecodeDataset(blob)
	if err != nil {
		return DatasetIdentity{Unreadable: true}
	}
	if !wellFormed(blob) {
		return DatasetIdentity{Damaged: true}
	}
	d := DatasetIdentity{Channel: ds.Channel, PANID: ds.PANID, ExtPANID: strings.ToUpper(hex.EncodeToString(ds.ExtPANID))}
	if ds.NetworkName != nil {
		d.NetworkName = *ds.NetworkName
	}
	if len(ds.ActiveTimestamp) == 8 {
		ts := binary.BigEndian.Uint64(ds.ActiveTimestamp)
		d.ActiveTimestamp = &ts
	}
	return d
}

// wellFormed reports whether the fields of a dataset that decodes may be
// shown: no TLV of a named field occurs twice, the PSKc has its one length
// (the decoder holds the other fixed-length fields to theirs), and the
// network name is one. A length byte that is too large pulls the head of the
// next TLV into the name before any byte of its value, and the head of a key,
// type and length, is no printable text: a name that reached a key fails.
// The bytes behind such a name are then read from the middle of a TLV, so no
// field of the dataset is trusted, not the name alone.
func wellFormed(blob []byte) bool {
	tlvs, err := thread.WalkTLVs(blob)
	if err != nil {
		return false
	}
	seen := map[thread.TLVType]bool{}
	for _, t := range tlvs {
		switch t.Type {
		case thread.TLVNetworkName:
			if !printableName(t.Value) {
				return false
			}
		case thread.TLVPSKc:
			if len(t.Value) != thread.PSKcLen {
				return false
			}
		case thread.TLVChannel, thread.TLVPANID, thread.TLVExtPANID, thread.TLVNetworkKey, thread.TLVMeshLocalPrefix,
			thread.TLVSecurityPolicy, thread.TLVActiveTimestamp, thread.TLVPendingTimestamp, thread.TLVDelayTimer, thread.TLVChannelMask:
		default:
			continue
		}
		if seen[t.Type] {
			return false
		}
		seen[t.Type] = true
	}
	return true
}

// printableName reports whether v, the bytes as stored (the decoder replaces
// invalid UTF-8), is a network name to show.
func printableName(v []byte) bool {
	return len(v) <= thread.MaxNetworkNameLen && utf8.Valid(v) &&
		!bytes.ContainsFunc(v, func(r rune) bool { return !unicode.IsPrint(r) })
}

// panIDHex is a PAN ID as the log and the answers write it.
func panIDHex(id uint16) string { return fmt.Sprintf("%04X", id) }

// addTo adds what get_all_credentials says beyond matterjs-server's
// networkName and extPanId, which threadSummary writes.
func (d DatasetIdentity) addTo(m map[string]any) {
	if d.Unreadable {
		m["unreadable"] = true
	}
	if d.Damaged {
		m["damaged"] = true
	}
	if d.Channel != nil {
		m["channel"] = *d.Channel
	}
	if d.PANID != nil {
		m["panId"] = panIDHex(*d.PANID)
	}
	if s, ok := d.ActiveSeconds(); ok {
		m["activeTimestamp"] = *d.ActiveTimestamp
		m["activeTimestampSeconds"] = s
	}
}

// attrs are the identity's log attributes, each name behind prefix. The
// names after "thread_" are those of go-fabric's diagnostic report.
func (d DatasetIdentity) attrs(prefix string) []slog.Attr {
	if d.Unreadable {
		return []slog.Attr{slog.Bool(prefix+"unreadable", true)}
	}
	if d.Damaged {
		return []slog.Attr{slog.Bool(prefix+"damaged", true)}
	}
	var out []slog.Attr
	if d.NetworkName != "" {
		out = append(out, slog.String(prefix+"network_name", d.NetworkName))
	}
	if d.Channel != nil {
		out = append(out, slog.Uint64(prefix+"channel", uint64(*d.Channel)))
	}
	if d.PANID != nil {
		out = append(out, slog.String(prefix+"pan_id", panIDHex(*d.PANID)))
	}
	if d.ExtPANID != "" {
		out = append(out, slog.String(prefix+"ext_pan_id", d.ExtPANID))
	}
	if s, ok := d.ActiveSeconds(); ok {
		out = append(out, slog.Uint64(prefix+"active_timestamp", *d.ActiveTimestamp), slog.Uint64(prefix+"active_timestamp_seconds", s))
	}
	return out
}

// newerThan reports whether d is a later dataset of o's network: the same
// Extended PAN ID and a later active timestamp. The 64-bit values order as
// the timestamps do (seconds, then ticks, then the authoritative bit), but for
// the invalid one, which OpenThread ranks below every valid one.
func (d DatasetIdentity) newerThan(o DatasetIdentity) bool {
	return d.ExtPANID != "" && d.ExtPANID == o.ExtPANID &&
		d.ActiveTimestamp != nil && o.ActiveTimestamp != nil &&
		*d.ActiveTimestamp != invalidTimestamp &&
		(*o.ActiveTimestamp == invalidTimestamp || *d.ActiveTimestamp > *o.ActiveTimestamp)
}

// staleDataset is a dataset with the stored one that is newer.
type staleDataset struct {
	id, newerID     string
	dataset, newest DatasetIdentity
}

// staleThread compares the dataset d of the entry id with the stored ones
// and returns the newest that is newer than d; nil when none is.
func (s *settingsStore) staleThread(id string, d DatasetIdentity) *staleDataset {
	s.mu.Lock()
	ts := append([]threadCredential(nil), s.data.Thread...)
	s.mu.Unlock()
	sort.SliceStable(ts, func(i, j int) bool { return ts[i].ID < ts[j].ID })
	var out *staleDataset
	for _, e := range ts {
		n := datasetIdentityHex(e.Dataset)
		if n.newerThan(d) && (out == nil || n.newerThan(out.newest)) {
			out = &staleDataset{id: id, newerID: e.ID, dataset: d, newest: n}
		}
	}
	return out
}

// attrs are fabricserver.thread.stale's attributes; action is what was done
// with the older dataset, "set" or "commission".
func (st *staleDataset) attrs(action string) []slog.Attr {
	out := append([]slog.Attr{slog.String("action", action), slog.String("thread_id", st.id)}, st.dataset.attrs("thread_")...)
	out = append(out, slog.String("newer_id", st.newerID))
	return append(out, st.newest.attrs("newer_")...)
}

// String is the warning for the caller.
func (st *staleDataset) String() string {
	older, ok := st.dataset.ActiveSeconds()
	newer, _ := st.newest.ActiveSeconds()
	// Two timestamps of one second differ in their ticks or the
	// authoritative bit, which the 64-bit value shows.
	whole := ok && older == newer
	known := fmt.Sprintf("the stored dataset %q", st.newerID)
	if st.newerID == st.id {
		known = "the dataset it replaces"
	}
	return fmt.Sprintf("the Thread dataset %q (%s) is older than %s of the same network, that is with the same Extended PAN ID %s (%s): a device commissioned with it may not reach the network",
		st.id, st.dataset.version(whole), known, st.newest.ExtPANID, st.newest.version(whole))
}

// version tells a dataset from another one of its network, for the warning;
// whole adds the 64-bit timestamp to its seconds.
func (d DatasetIdentity) version(whole bool) string {
	out := "no valid active timestamp"
	if s, ok := d.ActiveSeconds(); ok {
		out = fmt.Sprintf("active timestamp %d", s)
		if whole {
			out += fmt.Sprintf(", 64-bit value %d", *d.ActiveTimestamp)
		}
	}
	if d.Channel != nil {
		out += fmt.Sprintf(", channel %d", *d.Channel)
	}
	return out
}

// storeThread stores a dataset both surfaces have checked, and returns the
// warning when a dataset known until then, the replaced one included, is a
// newer one of the same network. The dataset is stored either way: which one
// is right is the operator's to say.
func (s *Server) storeThread(ctx context.Context, id, dataset string) (*staleDataset, error) {
	stale := s.cfg.staleThread(id, datasetIdentityHex(dataset))
	if err := s.cfg.setThread(id, dataset); err != nil {
		return nil, err
	}
	s.logStale(ctx, "set", stale)
	return stale, nil
}

func (s *Server) logStale(ctx context.Context, action string, st *staleDataset) {
	if st != nil {
		s.log.LogAttrs(ctx, slog.LevelWarn, "fabricserver.thread.stale", st.attrs(action)...)
	}
}

// CommissioningDataset is [Server.ThreadDataset] for a commissioning a host
// surface starts: it logs the dataset's identity
// (fabricserver.commission.thread_dataset) and warns of a newer stored one,
// as commission_with_code does with its fabricserver.commission.ble.
func (s *Server) CommissioningDataset(ctx context.Context, id string) (dataset []byte, ok bool) {
	b, ok := s.ThreadDataset(id)
	if !ok {
		return nil, false
	}
	id = credentialID(&id)
	d := datasetIdentity(b)
	s.log.LogAttrs(ctx, slog.LevelInfo, "fabricserver.commission.thread_dataset", append([]slog.Attr{slog.String("thread_id", id)}, d.attrs("thread_")...)...)
	s.logStale(ctx, "commission", s.cfg.staleThread(id, d))
	return b, true
}
