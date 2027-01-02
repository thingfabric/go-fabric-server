// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/controllerapi"
	"thingfabric.dev/go-fabric-server/internal/sealfile"
	"thingfabric.dev/go-fabric-server/protocol/schema"
)

const upgradeFixtures = "testdata/upgrade"

// oldInstallation is a storage directory a released daemon left, and what that
// release said of it (testdata/upgrade/<name>.json, written by write/main.go).
type oldInstallation struct {
	dir string

	Release            string      `json:"release"`
	Sealed             bool        `json:"sealed"`
	FabricID           uint64      `json:"fabric_id"`
	CompressedFabricID uint64      `json:"compressed_fabric_id"`
	Label              string      `json:"fabric_label"`
	Nodes              []oldNode   `json:"nodes"`
	Bridges            []oldBridge `json:"bridges"`
	DeletedNode        string      `json:"deleted_node"`
	LockPIN            string      `json:"lock_pin"`
	Images             []string    `json:"images"`
}

// oldNode is a commissioned node: a reference bridge that is not there any
// more, or one of the daemon's own device nodes.
type oldNode struct {
	ID         uint64         `json:"node_id"`
	Is         string         `json:"is"`
	Attributes map[string]any `json:"attributes"`
	Foreign    bool           `json:"foreign"`
}

type oldBridge struct {
	Key     string `json:"key"`
	Devices []struct {
		Key         string          `json:"key"`
		Declaration json.RawMessage `json:"declaration"`
		Endpoint    uint16          `json:"endpoint"`
	} `json:"devices"`
}

