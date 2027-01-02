// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

// Structure: parallel to packages/ws-controller/src/server/ConfigStorage.ts (matterjs-server) — pin lifts are followed function by function.

package controllerapi

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"thingfabric.dev/go-fabric/controller/commissioner"
	"thingfabric.dev/go-fabric/thread"

	"thingfabric.dev/go-fabric-server/internal/sealfile"
)

// defaultCredentialID is the reserved entry pre-schema-12 callers use
// (docs/websockets_api.md:208-210).
const defaultCredentialID = "default"

// defaultFabricLabel is matterjs-server's default label
// (packages/ws-controller/src/server/ConfigStorage.ts:41).
const defaultFabricLabel = "HomeAssistant"

type wifiCredential struct {
	ID          string `json:"id"`
	SSID        string `json:"ssid"`
	Credentials string `json:"credentials"`
}

type threadCredential struct {
	ID      string `json:"id"`
	Dataset string `json:"dataset"`
}

// bytes is the stored dataset as a commissioning provisions it, validated
// as set_thread_dataset validates it (MeshCoP TLVs, go-fabric thread).
func (t *threadCredential) bytes() ([]byte, error) {
	if _, err := thread.DecodeDatasetHex(t.Dataset); err != nil {
		return nil, err
	}
	return hex.DecodeString(t.Dataset)
}

// settingsData is server.json: the server's own settings, which are not the
// controller's (the fabric, the CA and the nodes live in the controller's
// database) — matterjs-server's ConfigStorage
// (packages/ws-controller/src/server/ConfigStorage.ts:55-80).
type settingsData struct {
	FabricLabel string             `json:"fabric_label"`
	Wifi        []wifiCredential   `json:"wifi"`
	Thread      []threadCredential `json:"thread"`
}

// invalidSetting is a value the store refuses, as against a failed save of
// server.json; isInvalidSetting tells the two apart, so a command answers
// a refused value InvalidArguments and a failed save UnknownError.
type invalidSetting string

func (e invalidSetting) Error() string { return string(e) }

func isInvalidSetting(err error) bool {
	var is invalidSetting
	return errors.As(err, &is)
}

type settingsStore struct {
	log  *slog.Logger
	path string
	// keys seal the file at rest (Options.Sealer); reseal: the file read
	// is in clear or under the previous key, written again under the
	// current one by sealAtRest.
	keys   sealfile.Keys
	mu     sync.Mutex
	data   settingsData
	reseal bool
	// unset: no server.json was found and none is written yet, so the
	// label is the default nobody chose.
	unset bool
}

// SettingsFile is the name of the server's settings file under
// Options.StoragePath (server.json).
const SettingsFile = "server.json"

// openSettings loads server.json under dir. A stored fabric label beyond
// commissioner.MaxLabelLength bytes — 0.9.3 cut labels to 32 characters —
// is cut to the bound on a rune boundary, logged at Warn and saved back,
// as go-fabric cuts a stored NodeLabel (CHANGELOG.md, 0.25.0,
// RestoreNodeLabel) and, since v0.26.0, a stored fabric label
// (CHANGELOG.md:149 at v0.26.0, #587).
//
// Under keys (Options.Sealer) a sealed file is opened, one sealed under
// another key or without a key refused (sealfile.ErrWrongKey, ErrNoKey).
func openSettings(dir string, log *slog.Logger, keys sealfile.Keys) (*settingsStore, error) {
	s := &settingsStore{log: log, keys: keys, data: settingsData{FabricLabel: defaultFabricLabel}}
	if dir == "" {
		return s, nil
	}
	s.path = filepath.Join(dir, SettingsFile)
	b, err := os.ReadFile(s.path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		s.unset = true
		return s, nil
	case err != nil:
		return nil, fmt.Errorf("settings: %w", err)
	}
	if b, s.reseal, err = sealfile.Open(s.path, b, keys); err != nil {
		return nil, fmt.Errorf("settings: %w", err)
	}
	if err := json.Unmarshal(b, &s.data); err != nil {
		return nil, fmt.Errorf("settings %s: %w", s.path, err)
	}
	if s.data.FabricLabel == "" {
		s.data.FabricLabel = defaultFabricLabel
	}
	if cut := cutLabel(s.data.FabricLabel); cut != s.data.FabricLabel {
		log.Warn("fabricserver.label.cut", slog.Int("bytes", len(s.data.FabricLabel)), slog.String("label", cut))
		s.data.FabricLabel = cut
		if err := s.saveLocked(); err != nil {
			return nil, err
		}
	}
	// A stored Thread dataset is validated as set_thread_dataset validates
	// it (cmd_server.go); one that is not a dataset (a hand-edited or
	// damaged file) is logged by its id and kept, so the operator can
	// replace or remove it, and a commissioning that names it is refused
	// (bleNetwork).
	for i := range s.data.Thread {
		e := &s.data.Thread[i]
		if _, err := e.bytes(); err != nil {
			log.Error("fabricserver.thread.invalid", slog.String("id", e.ID), slog.String("err", err.Error()))
		}
	}
	return s, nil
}

