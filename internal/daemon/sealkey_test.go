// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/clock"
	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/attestation"
	"thingfabric.dev/go-fabric/fabrictest"
	"thingfabric.dev/go-fabric/node"

	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/controllerapi"
	"thingfabric.dev/go-fabric-server/internal/sealfile"
)

func discard() *slog.Logger { return slog.New(slog.DiscardHandler) }

func writeKey(t *testing.T, path string, b byte) {
	t.Helper()
	if err := os.WriteFile(path, []byte(strings.Repeat(string("0123456789abcdef"[b%16]), 64)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestOpenSealingKeyFile(t *testing.T) {
	dir := t.TempDir()
	if s, err := openSealing(Config{}, discard()); s != nil || err != nil {
		t.Fatalf("no flag: %v %v", s, err)
	}
	if _, err := openSealing(Config{SealKeyPreviousFile: filepath.Join(dir, "p")}, discard()); err == nil || !strings.Contains(err.Error(), "needs --seal-key-file") {
		t.Fatalf("previous alone: %v", err)
	}
	// A missing file is created: 64 hex digits, 0600.
	path := filepath.Join(dir, "seal.key")
	s, err := openSealing(Config{SealKeyFile: path}, discard())
	if err != nil || s == nil || !s.created || s.sealer() == nil {
		t.Fatalf("create: %+v %v", s, err)
	}
	info, err := os.Stat(path)
	if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		t.Fatalf("created file: %v %v", info, err)
	}
	b, _ := os.ReadFile(path)
	if len(bytes.TrimSpace(b)) != 64 {
		t.Fatalf("created key %q", b)
	}
	// Read again: not created, the same key seals what the first opens.
	s2, err := openSealing(Config{SealKeyFile: path}, discard())
	if err != nil || s2.created {
		t.Fatalf("reopen: %+v %v", s2, err)
	}
	sealed, err := s.sealer().Seal([]byte("x"), []byte("aad"))
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := s2.sealer().Open(sealed, []byte("aad")); err != nil || string(plain) != "x" {
		t.Fatalf("the reread key opens: %q %v", plain, err)
	}
	// Refused: group or others may read; not 64 hex digits; a previous
	// key that is missing or the same.
	if runtime.GOOS != "windows" { // no group or other bits there
		loose := filepath.Join(dir, "loose.key")
		writeKey(t, loose, 1)
		if err := os.Chmod(loose, 0o640); err != nil {
			t.Fatal(err)
		}
		if _, err := openSealing(Config{SealKeyFile: loose}, discard()); err == nil || !strings.Contains(err.Error(), "readable by group or others") {
			t.Fatalf("mode 0640: %v", err)
		}
	}
	bad := filepath.Join(dir, "bad.key")
	if err := os.WriteFile(bad, []byte("abc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := openSealing(Config{SealKeyFile: bad}, discard()); err == nil || !strings.Contains(err.Error(), "64 hex digits") {
		t.Fatalf("short key: %v", err)
	}
	if _, err := openSealing(Config{SealKeyFile: path, SealKeyPreviousFile: filepath.Join(dir, "gone")}, discard()); err == nil || !strings.Contains(err.Error(), "--seal-key-previous-file") {
		t.Fatalf("missing previous: %v", err)
	}
	if _, err := openSealing(Config{SealKeyFile: path, SealKeyPreviousFile: path}, discard()); err == nil || !strings.Contains(err.Error(), "nothing to rotate") {
		t.Fatalf("same previous: %v", err)
	}
}

// TestBlankSealKeyFile: a key file without a byte of content is drawn again
// only while nothing in the storage directory can be sealed; else the start
// names what to do, and the file stays.
func TestBlankSealKeyFile(t *testing.T) {
	sealer, err := controller.NewAESGCMSealer(bytes.Repeat([]byte{1}, sealKeySize))
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := sealfile.Seal(registryFile, []byte(`{}`), sealer)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, file string
		content    []byte
		drawn      bool
	}{
		{"nothing stored", "", nil, true},
		{"an empty database", controllerStore, nil, true},
		{"settings in clear", registryFile, []byte(`{"nodes":[]}`), true},
		{"a database", primaryStore, []byte("SQLite format 3"), false},
		{"a database's snapshot", controllerStore + snapshotSuffix, []byte("SQLite format 3"), false},
		{"sealed settings", registryFile, sealed, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, path := t.TempDir(), filepath.Join(t.TempDir(), "seal.key")
			if err := os.WriteFile(path, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if tc.file != "" {
				if err := os.WriteFile(filepath.Join(dir, tc.file), tc.content, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			s, err := openSealing(Config{StoragePath: dir, SealKeyFile: path}, discard())
			fi, statErr := os.Stat(path)
			if statErr != nil {
				t.Fatal(statErr)
			}
			if tc.drawn && (err != nil || !s.created || fi.Size() == 0) {
				t.Errorf("not drawn: %v, %d bytes", err, fi.Size())
			}
			if !tc.drawn && (err == nil || !strings.Contains(err.Error(), "copy of the key") || fi.Size() != 0) {
				t.Errorf("want a refusal that names the copy: %v, %d bytes", err, fi.Size())
			}
		})
	}
}

// ctrlRig opens the controller's database as Run does — controller.OpenDB,
// resealController, Config.Sealer, explain — on a fabrictest site.
type ctrlRig struct {
	t    *testing.T
	site *fabrictest.Site
	path string
}

func (r *ctrlRig) open(seal *sealing, keep bool, use func(*controller.Controller)) error {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	_, statErr := os.Stat(r.path)
	db, err := controller.OpenDB(r.path)
	if err != nil {
		r.t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if err := seal.resealController(ctx, db, r.path, statErr == nil, nil); err != nil {
		return err
	}
	cfg := r.site.ControllerConfig(fabrictest.ControllerOptions{Logger: discard()})
	cfg.DB, cfg.KeepOnboardingCodes, cfg.Sealer = db, keep, seal.sealer()
	c, err := controller.New(ctx, cfg)
	if err := seal.explain(err); err != nil {
		return err
	}
	if use != nil {
		use(c)
	}
	return c.Close(ctx)
}

// rows is every row of the database but the diagnostic reports' (keys
// under controller.diagreport.), as text, table by table.
func (r *ctrlRig) rows() string {
	r.t.Helper()
	db, err := sql.Open("sqlite", r.path)
	if err != nil {
		r.t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	names, err := db.Query(`SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name`)
	if err != nil {
		r.t.Fatal(err)
	}
	var tables []string
	for names.Next() {
		var n string
		if err := names.Scan(&n); err != nil {
			r.t.Fatal(err)
		}
		tables = append(tables, n)
	}
	_ = names.Close()
	var out strings.Builder
	for _, table := range tables {
		rows, err := db.Query(`SELECT * FROM "` + table + `"`)
		if err != nil {
			r.t.Fatal(err)
		}
		cols, _ := rows.Columns()
		var lines []string
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				r.t.Fatal(err)
			}
			for i, v := range vals {
				if b, ok := v.([]byte); ok {
					vals[i] = string(b)
				}
			}
			line := fmt.Sprintf("%v", vals)
			if strings.Contains(line, "diagreport") {
				continue
			}
			lines = append(lines, line)
		}
		_ = rows.Close()
		sort.Strings(lines)
		fmt.Fprintf(&out, "%s: %s; ", table, strings.Join(lines, " | "))
	}
	return out.String()
}

// stored is the database file and its -wal, as the disk holds them.
func (r *ctrlRig) stored() []byte {
	var out []byte
	for _, p := range []string{r.path, r.path + "-wal"} {
		b, err := os.ReadFile(p)
		if err == nil {
			out = append(out, b...)
		}
	}
	return out
}

// writeKeyFile writes the key of byte b to a new file and returns its
// path.
func writeKeyFile(t *testing.T, b byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "seal.key")
	writeKey(t, path, b)
	return path
}

func mustSealing(t *testing.T, c Config) *sealing {
	t.Helper()
	s, err := openSealing(c, discard())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TestSealedControllerDatabase: a database with a kept onboarding code,
// written unsealed, is sealed and scrubbed by the first start with
// --seal-key-file (go-fabric controller/controller.go:168-170 at v0.28.0);
// without the key the start fails ErrNoSealer, under another key ErrUnseal
// with the file unchanged, and a key file the failing start created is
// removed again; --seal-key-previous-file rotates, twice harmlessly.
func TestSealedControllerDatabase(t *testing.T) {
	dir := t.TempDir()
	site := fabrictest.NewSite(t, fabrictest.Options{Clock: clock.System{}, Logger: discard()})
	r := &ctrlRig{t: t, site: site, path: filepath.Join(dir, "fabric-server.db")}
	dev := site.AddDevice(fabrictest.Topology{})
	payload, err := dev.Node().SetupPayload()
	if err != nil {
		t.Fatal(err)
	}
	code := payload.Manual
	if err := r.open(nil, true, func(c *controller.Controller) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if _, err := c.Pair(ctx, controller.ByCode(code), controller.PairOptions{OnAttestationFailure: attestation.Policy{On: attestation.Accept}}); err != nil {
			t.Fatalf("pair: %v", err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(r.stored(), []byte(code)) {
		t.Fatal("the unsealed database does not hold the kept code in clear: the scrub check below would prove nothing")
	}

	keyA := filepath.Join(dir, "a.key")
	writeKey(t, keyA, 1)
	if err := r.open(mustSealing(t, Config{SealKeyFile: keyA}), true, nil); err != nil {
		t.Fatalf("first sealed start: %v", err)
	}
	if bytes.Contains(r.stored(), []byte(code)) {
		t.Fatal("the kept code is still in clear in the file after the sealed start")
	}
	if err := r.open(mustSealing(t, Config{SealKeyFile: keyA}), true, nil); err != nil {
		t.Fatalf("sealed restart: %v", err)
	}
	err = r.open(nil, true, nil)
	if !errors.Is(err, controller.ErrNoSealer) || !strings.Contains(err.Error(), "set --seal-key-file") {
		t.Fatalf("start without the key: %v", err)
	}

	// Another key: refused, nothing of the store's own written; the key
	// file this start created is removed again. go-fabric keeps the
	// refused start's diagnostic report in the database since v0.40.0
	// (controller.finishStart, controller/diagreport_startup.go:62-77 at
	// v0.41.0), so the rows are compared without the report's.
	before := r.rows()
	keyNew := filepath.Join(dir, "new.key")
	err = r.open(mustSealing(t, Config{SealKeyFile: keyNew}), true, nil)
	if !errors.Is(err, controller.ErrUnseal) || !strings.Contains(err.Error(), "removed again") {
		t.Fatalf("start under a new key: %v", err)
	}
	if _, serr := os.Stat(keyNew); !os.IsNotExist(serr) {
		t.Fatalf("the created key file stays: %v", serr)
	}
	if after := r.rows(); before != after {
		t.Fatalf("a start under another key changed the store:\nbefore %s\nafter  %s", before, after)
	}
	keyB := filepath.Join(dir, "b.key")
	writeKey(t, keyB, 2)
	err = r.open(mustSealing(t, Config{SealKeyFile: keyB}), true, nil)
	if !errors.Is(err, controller.ErrUnseal) || strings.Contains(err.Error(), "removed again") {
		t.Fatalf("start under another existing key: %v", err)
	}
	if _, serr := os.Stat(keyB); serr != nil {
		t.Fatalf("an existing key file was removed: %v", serr)
	}

	// Rotation A -> B, then the same flags again (Reseal answers ErrUnseal,
	// the open under B decides), then A no longer opens.
	rot := Config{SealKeyFile: keyB, SealKeyPreviousFile: keyA}
	for i := range 2 {
		if err := r.open(mustSealing(t, rot), true, nil); err != nil {
			t.Fatalf("rotation run %d: %v", i+1, err)
		}
	}
	if err := r.open(mustSealing(t, Config{SealKeyFile: keyA}), true, nil); !errors.Is(err, controller.ErrUnseal) {
		t.Fatalf("the old key after the rotation: %v", err)
	}
	if bytes.Contains(r.stored(), []byte(code)) {
		t.Fatal("the kept code in clear after the rotation")
	}
}

// TestResealNeverSealed pins what Reseal answers on a store that was never
// sealed. Measured: a
// controller's database, which holds its CA in clear, is ErrUnseal (the
// godoc's "a secret in clear", controller/reseal.go:29-31 at v0.28.0), and
// the open under the current key then seals it; an uncommissioned node's
// store is nil.
func TestResealNeverSealed(t *testing.T) {
	dir := t.TempDir()
	site := fabrictest.NewSite(t, fabrictest.Options{Clock: clock.System{}, Logger: discard()})
	r := &ctrlRig{t: t, site: site, path: filepath.Join(dir, "fabric-server.db")}
	if err := r.open(nil, false, nil); err != nil {
		t.Fatal(err)
	}
	keyA, keyB := filepath.Join(dir, "a.key"), filepath.Join(dir, "b.key")
	writeKey(t, keyA, 1)
	writeKey(t, keyB, 2)
	seal := mustSealing(t, Config{SealKeyFile: keyB, SealKeyPreviousFile: keyA})
	db, err := controller.OpenDB(r.path)
	if err != nil {
		t.Fatal(err)
	}
	err = controller.Reseal(t.Context(), db, seal.previous, seal.current)
	_ = db.Close()
	if !errors.Is(err, controller.ErrUnseal) {
		t.Fatalf("controller.Reseal on a never-sealed database: %v, want ErrUnseal", err)
	}
	if err := r.open(seal, false, nil); err != nil {
		t.Fatalf("rotation flags on a never-sealed database: %v", err)
	}

	// A device node's store, never sealed and uncommissioned.
	nodePath := filepath.Join(dir, "bridge.db")
	cfg, err := bridgeConfig(Config{StoragePath: dir}, primaryNode(Config{BridgePasscode: 20202021, BridgeDiscriminator: 3840, BridgeVendorID: 0xFFF1, BridgeProductID: 0x8001}), nil, nil, discard())
	if err != nil {
		t.Fatal(err)
	}
	n, err := node.New(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	_ = n.Stop(t.Context())
	ndb := openNodeDB(t, nodePath)
	err = node.Reseal(t.Context(), ndb, seal.previous, seal.current)
	_ = ndb.Close()
	// Measured: nil — a node store without a secret in clear moves to
	// the new key.
	if err != nil {
		t.Fatalf("node.Reseal on a never-sealed, uncommissioned store: %v, want nil", err)
	}
	if err := seal.resealNode(t.Context(), nodePath); err != nil {
		t.Fatalf("resealNode on a never-sealed store: %v", err)
	}
}

func openNodeDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	u := url.URL{Scheme: "file", OmitHost: true, Path: path, RawQuery: "_pragma=foreign_keys(1)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		t.Fatal(err)
	}
	return db
}

// TestSealedNodeStore: a device node's store under bridgeConfig's sealer,
// commissioned, erased and commissioned again, then reopened with the key,
// another key and none — the last measured on a
// commissioned node (go-fabric's own test opens an uncommissioned one,
// node/facade_reseal_test.go:91-98 at v0.28.0). Rotation of the file,
// then a second run of the same flags, is resealNode's.
func TestSealedNodeStore(t *testing.T) {
	dir := t.TempDir()
	keyA, keyB := filepath.Join(dir, "a.key"), filepath.Join(dir, "b.key")
	writeKey(t, keyA, 1)
	writeKey(t, keyB, 2)
	sealA := mustSealing(t, Config{SealKeyFile: keyA})
	c := Config{StoragePath: dir, BridgeWindowWhileUnpaired: true, BridgePasscode: 20202021, BridgeDiscriminator: 3840, BridgeVendorID: 0xFFF1, BridgeProductID: 0x8001}
	spec := primaryNode(c)
	cfgFor := func(seal *sealing) node.Config {
		t.Helper()
		cfg, err := bridgeConfig(c, spec, nil, seal, discard())
		if err != nil {
			t.Fatal(err)
		}
		cfg.Network.Listen = "[::1]:0"
		return cfg
	}
	site := fabrictest.NewSite(t, fabrictest.Options{Clock: clock.System{}, Logger: discard()})
	dev := site.AddNode(cfgFor(sealA))
	ctrl := site.AddController(fabrictest.ControllerOptions{Logger: discard()})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if _, err := ctrl.Commission(ctx, dev, fabrictest.CommissionOptions{}); err != nil {
		t.Fatalf("commission: %v", err)
	}
	if err := dev.FactoryReset(ctx); err != nil {
		t.Fatalf("erase: %v", err)
	}
	if _, err := ctrl.Commission(ctx, dev, fabrictest.CommissionOptions{}); err != nil {
		t.Fatalf("commission after the erase: %v", err)
	}
	if err := dev.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	opens := func(seal *sealing) error {
		n, err := node.New(ctx, cfgFor(seal))
		if err := seal.explain(err); err != nil {
			return err
		}
		return n.Stop(ctx)
	}
	if err := opens(mustSealing(t, Config{SealKeyFile: keyA})); err != nil {
		t.Fatalf("reopen under the key: %v", err)
	}
	if err := opens(mustSealing(t, Config{SealKeyFile: keyB})); !errors.Is(err, node.ErrUnseal) {
		t.Fatalf("reopen under another key: %v, want ErrUnseal", err)
	}
	// Measured: node.New without a sealer on a commissioned sealed
	// store. go-fabric's godoc: such a store "reads a sealed secret as
	// store.ErrNoSealer and writes none" (node/config.go:813-815 at v0.32.0).
	// Measured: New fails ErrNoSealer, loading the group key sets.
	if err := opens(nil); !errors.Is(err, node.ErrNoSealer) || !strings.Contains(err.Error(), "set --seal-key-file") {
		t.Fatalf("node.New without a sealer on a commissioned sealed store: %v, want ErrNoSealer", err)
	}

	// Rotation A -> B per file, the second run with the same flags too.
	store, _ := cfgFor(nil).Store.(node.StorePath)
	path := store.Path
	for i := range 2 {
		rot := mustSealing(t, Config{SealKeyFile: keyB, SealKeyPreviousFile: keyA})
		if err := rot.resealNode(ctx, path); err != nil {
			t.Fatalf("resealNode run %d: %v", i+1, err)
		}
	}
	if err := opens(mustSealing(t, Config{SealKeyFile: keyB})); err != nil {
		t.Fatalf("open under the new key: %v", err)
	}
	if err := opens(mustSealing(t, Config{SealKeyFile: keyA})); !errors.Is(err, node.ErrUnseal) {
		t.Fatalf("the old key after the rotation: %v", err)
	}
}

// TestSealKeyCreatedSynced pins the seal key file to the token's code path:
// created through createSecret, which syncs the file and
// its directory before the controller seals anything with it.
func TestSealKeyCreatedSynced(t *testing.T) {
	path := filepath.Join(t.TempDir(), "seal.key")
	saved := createSecret
	t.Cleanup(func() { createSecret = saved })
	var through []string
	createSecret = func(p string, b []byte) error {
		through = append(through, p)
		return saved(p, b)
	}
	key, err := createSealKey(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(through) != 1 || through[0] != path {
		t.Fatalf("the key file did not go through createSecret: %v", through)
	}
	if got, err := readSealKey(path, discard()); err != nil || !bytes.Equal(got, key) {
		t.Fatalf("read back: %x %v, want %x", got, err, key)
	}
}

// TestSealKeyFilesSynced: a key file something else wrote a moment ago, the
// add-on's start script or the user, is made durable before anything is sealed
// under it. A store's synced write could otherwise outlive the key at a power
// cut. A folder that refuses the sync is logged and no reason to stop.
func TestSealKeyFilesSynced(t *testing.T) {
	dir := t.TempDir()
	current, previous := filepath.Join(dir, "seal.key"), filepath.Join(dir, "seal.key.previous")
	for path, digit := range map[string]string{current: "a", previous: "b"} {
		if err := os.WriteFile(path, []byte(strings.Repeat(digit, 64)+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	saved := syncSecret
	t.Cleanup(func() { syncSecret = saved })
	var synced []string
	syncSecret = func(path string) error {
		synced = append(synced, path)
		return saved(path)
	}
	cfg := Config{StoragePath: t.TempDir(), SealKeyFile: current, SealKeyPreviousFile: previous}
	if _, err := openSealing(cfg, discard()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(synced, []string{current, previous}) {
		t.Errorf("synced %v, want both key files", synced)
	}
	syncSecret = func(string) error { return errors.New("read-only file system") }
	var out bytes.Buffer
	if _, err := openSealing(cfg, slog.New(slog.NewTextHandler(&out, nil))); err != nil {
		t.Fatalf("a key that cannot be synced stopped the start: %v", err)
	}
	if !strings.Contains(out.String(), "fabricserver.seal.key_unsynced") {
		t.Errorf("no warning: %s", out.String())
	}
}

// TestSealedRegistry (#85): under --seal-key-file a
// nodes.json in clear is read and sealed once the default node's store
// opened (sealAtRest), its passcodes then out of the clear file; the
// sealed file opens under its key, is refused without it (the explained
// message names --seal-key-file) and under another key, and a rotation
// (--seal-key-previous-file) seals it under the new key. Without a key
// nothing changes.
func TestSealedRegistry(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, registryFile)
	inClear := `{"nodes":[{"key":"a","label":"A","listen":":5541","discriminator":1,"passcode":34567890}]}`
	if err := os.WriteFile(path, []byte(inClear), 0o600); err != nil {
		t.Fatal(err)
	}
	primary := nodeSpec{Key: "default", Label: "Bridge", Passcode: 20202021, Discriminator: 3840}
	life := newNodeLifecycle(context.Background(), nil, newBridgeRoutes(), discard())
	open := func(c Config) (*nodeRegistry, *sealing, error) {
		t.Helper()
		r, err := openRegistry(registryOptions{dir: dir, limit: 4, primary: primary, life: life})
		if err != nil {
			t.Fatal(err)
		}
		s := mustSealing(t, c)
		if err := r.unseal(s.files()); err != nil {
			err = s.explain(err)
			return r, s, err
		}
		return r, s, nil
	}
	// No key: the clear file read, nothing written.
	r, _, err := open(Config{})
	if err != nil || len(r.entries) != 1 {
		t.Fatalf("no key: %d entries, %v", len(r.entries), err)
	}
	if err := r.sealAtRest(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != inClear {
		t.Fatalf("no key: nodes.json rewritten: %s", b)
	}
	keyFile, nextFile := filepath.Join(dir, "seal.key"), filepath.Join(dir, "next.key")
	writeKey(t, keyFile, 1)
	writeKey(t, nextFile, 2)
	// Migration.
	r, _, err = open(Config{SealKeyFile: keyFile})
	if err != nil || len(r.entries) != 1 {
		t.Fatalf("clear file under a key: %d entries, %v", len(r.entries), err)
	}
	if err := r.sealAtRest(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); strings.Contains(string(b), "34567890") {
		t.Fatalf("after sealAtRest the passcode is in clear: %s", b)
	}
	// Round trip; refused without the key and under another.
	if r, _, err = open(Config{SealKeyFile: keyFile}); err != nil || len(r.entries) != 1 || r.entries[0].Passcode != 34567890 {
		t.Fatalf("sealed round trip: %+v %v", r.entries, err)
	}
	if _, _, err := open(Config{}); err == nil || !strings.Contains(err.Error(), "set --seal-key-file") {
		t.Fatalf("no key on a sealed nodes.json: %v", err)
	}
	if _, _, err := open(Config{SealKeyFile: nextFile}); err == nil || !strings.Contains(err.Error(), "another key") {
		t.Fatalf("another key: %v", err)
	}
	// Rotation.
	r, _, err = open(Config{SealKeyFile: nextFile, SealKeyPreviousFile: keyFile})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.sealAtRest(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := open(Config{SealKeyFile: nextFile}); err != nil {
		t.Fatalf("after the rotation, under the new key: %v", err)
	}
	if _, _, err := open(Config{SealKeyFile: keyFile}); err == nil {
		t.Fatal("after the rotation, the old key still opens nodes.json")
	}
}

// TestSealedBridgeCredentials: bridge-credentials.json,
// the default node's drawn passcode, is sealed as server.json and
// nodes.json are: drawn under a key it is written sealed; a kept file in
// clear opens and reports reseal (Run writes it again once the node's
// store opened); the sealed file opens under its key, is refused without
// it and under another; a rotation opens it under the previous key.
// Without a key nothing changes.
func TestSealedBridgeCredentials(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, bridgeCredentialsFile)
	keyFile, nextFile := filepath.Join(t.TempDir(), "seal.key"), filepath.Join(t.TempDir(), "next.key")
	writeKey(t, keyFile, 1)
	writeKey(t, nextFile, 2)
	key := mustSealing(t, Config{SealKeyFile: keyFile}).files()
	next := mustSealing(t, Config{SealKeyFile: nextFile}).files()
	rotate := mustSealing(t, Config{SealKeyFile: nextFile, SealKeyPreviousFile: keyFile}).files()

	// No key: drawn, written in clear (Run writes it), kept as it is.
	p, drawn, reseal, err := bridgePasscode(Config{StoragePath: dir}, sealfile.Keys{})
	if err != nil || !drawn || reseal {
		t.Fatalf("drawn without a key: %d %v %v %v", p, drawn, reseal, err)
	}
	if err := writeBridgeCredentials(dir, p, sealfile.Keys{}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); sealfile.IsSealed(b) || !strings.Contains(string(b), strconv.FormatUint(uint64(p), 10)) {
		t.Fatalf("without a key the file is not clear: %s", b)
	}
	// Migration: the clear file opens under a key and asks to be sealed.
	if got, _, reseal, err := bridgePasscode(Config{StoragePath: dir}, key); err != nil || got != p || !reseal {
		t.Fatalf("a clear file under a key: %d reseal %v %v", got, reseal, err)
	}
	if err := writeBridgeCredentials(dir, p, key); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); !sealfile.IsSealed(b) || strings.Contains(string(b), strconv.FormatUint(uint64(p), 10)) {
		t.Fatalf("after the seal: %s", b)
	}
	// Round trip; refused without the key and under another.
	if got, _, reseal, err := bridgePasscode(Config{StoragePath: dir}, key); err != nil || got != p || reseal {
		t.Fatalf("sealed round trip: %d reseal %v %v", got, reseal, err)
	}
	if _, _, _, err := bridgePasscode(Config{StoragePath: dir}, sealfile.Keys{}); !errors.Is(err, sealfile.ErrNoKey) {
		t.Fatalf("no key: %v", err)
	}
	if _, _, _, err := bridgePasscode(Config{StoragePath: dir}, next); !errors.Is(err, sealfile.ErrWrongKey) {
		t.Fatalf("another key: %v", err)
	}
	// Rotation: opens under the previous key and asks to be sealed again.
	if got, _, reseal, err := bridgePasscode(Config{StoragePath: dir}, rotate); err != nil || got != p || !reseal {
		t.Fatalf("rotation: %d reseal %v %v", got, reseal, err)
	}
	// Drawn under a key: held in memory, nothing written (Run writes it
	// sealed once the default node's store opened).
	fresh := t.TempDir()
	if _, drawn, _, err := bridgePasscode(Config{StoragePath: fresh}, key); err != nil || !drawn {
		t.Fatalf("drawn under a key: %v %v", drawn, err)
	}
	if _, err := os.Stat(filepath.Join(fresh, bridgeCredentialsFile)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a drawn passcode written before the store opened: %v", err)
	}
}

// TestDrawnPasscodeWrittenOnceTheStoreOpened holds where the
// passcode is written: a sealed first start that fails after the
// default node's passcode was drawn — its UDP port taken, or a flag
// refused — leaves no bridge-credentials.json, and none in clear; a start
// that serves writes it once, sealed, and in clear without a key.
func TestDrawnPasscodeWrittenOnceTheStoreOpened(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the daemon's bridge node on the host network: linux only")
	}
	sockDir, err := os.MkdirTemp("", "fsd")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	pc, err := net.ListenPacket("udp", "[::1]:0")
	if err != nil {
		t.Skipf("no IPv6 loopback: %v", err)
	}
	defer pc.Close()
	keyFile := filepath.Join(t.TempDir(), "seal.key")
	for _, tc := range []struct {
		name   string
		config func(c *Config)
	}{
		{"the node's port taken", func(c *Config) { c.BridgeListen = pc.LocalAddr().String() }},
		{"a flag refused", func(c *Config) { c.VendorID = 0x10000 }},
	} {
		dir := t.TempDir()
		c := bridgeRunConfig(dir, filepath.Join(sockDir, "fs.sock"))
		c.SealKeyFile = keyFile
		tc.config(&c)
		ctx, cancel := context.WithCancel(context.Background())
		c.Ready = func(net.Addr) { cancel() } // the port is waited for while the API says so
		var log syncBuffer
		if err := Run(ctx, c, &log); err == nil && !strings.Contains(log.String(), "part=bridge error=") {
			t.Fatalf("%s: the node started:\n%s", tc.name, log.String())
		}
		cancel()
		if b, err := os.ReadFile(filepath.Join(dir, bridgeCredentialsFile)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s: bridge-credentials.json after a failed sealed start (sealed=%v, %v)", tc.name, sealfile.IsSealed(b), err)
		}
	}
	dir := t.TempDir()
	sock := filepath.Join(sockDir, "ok.sock")
	c := bridgeRunConfig(dir, sock)
	c.SealKeyFile = keyFile
	runUntilServing(t, c, sock)
	if b, err := os.ReadFile(filepath.Join(dir, bridgeCredentialsFile)); err != nil || !sealfile.IsSealed(b) {
		t.Fatalf("after a sealed start that served: sealed=%v %v", sealfile.IsSealed(b), err)
	}
	// Without a key the drawn passcode is written in clear, so the next
	// start keeps it.
	plain := t.TempDir()
	sock = filepath.Join(sockDir, "clear.sock")
	runUntilServing(t, bridgeRunConfig(plain, sock), sock)
	if b, err := os.ReadFile(filepath.Join(plain, bridgeCredentialsFile)); err != nil || sealfile.IsSealed(b) {
		t.Fatalf("after a start without a key that served: sealed=%v %v", sealfile.IsSealed(b), err)
	}
}

// TestSealKeyPreviousRemove: --seal-key-previous-remove
// removes the previous key file once the stores of the start rotated
// without an error; a reseal that ended with one (the scrub owed) or a
// store that did not open keeps it, also under a --storage-path with a
// glob metacharacter; without the flag it is never
// removed; the flag needs --seal-key-previous-file, and the environment
// supplies it.
func TestSealKeyPreviousRemove(t *testing.T) {
	saved := nodeReseal
	t.Cleanup(func() { nodeReseal = saved })
	dir := t.TempDir()
	store := filepath.Join(dir, "bridge.db")
	if err := os.WriteFile(store, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(remove bool, reseal error, failedNode bool, unopened ...string) (removed bool, logged string) {
		t.Helper()
		keyFile, prevFile := filepath.Join(t.TempDir(), "seal.key"), filepath.Join(t.TempDir(), "seal.key.previous")
		writeKey(t, keyFile, 1)
		writeKey(t, prevFile, 2)
		var b syncBuffer
		s, err := openSealing(Config{StoragePath: dir, SealKeyFile: keyFile, SealKeyPreviousFile: prevFile, SealKeyPreviousRemove: remove}, slog.New(slog.NewTextHandler(&b, nil)))
		if err != nil {
			t.Fatal(err)
		}
		nodeReseal = func(context.Context, *sql.DB, node.Sealer, node.Sealer) error { return reseal }
		if err := s.resealNode(context.Background(), store); err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(unopened, store) {
			s.storeOpened(store)
		}
		if failedNode {
			s.keep("the registry node a did not start")
		}
		s.removePrevious()
		_, err = os.Stat(prevFile)
		return errors.Is(err, os.ErrNotExist), b.String()
	}
	if removed, log := run(true, nil, false); !removed || !strings.Contains(log, "fabricserver.seal.previous_removed") {
		t.Fatalf("a clean rotation with the flag: removed %v, log %s", removed, log)
	}
	if removed, log := run(true, controller.ErrScrubIncomplete, false); removed || !strings.Contains(log, "fabricserver.seal.previous_kept") || !strings.Contains(log, "scrub owed") {
		t.Fatalf("a reseal with the scrub owed: removed %v, log %s", removed, log)
	}
	if removed, log := run(true, nil, true); removed || !strings.Contains(log, "did not start") {
		t.Fatalf("a node that did not start: removed %v, log %s", removed, log)
	}
	if removed, _ := run(false, nil, false); removed {
		t.Fatal("removed without the flag")
	}
	// What this start did not open keeps the file: a
	// store of a half that is off, and a settings file under the
	// previous key that no half read.
	if removed, log := run(true, nil, false, store); removed || !strings.Contains(log, "bridge.db did not open") {
		t.Fatalf("a store this start did not open: removed %v, log %s", removed, log)
	}
	prev := mustSealing(t, Config{SealKeyFile: writeKeyFile(t, 2)})
	creds := filepath.Join(dir, bridgeCredentialsFile)
	if err := writeBridgeCredentials(dir, 44059849, prev.files()); err != nil {
		t.Fatal(err)
	}
	if removed, log := run(true, nil, false); removed || !strings.Contains(log, bridgeCredentialsFile+" is not under --seal-key-file's key") {
		t.Fatalf("a settings file under the previous key: removed %v, log %s", removed, log)
	}
	if err := os.Remove(creds); err != nil {
		t.Fatal(err)
	}
	// A --storage-path with a glob metacharacter: its
	// store that did not open keeps the file all the same.
	bracket := filepath.Join(t.TempDir(), "fabric[prod]")
	if err := os.Mkdir(bracket, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bracket, "bridge.db"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	keyFile, prevFile := writeKeyFile(t, 1), writeKeyFile(t, 2)
	var b syncBuffer
	s, err := openSealing(Config{StoragePath: bracket, SealKeyFile: keyFile, SealKeyPreviousFile: prevFile, SealKeyPreviousRemove: true}, slog.New(slog.NewTextHandler(&b, nil)))
	if err != nil {
		t.Fatal(err)
	}
	s.removePrevious()
	if _, err := os.Stat(prevFile); err != nil || !strings.Contains(b.String(), "bridge.db did not open") {
		t.Fatalf("a store under %s that did not open: previous file %v, log %s", bracket, err, b.String())
	}
	if _, err := openSealing(Config{SealKeyFile: filepath.Join(t.TempDir(), "k"), SealKeyPreviousRemove: true}, discard()); err == nil || !strings.Contains(err.Error(), "needs --seal-key-previous-file") {
		t.Fatalf("the flag without a previous file: %v", err)
	}
	t.Setenv("FABRIC_SERVER_SEAL_KEY_PREVIOUS_REMOVE", "true")
	c, err := ParseFlags(nil, io.Discard)
	if err != nil || !c.SealKeyPreviousRemove {
		t.Fatalf("from the environment: %+v %v", c.SealKeyPreviousRemove, err)
	}
}

// TestRunSealsBridgeCredentials, through Run: a first
// sealed start draws the default node's passcode and seals
// bridge-credentials.json once the node's store opened; a start without
// the key is refused naming the flag; a rotation with
// --seal-key-previous-remove reseals every store and removes the previous
// key file before serving, and the passcode stays the same.
func TestRunSealsBridgeCredentials(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the daemon's bridge node on the host network: linux only")
	}
	dir := t.TempDir()
	sockDir, err := os.MkdirTemp("", "fss")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sock := filepath.Join(sockDir, "fs.sock")
	keys := t.TempDir()
	keyFile, nextFile := filepath.Join(keys, "seal.key"), filepath.Join(keys, "next.key")
	base := bridgeRunConfig(dir, sock)
	start := func(c Config) { t.Helper(); runUntilServing(t, c, sock) }
	path := filepath.Join(dir, bridgeCredentialsFile)
	// A nodes.json in clear is sealed by the first sealed start, once the
	// default node's store opened (reg.sealAtRest).
	registry := filepath.Join(dir, registryFile)
	if err := os.WriteFile(registry, []byte(`{"nodes":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c := base
	c.SealKeyFile = keyFile
	start(c)
	b, err := os.ReadFile(path)
	if err != nil || !sealfile.IsSealed(b) {
		t.Fatalf("after the first sealed start: %s %v", b, err)
	}
	if b, err := os.ReadFile(registry); err != nil || !sealfile.IsSealed(b) {
		t.Fatalf("nodes.json after the first sealed start: %s %v", b, err)
	}
	passcode, _, _, err := bridgePasscode(Config{StoragePath: dir}, mustSealing(t, Config{SealKeyFile: keyFile}).files())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := Run(ctx, base, io.Discard); err == nil || !strings.Contains(err.Error(), "set --seal-key-file") {
		t.Fatalf("a start without the key: %v", err)
	}
	c.SealKeyFile, c.SealKeyPreviousFile, c.SealKeyPreviousRemove = nextFile, keyFile, true
	start(c)
	if _, err := os.Stat(keyFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the previous key file after the rotation: %v", err)
	}
	got, _, reseal, err := bridgePasscode(Config{StoragePath: dir}, mustSealing(t, Config{SealKeyFile: nextFile}).files())
	if err != nil || got != passcode || reseal {
		t.Fatalf("after the rotation: passcode %d (was %d), reseal %v, %v", got, passcode, reseal, err)
	}
}

// bridgeRunConfig is a daemon with the bridge half only, its API on the
// Unix socket sock and its stores under dir.
func bridgeRunConfig(dir, sock string) Config {
	return Config{
		Listen: "unix:" + sock, LogLevel: "info", StoragePath: dir, Bridge: true,
		BridgeListen: "[::1]:0", BridgeDiscriminator: 3840, BridgeVendorID: 0xFFF1, BridgeProductID: 0x8001,
		BridgeLabel: "test", BridgeResultTimeout: time.Second, NodeLimit: defaultNodeLimit,
	}
}

// runUntilServing runs the daemon until it logs fabricserver.listening
// (and, with the bridge half, /bridge answers), then stops it; it returns
// the log.
func runUntilServing(t *testing.T, c Config, sock string) string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var log syncBuffer
	done := make(chan error, 1)
	go func() { done <- Run(ctx, c, &log) }()
	for i := 0; ; i++ {
		ready := strings.Contains(log.String(), "fabricserver.listening")
		if ready && c.Bridge {
			dctx, dcancel := context.WithTimeout(context.Background(), 5*time.Second)
			b, err := fsclient.DialBridge(dctx, "unix:"+sock, fsclient.Options{})
			dcancel()
			if ready = err == nil; ready {
				_ = b.Close()
			}
		}
		if ready {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("Run: %v\n%s", err, log.String())
		default:
		}
		if i > 400 {
			t.Fatalf("not serving:\n%s", log.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	return log.String()
}

// TestRunRotationKeepsOffHalfKey rotates through Run while a
// half is off: the bridge half's stores were sealed under the old key; a
// rotation with --seal-key-previous-remove while the bridge half is off
// opens none of them, so the previous key file is kept
// (fabricserver.seal.previous_kept), and the next start with the bridge
// half and the file finishes the rotation and removes it.
func TestRunRotationKeepsOffHalfKey(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the daemon's bridge node on the host network: linux only")
	}
	dir := t.TempDir()
	sockDir, err := os.MkdirTemp("", "fss")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sock := filepath.Join(sockDir, "fs.sock")
	keys := t.TempDir()
	keyFile, nextFile := filepath.Join(keys, "seal.key"), filepath.Join(keys, "next.key")
	c := bridgeRunConfig(dir, sock)
	c.SealKeyFile = keyFile
	runUntilServing(t, c, sock)

	off := c
	off.Bridge = false
	off.SealKeyFile, off.SealKeyPreviousFile, off.SealKeyPreviousRemove = nextFile, keyFile, true
	log := runUntilServing(t, off, sock)
	if _, err := os.Stat(keyFile); err != nil {
		t.Fatalf("the previous key file after a rotation with the bridge half off: %v", err)
	}
	if !strings.Contains(log, "fabricserver.seal.previous_kept") || !strings.Contains(log, "bridge.db did not open") ||
		!strings.Contains(log, bridgeCredentialsFile+" is not under") {
		t.Fatalf("no previous_kept naming the bridge half's files:\n%s", log)
	}

	on := c
	on.SealKeyFile, on.SealKeyPreviousFile, on.SealKeyPreviousRemove = nextFile, keyFile, true
	log = runUntilServing(t, on, sock)
	if _, err := os.Stat(keyFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the previous key file after the rotation with the bridge half: %v\n%s", err, log)
	}
	on.SealKeyPreviousFile, on.SealKeyPreviousRemove = "", false
	runUntilServing(t, on, sock)
}

// TestRunRefusesThirdKeySettings goes through Run: in a
// rotation, a server.json sealed under neither key stops the start
// before controller.Reseal rewrites fabric-server.db.
func TestRunRefusesThirdKeySettings(t *testing.T) {
	saved := controllerReseal
	t.Cleanup(func() { controllerReseal = saved })
	resealed := false
	controllerReseal = func(context.Context, *sql.DB, node.Sealer, node.Sealer) error {
		resealed = true
		return nil
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "fabric-server.db"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	third := mustSealing(t, Config{SealKeyFile: writeKeyFile(t, 3)})
	settings := filepath.Join(dir, controllerapi.SettingsFile)
	sealed, err := sealfile.Seal(settings, []byte(`{}`), third.sealer())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, sealed, 0o600); err != nil {
		t.Fatal(err)
	}
	c := Config{
		Listen: "127.0.0.1:0", LogLevel: "info", StoragePath: dir, Controller: true, Trust: "production",
		SealKeyFile: writeKeyFile(t, 1), SealKeyPreviousFile: writeKeyFile(t, 2),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	err = Run(ctx, c, io.Discard)
	if !errors.Is(err, sealfile.ErrWrongKey) {
		t.Fatalf("server.json under a third key: %v", err)
	}
	if resealed {
		t.Fatal("fabric-server.db was resealed before server.json was refused")
	}
}