// unpackInstallation copies the fixture name into a new directory.
func unpackInstallation(t *testing.T, name string) *oldInstallation {
	t.Helper()
	old := &oldInstallation{dir: t.TempDir()}
	b, err := os.ReadFile(filepath.Join(upgradeFixtures, name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	decodeNumbers(t, b, old)
	f, err := os.Open(filepath.Join(upgradeFixtures, name+".tar.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	for r := tar.NewReader(z); ; {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			return old
		}
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(old.dir, filepath.FromSlash(h.Name))
		if h.Typeflag == tar.TypeDir {
			err = os.MkdirAll(path, 0o700)
		} else {
			var b []byte
			if b, err = io.ReadAll(r); err == nil {
				err = os.WriteFile(path, b, 0o600)
			}
			// A deleted node's store is told from a newer one by its time.
			if err == nil {
				err = os.Chtimes(path, h.ModTime, h.ModTime)
			}
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

// decodeNumbers decodes b with its numbers as the client has them.
func decodeNumbers(t *testing.T, b []byte, v any) {
	t.Helper()
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.UseNumber()
	if err := d.Decode(v); err != nil {
		t.Fatal(err)
	}
}

// TestUpgrade starts the daemon on installations that releases of it wrote, and
// holds that each is the one it was: its fabric, labels and credentials, its
// nodes, its device nodes with the endpoint numbers of their devices, the codes
// of their locks. The daemon's own device nodes are commissioned by its own
// controller, so the one reaches the other with the keys both stored; each
// fixture is started twice. How a fixture is made is in the repository's
// README.md, Development.
func TestUpgrade(t *testing.T) {
	for _, c := range []struct {
		name string
		// label is the fabric label today's bound of 32 bytes leaves.
		label string
	}{
		{"v0.2.1", "  Our house with a label far bey"},
		{"v0.9.3", strings.Repeat("ü", 16)},
		{"v0.13.1", "Haus Nr. 13"},
		{"v0.13.1-sealed", "Haus Nr. 13"},
		{"v0.21.0", "Haus Nr. 21"},
		{"v0.28.0", "Haus Nr. 28"},
	} {
		t.Run(c.name, func(t *testing.T) {
			old := unpackInstallation(t, c.name)
			cfg := old.config(t)
			if old.Sealed {
				cfg.SealKeyFile = writeKeyFile(t, 1)
			}
			old.survives(t, cfg, c.label)
			old.survives(t, cfg, c.label)
		})
	}
}

// TestUpgradeSeals: the start that updates an installation seals it as well, or
// moves it to another seal key.
func TestUpgradeSeals(t *testing.T) {
	t.Run("first key", func(t *testing.T) {
		old := unpackInstallation(t, "v0.13.1")
		cfg := old.config(t)
		if len(old.clear(t)) == 0 {
			t.Fatal("the fixture has no secret in the clear")
		}
		cfg.SealKeyFile, old.Sealed = writeKeyFile(t, 1), true
		old.survives(t, cfg, "Haus Nr. 13")
		old.survives(t, cfg, "Haus Nr. 13")
	})
	t.Run("rotation", func(t *testing.T) {
		old := unpackInstallation(t, "v0.13.1-sealed")
		cfg := old.config(t)
		oldKey := writeKeyFile(t, 1)
		cfg.SealKeyFile, cfg.SealKeyPreviousFile, cfg.SealKeyPreviousRemove = writeKeyFile(t, 2), oldKey, true
		log := old.survives(t, cfg, "Haus Nr. 13")
		// The registry of the release has no schema the reseal can work on.
		if !strings.Contains(log, "fabricserver.seal.schema_first") {
			t.Error("the schema was not brought up before the rotation: the fixture is not of the old schema")
		}
		if _, err := os.Stat(oldKey); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the previous key after the rotation: %v", err)
		}
		cfg.SealKeyPreviousFile, cfg.SealKeyPreviousRemove = "", false
		old.survives(t, cfg, "Haus Nr. 13")
	})
}

// config is the configuration of a daemon with both halves and the pages on the
// installation.
func (old *oldInstallation) config(t *testing.T) Config {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the daemon's bridge node on the host network: linux only")
	}
	return Config{
		Controller: true, Bridge: true, StoragePath: old.dir, Trust: "development",
		// The controller finds the device nodes by mDNS at the host's
		// addresses, not at a loopback one.
		BridgeListen: ":0",
		Web:          freeTCP(t), WebAdminSource: "127.0.0.1", WebAdminUnauthenticated: true,
	}
}

// survives runs the daemon on the installation, checks it, stops the daemon and
// returns its log.
func (old *oldInstallation) survives(t *testing.T, c Config, label string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	r := startDaemon(t, c)
	defer func() {
		if t.Failed() {
			t.Logf("log:\n%s", r.log.String())
		}
	}()
	ws, err := fsclient.Dial(ctx, "ws"+strings.TrimPrefix(r.base, "http")+"/ws", fsclient.Options{Token: testToken})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ws.Close() }()
	old.controllerKept(ctx, t, ws, label)
	for _, b := range old.Bridges {
		old.bridgeKept(ctx, t, r, ws, b)
	}
	if code, h := r.health(); code != http.StatusOK || h.Status != healthOK {
		t.Errorf("/health: %d %+v", code, h)
	}
	if err := r.stop(); err != nil {
		t.Errorf("Run: %v", err)
	}
	old.filesKept(t, c)
	return r.log.String()
}

// controllerKept checks the fabric, the settings and the nodes.
func (old *oldInstallation) controllerKept(ctx context.Context, t *testing.T, ws *fsclient.Client, label string) {
	t.Helper()
	if i := ws.ServerInfo(); i.FabricID != old.FabricID || i.CompressedFabricID != old.CompressedFabricID {
		t.Errorf("fabric %d (%d), want %d (%d)", i.FabricID, i.CompressedFabricID, old.FabricID, old.CompressedFabricID)
	}
	if got, err := ws.GetFabricLabel(ctx); err != nil || got != label {
		t.Errorf("fabric label %q, want %q: %v", got, label, err)
	}
	nodes, err := ws.GetNodes(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	want := slices.DeleteFunc(slices.Clone(old.Nodes), func(n oldNode) bool { return n.Foreign })
	if len(nodes) != len(want) {
		t.Errorf("%d nodes, want %d", len(nodes), len(want))
	}
	for _, n := range want {
		i := slices.IndexFunc(nodes, func(x fsclient.Node) bool { return x.NodeID == n.ID })
		if i < 0 {
			t.Errorf("node %d (%s) is gone", n.ID, n.Is)
			continue
		}
		// What the release had read of the node is there before the node is.
		for path, v := range n.Attributes {
			if got := nodes[i].Attributes[path]; !reflect.DeepEqual(got, v) {
				t.Errorf("node %d (%s): stored %s is %v, want %v", n.ID, n.Is, path, got, v)
			}
		}
	}
}

// bridgeKept checks one device node: a client declares its devices, in another
// order and with one more, and the controller that paired it reaches them.
func (old *oldInstallation) bridgeKept(ctx context.Context, t *testing.T, r *daemonRun, ws *fsclient.Client, b oldBridge) {
	t.Helper()
	opts, page := fsclient.Options{Token: testToken, Node: b.Key}, "/nodes/"+b.Key
	if b.Key == "default" {
		page = "/node"
	}
	host, err := fsclient.DialBridge(ctx, "ws"+strings.TrimPrefix(r.base, "http")+"/bridge", opts)
	if err != nil {
		t.Errorf("%s: %v", b.Key, err)
		return
	}
	defer func() { _ = host.Close() }()
	devices, want := []json.RawMessage{json.RawMessage(`{"key":"new","type":"OnOffLight"}`)}, map[string]uint16{}
	for _, d := range slices.Backward(b.Devices) {
		devices = append(devices, d.Declaration)
		want[d.Key] = d.Endpoint
	}
	res, err := host.Declare(ctx, map[string]any{"devices": devices})
	if err != nil {
		t.Errorf("%s: declare: %v", b.Key, err)
		return
	}
	for _, d := range res.Devices {
		switch {
		case d.Error != "" || d.Endpoint == nil:
			t.Errorf("%s: declare: %+v", b.Key, d)
		case d.Key == "new":
			if slices.Contains(slices.Collect(maps.Values(want)), *d.Endpoint) {
				t.Errorf("%s: the new device got endpoint %d of an old one", b.Key, *d.Endpoint)
			}
		case *d.Endpoint != want[d.Key]:
			t.Errorf("%s: %s is at endpoint %d, was at %d", b.Key, d.Key, *d.Endpoint, want[d.Key])
		}
	}
	// The node starts once its devices are declared.
	var st struct {
		Enabled     bool `json:"enabled"`
		FabricCount int  `json:"fabric_count"`
	}
	eventually(t, b.Key+" with its fabric", func() bool {
		getJSON(t, "http://"+r.cfg.Web+"/api/v1"+page+"/status", &st)
		return st.Enabled && st.FabricCount == 1
	})

	n := old.Nodes[slices.IndexFunc(old.Nodes, func(n oldNode) bool { return n.Is == b.Key })]
	if n.Foreign {
		return
	}
	paths := slices.Sorted(maps.Keys(n.Attributes))
	var got map[string]any
	for {
		if got, err = ws.ReadAttribute(ctx, n.ID, paths...); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("%s: not reached: %v\n%s", b.Key, err, r.log.String())
		case <-time.After(500 * time.Millisecond):
		}
	}
	if !reflect.DeepEqual(got, n.Attributes) {
		t.Errorf("%s: reads %v, want %v", b.Key, got, n.Attributes)
	}
	onOff := schema.ClusterByName("OnOff")
	on := fmt.Sprintf("%d/%d/%d", want["lamp"], onOff.ID, onOff.AttributeByName("OnOff").ID)
	if _, err := ws.DeviceCommand(ctx, n.ID, want["lamp"], onOff.ID, "On", nil); err != nil {
		t.Errorf("%s: On: %v", b.Key, err)
	} else if v, err := ws.ReadAttribute(ctx, n.ID, on); err != nil || v[on] != true {
		t.Errorf("%s: the lamp after On: %v %v", b.Key, v, err)
	}
	if door, ok := want["door"]; ok {
		if err := unlock(ctx, ws, n.ID, door, old.LockPIN+"0"); err == nil {
			t.Errorf("%s: a wrong code opens the lock", b.Key)
		}
		if err := unlock(ctx, ws, n.ID, door, old.LockPIN); err != nil {
			t.Errorf("%s: the lock's code: %v", b.Key, err)
		}
	}
}

func unlock(ctx context.Context, ws *fsclient.Client, node uint64, endpoint uint16, pin string) error {
	return ws.Call(ctx, "device_command", map[string]any{
		"node_id": node, "endpoint_id": endpoint, "cluster_id": schema.ClusterByName("DoorLock").ID, "command_name": "UnlockDoor",
		"payload": map[string]any{"pinCode": []byte(pin)}, "timed_request_timeout_ms": 10000,
	}, nil)
}

// secrets are what the fixtures' Wi-Fi networks and Thread dataset hold.
var secrets = []string{"not-a-real-password", "not-a-real-password-either", "00112233445566778899aabbccddeeff"}

// filesKept checks what the API does not show.
func (old *oldInstallation) filesKept(t *testing.T, c Config) {
	t.Helper()
	path := filepath.Join(old.dir, controllerapi.SettingsFile)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if old.Sealed {
		if found := old.clear(t); len(found) > 0 {
			t.Errorf("in the clear: %v", found)
		}
		// Under the key of now alone; a previous one is removed by then.
		if b, _, err = sealfile.Open(path, b, mustSealing(t, Config{SealKeyFile: c.SealKeyFile}).files()); err != nil {
			t.Fatal(err)
		}
	}
	for _, s := range secrets {
		if !strings.Contains(string(b), s) {
			t.Errorf("%s does not hold %q", controllerapi.SettingsFile, s)
		}
	}
	for _, name := range old.Images {
		if fi, err := os.Stat(filepath.Join(old.dir, name)); err != nil || (!fi.IsDir() && fi.Size() == 0) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if old.DeletedNode == "" {
		return
	}
	if b, err := os.ReadFile(filepath.Join(old.dir, registryFile)); err != nil || strings.Contains(string(b), strconv.Quote(old.DeletedNode)) {
		t.Errorf("%s names the deleted node %s: %v", registryFile, old.DeletedNode, err)
	}
	if _, err := os.Stat(filepath.Join(old.dir, registryStore(old.DeletedNode))); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the store of the deleted node %s: %v", old.DeletedNode, err)
	}
}

// clear are the files that hold one of the secrets in the clear.
func (old *oldInstallation) clear(t *testing.T) (found []string) {
	t.Helper()
	if err := filepath.WalkDir(old.dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if err == nil && slices.ContainsFunc(secrets, func(s string) bool { return strings.Contains(string(b), s) }) {
			found = append(found, d.Name())
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return found
}