// saveLocked writes server.json atomically, readable by the owner only:
// it holds the Wi-Fi passwords and Thread datasets; sealed under the
// current key when one is set.
func (s *settingsStore) saveLocked() error {
	return s.save(&s.data)
}

// sealAtRest writes a server.json read in clear, or under the previous
// key, again under the current key (Start).
func (s *settingsStore) sealAtRest() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.reseal {
		return nil
	}
	if err := s.saveLocked(); err != nil {
		return fmt.Errorf("settings: sealing %s: %w", s.path, err)
	}
	s.reseal = false
	s.log.Info("fabricserver.seal.sealed", slog.String("file", s.path))
	return nil
}

// save writes d as server.json (no file for a store without a path).
func (s *settingsStore) save(d *settingsData) error {
	if s.path == "" {
		return nil
	}
	b, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	if b, err = sealfile.Seal(s.path, b, s.keys.Current); err != nil {
		return err
	}
	return writeFileAtomic(filepath.Dir(s.path), filepath.Base(s.path), b)
}

// writeFileAtomic replaces dir/name with b: a fresh temporary file of dir
// (os.CreateTemp: a new name, mode 0600, never a planted file or symlink
// followed), written, synced, closed, renamed over the target, and the
// directory synced so the rename survives a power loss. The pattern of
// internal/daemon's writeFileAtomic (guard.go), kept here so this package
// does not import the daemon.
func writeFileAtomic(dir, name string, b []byte) error {
	f, err := os.CreateTemp(dir, name+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	fail := func(err error) error {
		_ = f.Close()
		_ = os.Remove(tmp) //nolint:gosec // G703: a temporary file of the operator's --storage-path
		return err
	}
	if _, err := f.Write(b); err != nil {
		return fail(err)
	}
	if err := f.Sync(); err != nil {
		return fail(err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp) //nolint:gosec // G703: a temporary file of the operator's --storage-path
		return err
	}
	if err := os.Rename(tmp, filepath.Join(dir, name)); err != nil { //nolint:gosec // G703: a temporary file of the operator's --storage-path
		_ = os.Remove(tmp) //nolint:gosec // G703: a temporary file of the operator's --storage-path
		return err
	}
	if err := syncSettingsDir(dir); err != nil {
		return notDurable{err}
	}
	return nil
}

// notDurable is writeFileAtomic's failure after the rename: the file holds
// the new content, only the directory's sync failed, so a power loss may
// still bring the old one back.
type notDurable struct{ err error }

func (e notDurable) Error() string { return "the directory's sync failed: " + e.err.Error() }
func (e notDurable) Unwrap() error { return e.err }

// syncSettingsDir is syncDir; a variable so a test can fail it.
var syncSettingsDir = syncDir

// syncDir makes a rename in dir durable; Windows cannot open a directory
// for it.
func syncDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(dir) //nolint:gosec // G304: the operator's --storage-path
	if err != nil {
		return err
	}
	if err := d.Sync(); err != nil {
		_ = d.Close()
		return err
	}
	return d.Close()
}

func (s *settingsStore) label() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.data.FabricLabel
}

// normalizeLabel is matterjs-server's label rule (normalizeFabricLabel,
// packages/ws-controller/src/server/ConfigStorage.ts:50-53, called at
// packages/ws-controller/src/server/WebSocketControllerHandler.ts:1241):
// spaces around it go, an empty one is "HomeAssistant", at most 32 bytes of
// UTF-8 stay, whole runes only and without a space at the end — the maximum
// go-fabric counts too (commissioner.MaxLabelLength, 32 bytes since v0.25.0: a
// longer label fails the fabric's creation and SetLabel; since v0.26.0 a
// stored one is cut at load, CHANGELOG.md:209 at v0.26.0).
func normalizeLabel(label string) string {
	label = strings.TrimSpace(label)
	if label == "" {
		return defaultFabricLabel
	}
	return strings.TrimRightFunc(cutLabel(label), unicode.IsSpace)
}

// cutLabel is label cut to commissioner.MaxLabelLength bytes on a rune
// boundary.
func cutLabel(label string) string {
	if len(label) <= commissioner.MaxLabelLength {
		return label
	}
	cut := commissioner.MaxLabelLength
	for cut > 0 && !utf8.RuneStart(label[cut]) {
		cut--
	}
	return label[:cut]
}

func (s *settingsStore) setLabel(label string) error {
	return s.update(func(d *settingsData) error {
		d.FabricLabel = normalizeLabel(label)
		return nil
	})
}

// update applies change to a copy of the settings, saves the copy and only
// then makes it the store's: a refused value or a failed save leaves the
// memory as server.json holds it. A save whose rename
// succeeded and only the directory's sync failed has put the new file in
// place: memory follows the file, the change counts as stored, and the
// failed sync is logged (a power loss before the next sync may bring the
// old file back).
func (s *settingsStore) update(change func(d *settingsData) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// The whole struct, so a field server.json gains is carried along;
	// the slices cloned, so change cannot write into the store's.
	d := s.data
	d.Wifi, d.Thread = slices.Clone(s.data.Wifi), slices.Clone(s.data.Thread)
	if err := change(&d); err != nil {
		return err
	}
	if err := s.save(&d); err != nil {
		var nd notDurable
		if !errors.As(err, &nd) {
			return err
		}
		s.log.Warn("fabricserver.settings.sync", slog.String("path", s.path), slog.Any("err", nd.err))
	}
	s.data, s.unset = d, false
	return nil
}

// labelUnset reports that the label is the default of a store without a
// server.json.
func (s *settingsStore) labelUnset() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.unset
}

// defaults are the default entries, nil when unset.
func (s *settingsStore) defaults() (*wifiCredential, *threadCredential) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var w *wifiCredential
	var t *threadCredential
	for i := range s.data.Wifi {
		if s.data.Wifi[i].ID == defaultCredentialID {
			c := s.data.Wifi[i]
			w = &c
		}
	}
	for i := range s.data.Thread {
		if s.data.Thread[i].ID == defaultCredentialID {
			c := s.data.Thread[i]
			t = &c
		}
	}
	return w, t
}

// credentials returns the stored Wi-Fi and Thread entries of the ids
// given (nil or empty: the default entries, absent ones nil); missing
// names an id given that is not stored.
func (s *settingsStore) credentials(wifiID, threadID *string) (w *wifiCredential, t *threadCredential, missing string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	find := func(id *string, isWifi bool) (int, bool) {
		want := credentialID(id)
		if isWifi {
			for i := range s.data.Wifi {
				if s.data.Wifi[i].ID == want {
					return i, true
				}
			}
		} else {
			for i := range s.data.Thread {
				if s.data.Thread[i].ID == want {
					return i, true
				}
			}
		}
		return 0, false
	}
	if i, ok := find(wifiID, true); ok {
		c := s.data.Wifi[i]
		w = &c
	} else if wifiID != nil && *wifiID != "" {
		return nil, nil, "Unknown wifi_credentials_id: " + *wifiID
	}
	if i, ok := find(threadID, false); ok {
		c := s.data.Thread[i]
		t = &c
	} else if threadID != nil && *threadID != "" {
		return nil, nil, "Unknown thread_dataset_id: " + *threadID
	}
	return w, t, ""
}

// The bounds of a stored credential. An SSID, a password and a dataset are what
// a node takes: AddOrUpdateWiFiNetwork's Ssid and Credentials,
// AddOrUpdateThreadNetwork's OperationalDataset (Matter 1.6.1, the Network
// Commissioning cluster). The id's length and the number of entries of a kind
// are this server's judgement, far above what a home has: every change writes
// server.json whole.
const (
	maxSSID         = 32
	maxWifiPassword = 64
	maxDataset      = 254
	maxCredentialID = 64
	maxCredentials  = 100
)

// newCredential checks the id of an entry to be added to the count stored. One
// stored before the bounds loads, and can be replaced and removed.
func newCredential(id string, count int) error {
	switch {
	case len(id) > maxCredentialID:
		return invalidSetting(fmt.Sprintf("the id has %d bytes, at most %d", len(id), maxCredentialID))
	case count >= maxCredentials:
		return invalidSetting(fmt.Sprintf("%d entries are stored, the most there can be: remove one first", count))
	}
	return nil
}

// setWifi stores an entry. A blank password keeps the stored one for an
// unchanged SSID only (docs/websockets_api.md:214-219).
func (s *settingsStore) setWifi(id, ssid, credentials string) error {
	switch {
	case ssid == "" || len(ssid) > maxSSID:
		return invalidSetting(fmt.Sprintf("the SSID has %d bytes, want 1 to %d", len(ssid), maxSSID))
	case len(credentials) > maxWifiPassword:
		return invalidSetting(fmt.Sprintf("the password has %d bytes, at most %d", len(credentials), maxWifiPassword))
	}
	return s.update(func(d *settingsData) error {
		for i := range d.Wifi {
			if e := &d.Wifi[i]; e.ID == id {
				if credentials == "" {
					if e.SSID != ssid || e.Credentials == "" {
						return invalidSetting("a blank password is accepted only for the unchanged SSID of a stored entry")
					}
					credentials = e.Credentials
				}
				e.SSID, e.Credentials = ssid, credentials
				return nil
			}
		}
		if credentials == "" {
			return invalidSetting("credentials must not be empty for a new entry")
		}
		if err := newCredential(id, len(d.Wifi)); err != nil {
			return err
		}
		d.Wifi = append(d.Wifi, wifiCredential{ID: id, SSID: ssid, Credentials: credentials})
		return nil
	})
}

func (s *settingsStore) setThread(id, dataset string) error {
	if n := len(dataset) / 2; n > maxDataset { // hex
		return invalidSetting(fmt.Sprintf("the dataset has %d bytes, at most %d", n, maxDataset))
	}
	return s.update(func(d *settingsData) error {
		for i := range d.Thread {
			if d.Thread[i].ID == id {
				d.Thread[i].Dataset = dataset
				return nil
			}
		}
		if err := newCredential(id, len(d.Thread)); err != nil {
			return err
		}
		d.Thread = append(d.Thread, threadCredential{ID: id, Dataset: dataset})
		return nil
	})
}

// removeWifi removes the entry with the id, the default one included;
// the summaries list a default entry whether one is stored or not.
func (s *settingsStore) removeWifi(id string) error {
	return s.update(func(d *settingsData) error {
		d.Wifi = slices.DeleteFunc(d.Wifi, func(e wifiCredential) bool { return e.ID == id })
		return nil
	})
}

func (s *settingsStore) removeThread(id string) error {
	return s.update(func(d *settingsData) error {
		d.Thread = slices.DeleteFunc(d.Thread, func(e threadCredential) bool { return e.ID == id })
		return nil
	})
}

// summaries are get_all_credentials' lists, the default entry always present
// (docs/websockets_api.md:256-260) and first, as matterjs-server lists it
// (packages/ws-controller/src/server/ConfigStorage.ts:235-255).
func (s *settingsStore) summaries() (wifi, threads []map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	wifi = []map[string]any{{"id": defaultCredentialID, "ssid": ""}}
	threads = []map[string]any{{"id": defaultCredentialID}}
	ws := append([]wifiCredential(nil), s.data.Wifi...)
	sort.SliceStable(ws, func(i, j int) bool { return ws[i].ID < ws[j].ID })
	for _, e := range ws {
		if e.ID == defaultCredentialID {
			wifi[0]["ssid"] = e.SSID
			continue
		}
		wifi = append(wifi, map[string]any{"id": e.ID, "ssid": e.SSID})
	}
	ts := append([]threadCredential(nil), s.data.Thread...)
	sort.SliceStable(ts, func(i, j int) bool { return ts[i].ID < ts[j].ID })
	for _, e := range ts {
		m := threadSummary(e)
		if e.ID == defaultCredentialID {
			threads[0] = m
			continue
		}
		threads = append(threads, m)
	}
	return wifi, threads
}

// threadSummary is a get_all_credentials Thread entry: the id, and the
// dataset's network name and extended PAN id (uppercase hex) when it
// decodes (thread.DecodeDatasetHex) — matterjs-server's
// packages/ws-controller/src/server/WebSocketControllerHandler.ts:2450-2470.
// The fields beyond those are DatasetIdentity.addTo's. The secrets are never
// returned.
func threadSummary(e threadCredential) map[string]any {
	m := map[string]any{"id": e.ID}
	d := datasetIdentityHex(e.Dataset)
	d.addTo(m)
	if d.Damaged {
		return m // the name may hold bytes of a key
	}
	ds, err := thread.DecodeDatasetHex(e.Dataset)
	if err != nil {
		return m
	}
	if ds.NetworkName != nil {
		m["networkName"] = *ds.NetworkName
	}
	if len(ds.ExtPANID) > 0 {
		m["extPanId"] = strings.ToUpper(hex.EncodeToString(ds.ExtPANID))
	}
	return m
}
