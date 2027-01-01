// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

//go:build linux

// Command write gives a released fabric-server the state of an installation,
// through its public interface only, and stops it: what is left in the storage
// directory is a fixture of TestUpgrade. write.sh beside it builds the release
// and runs this program in a container, where the network, the host name and
// the addresses are made up.
//
// It speaks the plain JSON of /ws and /bridge and not this repository's client
// package, which follows the current protocol.
package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/coder/websocket"

	"thingfabric.dev/go-fabric/bdx/otaimage"
	"thingfabric.dev/go-fabric/secure/attestation"
)

// A Thread operational dataset of test/compat/test_python_client.py.
const dataset = "0e080000000000010000000300000f35060004001fffe0020811111111222222220708fdabcdef00000000051000112233445566778899aabbccddeeff030e4f70656e54687265616444656d6f010212340410445f2b5ca6f2a93a55ce570a70efeecb0c0402a0f7f8"

const (
	token     = "token-of-the-fixture"
	storage   = "/out/data"
	sealKey   = "/work/seal.key"
	refPIN    = "20202024"
	refDiscr  = "3333"
	refCode   = "31693612332" // the manual pairing code of the two
	lockPIN   = "482913"
	api, page = "127.0.0.1:5580", "127.0.0.1:5590"
)

// recipe is what one release is given; what it cannot hold is left out.
type recipe struct {
	// label is the fabric label a client sends.
	label string
	// registry creates a further device node in the pages; tombstone deletes
	// another one whose store cannot be removed.
	registry, tombstone bool
	// ota uploads an image.
	ota bool
	// lock declares a lock and gives it a code, where the release keeps it.
	lock bool
	// unauthenticated is the flag the admin of the pages needs beside
	// --web-admin-source.
	unauthenticated bool
	// passcode is given by a flag; else the release draws one.
	passcode string
	// kill ends the daemon without its stop, which leaves the -wal files.
	kill  bool
	flags []string
	// strict says that the release's controller takes no device with a test
	// declaration. The reference bridge then shows an official one, and the
	// device node, which has no such choice, is paired by go-fabric's
	// reference controller.
	strict bool
}

var recipes = map[string]recipe{
	"v0.2.1":  {label: "  Our house with a label far beyond 32 bytes  ", passcode: "20202022", strict: true},
	"v0.9.3":  {label: strings.Repeat("ü", 32), passcode: "20202022", registry: true, kill: true},
	"v0.13.1": {label: "Haus Nr. 13", registry: true, tombstone: true, ota: true, unauthenticated: true, flags: []string{"--dcl-offline"}},
	"v0.21.0": {label: "Haus Nr. 21", registry: true, ota: true, unauthenticated: true, flags: []string{"--dcl-offline", "--snapshot-on-stop"}},
	"v0.28.0": {label: "Haus Nr. 28", registry: true, ota: true, lock: true, unauthenticated: true, flags: []string{"--dcl-offline", "--snapshot-on-stop", "--bridge-window-while-unpaired"}},
}

// origin is the file beside the fixture: where it is from, and what the
// release itself answered about its state before it stopped.
type origin struct {
	Release  string   `json:"release"`
	Commit   string   `json:"commit"`
	GoFabric string   `json:"go_fabric"`
	Go       string   `json:"go"`
	Written  string   `json:"written"`
	Commands []string `json:"commands"`
	Stopped  string   `json:"stopped"`
	Sealed   bool     `json:"sealed"`

	FabricID           json.Number     `json:"fabric_id"`
	CompressedFabricID json.Number     `json:"compressed_fabric_id"`
	LabelSent          string          `json:"fabric_label_sent"`
	Label              string          `json:"fabric_label"`
	Credentials        json.RawMessage `json:"credentials"`
	Nodes              []node          `json:"nodes"`
	Bridges            []bridge        `json:"bridges"`
	// Forgotten is the key of the deleted node whose store is still there.
	Forgotten string   `json:"deleted_node,omitempty"`
	LockPIN   string   `json:"lock_pin,omitempty"`
	Images    []string `json:"images,omitempty"`
}

// node is a node of the controller half.
type node struct {
	ID json.Number `json:"node_id"`
	// Is says what was commissioned: "reference-bridge", or the key of the
	// daemon's own device node.
	Is string `json:"is"`
	// Attributes are the values of some attributes, by path.
	Attributes map[string]any `json:"attributes"`
	// Foreign says that another controller than the daemon's paired it.
	Foreign bool `json:"foreign,omitempty"`
}

// bridge is a device node of the bridge half.
type bridge struct {
	Key     string   `json:"key"`
	Devices []device `json:"devices"`
}

type device struct {
	Key         string          `json:"key"`
	Declaration json.RawMessage `json:"declaration"`
	Endpoint    int             `json:"endpoint"`
}

func main() {
	var o origin
	flag.StringVar(&o.Release, "release", "", "the release, a tag")
	flag.StringVar(&o.Commit, "commit", "", "its commit")
	flag.StringVar(&o.GoFabric, "go-fabric", "", "the go-fabric version of its go.mod")
	flag.StringVar(&o.Go, "go", "", "the Go version that built it")
	flag.BoolVar(&o.Sealed, "sealed", false, "seal the stores")
	flag.Parse()
	r, ok := recipes[o.Release]
	if !ok {
		fail(fmt.Errorf("no recipe for %q", o.Release))
	}
	o.Written, o.LabelSent = time.Now().UTC().Format(time.DateOnly), r.label
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	if err := write(ctx, r, &o); err != nil {
		fail(err)
	}
	b, err := json.MarshalIndent(o, "", "  ")
	if err == nil {
		err = os.WriteFile("/out/origin.json", append(b, '\n'), 0o644)
	}
	if err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "write:", err)
	os.Exit(1)
}

// start runs a program; what it logs goes to the standard error.
func (o *origin) start(name string, args ...string) (*exec.Cmd, error) {
	o.Commands = append(o.Commands, filepath.Base(name)+" "+strings.Join(args, " "))
	cmd := exec.Command(name, args...)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	err := cmd.Start()
	return cmd, err
}

func write(ctx context.Context, r recipe, o *origin) error {
	if err := os.MkdirAll(storage, 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll("/work", 0o700); err != nil {
		return err
	}
	refArgs := []string{"--db", "/work/device.db", "--listen", ":5541", "--passcode", refPIN, "--discriminator", refDiscr, "--log-level", "warn"}
	if r.strict {
		if err := officialChain("/work/attestation"); err != nil {
			return err
		}
		refArgs = append(refArgs, "--attestation-dir", "/work/attestation")
	}
	ref, err := o.start("/reference-bridge", refArgs...)
	if err != nil {
		return err
	}
	defer func() { _ = ref.Process.Kill(); _ = ref.Wait() }()

	args := []string{"--listen", api, "--token", token, "--storage-path", storage, "--trust", "development", "--log-level", "info", "--bridge", "--bridge-listen", ":5540"}
	if r.passcode != "" {
		args = append(args, "--bridge-passcode", r.passcode)
	}
	if r.registry {
		args = append(args, "--web", page, "--web-admin-source", "127.0.0.1")
	}
	if r.unauthenticated {
		args = append(args, "--web-admin-unauthenticated")
	}
	args = append(args, r.flags...)
	if o.Sealed {
		// The key of byte 1 of the daemon's tests (writeKey).
		if err := os.WriteFile(sealKey, []byte(strings.Repeat("1", 64)+"\n"), 0o600); err != nil {
			return err
		}
		args = append(args, "--seal-key-file", sealKey)
	}
	server, err := o.start("/fabric-server", args...)
	if err != nil {
		return err
	}
	defer func() { _ = server.Process.Kill() }()
	if err := fill(ctx, r, o); err != nil {
		return err
	}
	o.Stopped = "SIGTERM"
	if r.kill {
		o.Stopped = "SIGKILL"
		return errors.Join(server.Process.Kill(), ignoreExit(server.Wait()))
	}
	if err := server.Process.Signal(syscall.SIGTERM); err != nil {
		return err
	}
	return server.Wait()
}

func ignoreExit(err error) error {
	if e := (*exec.ExitError)(nil); errors.As(err, &e) {
		return nil
	}
	return err
}

// fill gives the running daemon its state.
func fill(ctx context.Context, r recipe, o *origin) error {
	ws, info, err := dial(ctx, "/ws")
	if err != nil {
		return err
	}
	var si struct {
		FabricID           json.Number `json:"fabric_id"`
		CompressedFabricID json.Number `json:"compressed_fabric_id"`
	}
	if err := unmarshal(info, &si); err != nil {
		return err
	}
	o.FabricID, o.CompressedFabricID = si.FabricID, si.CompressedFabricID
	for _, c := range []struct {
		command string
		args    obj
	}{
		{"set_default_fabric_label", obj{"label": r.label}},
		{"set_wifi_credentials", obj{"ssid": "fixture-wifi", "credentials": "not-a-real-password"}},
		{"set_wifi_credentials", obj{"id": "garden", "ssid": "fixture-garden", "credentials": "not-a-real-password-either"}},
		{"set_thread_dataset", obj{"dataset": dataset}},
	} {
		if err := ws.call(ctx, c.command, c.args, nil); err != nil {
			return err
		}
	}
	if err := ws.call(ctx, "get_all_credentials", nil, &o.Credentials); err != nil {
		return err
	}

	// The reference bridge is out of reach once the fixture is used.
	id, err := ws.commission(ctx, refCode)
	if err != nil {
		return fmt.Errorf("reference bridge: %w", err)
	}
	o.Nodes = append(o.Nodes, node{ID: id, Is: "reference-bridge"})

	keys := []string{""}
	if r.registry {
		key, err := createNode(ctx, "Küche")
		if err != nil {
			return err
		}
		keys = append(keys, key)
	}
	for _, key := range keys {
		b, err := declare(ctx, key, r.lock && key == "")
		if err != nil {
			return fmt.Errorf("bridge %q: %w", key, err)
		}
		o.Bridges = append(o.Bridges, b.bridge)
		if r.strict {
			n, err := o.foreign(ctx, b)
			if err != nil {
				return err
			}
			o.Nodes = append(o.Nodes, n)
			continue
		}
		if id, err = ws.commission(ctx, b.code); err != nil {
			return fmt.Errorf("bridge %q: %w", key, err)
		}
		o.Nodes = append(o.Nodes, node{ID: id, Is: b.Key})
		if r.lock && key == "" {
			if err := ws.lockCode(ctx, id, b.endpoint("door")); err != nil {
				return err
			}
			o.LockPIN = lockPIN
		}
		// The client stays until the daemon stops.
	}
	for i := range o.Nodes {
		if o.Nodes[i].Foreign {
			continue
		}
		if err := ws.label(ctx, &o.Nodes[i], i, o.Bridges); err != nil {
			return fmt.Errorf("node %s: %w", o.Nodes[i].Is, err)
		}
	}
	if r.ota {
		if err := upload(ctx, ws); err != nil {
			return err
		}
		if o.Images, err = filepath.Glob(storage + "/ota/*"); err != nil {
			return err
		}
		for i := range o.Images {
			o.Images[i] = strings.TrimPrefix(o.Images[i], storage+"/")
		}
	}
	if r.tombstone {
		if o.Forgotten, err = tombstone(ctx); err != nil {
			return err
		}
	}
	var label struct {
		Label string `json:"fabric_label"`
	}
	if err := ws.call(ctx, "get_fabric_label", nil, &label); err != nil {
		return err
	}
	o.Label = label.Label
	return nil
}

type obj = map[string]any

func unmarshal(b []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	return d.Decode(v)
}

// conn is a connection to one of the halves. Calls go out one at a time;
// events that come in between are passed over.
type conn struct {
	ws *websocket.Conn
	id int
}

func dial(ctx context.Context, path string) (c *conn, info []byte, err error) {
	for range 100 {
		var ws *websocket.Conn
		if ws, _, err = websocket.Dial(ctx, "ws://"+api+path, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + token}}}); err == nil {
			ws.SetReadLimit(-1)
			_, info, err = ws.Read(ctx)
			return &conn{ws: ws}, info, err
		}
		time.Sleep(200 * time.Millisecond)
	}
	return nil, nil, err
}

func (c *conn) call(ctx context.Context, command string, args obj, result any) error {
	c.id++
	id := strconv.Itoa(c.id)
	if args == nil {
		args = obj{}
	}
	b, err := json.Marshal(obj{"message_id": id, "command": command, "args": args})
	if err != nil {
		return err
	}
	if err := c.ws.Write(ctx, websocket.MessageText, b); err != nil {
		return err
	}
	for {
		_, b, err := c.ws.Read(ctx)
		if err != nil {
			return fmt.Errorf("%s: %w", command, err)
		}
		var m struct {
			ID      string          `json:"message_id"`
			Error   json.RawMessage `json:"error_code"`
			Details string          `json:"details"`
			Result  json.RawMessage `json:"result"`
		}
		if err := json.Unmarshal(b, &m); err != nil {
			return err
		}
		switch {
		case m.ID != id:
		case m.Error != nil:
			return fmt.Errorf("%s: error %s: %s", command, m.Error, m.Details)
		case result != nil:
			return unmarshal(m.Result, result)
		default:
			return nil
		}
	}
}

func (c *conn) commission(ctx context.Context, code string) (json.Number, error) {
	var n struct {
		ID json.Number `json:"node_id"`
	}
	err := c.call(ctx, "commission_with_code", obj{"code": code, "network_only": true}, &n)
	return n.ID, err
}

// label writes the labels a user gives in an ecosystem and reads back what
// identifies the node and its devices.
func (c *conn) label(ctx context.Context, n *node, i int, bridges []bridge) error {
	if err := c.call(ctx, "write_attribute", obj{"node_id": n.ID, "attribute_path": "0/40/5", "value": "Node label " + strconv.Itoa(i)}, nil); err != nil {
		return err
	}
	paths := []string{"0/40/5", "0/40/18", "0/62/5"}
	if j := slices.IndexFunc(bridges, func(b bridge) bool { return b.Key == n.Is }); j >= 0 {
		for _, d := range bridges[j].Devices {
			info := strconv.Itoa(d.Endpoint) + "/57/"
			if err := c.call(ctx, "write_attribute", obj{"node_id": n.ID, "attribute_path": info + "5", "value": "My " + d.Key}, nil); err != nil {
				return err
			}
			paths = append(paths, info+"5", info+"18")
		}
	}
	n.Attributes = map[string]any{}
	for _, p := range paths {
		if err := c.call(ctx, "read_attribute", obj{"node_id": n.ID, "attribute_path": p}, &n.Attributes); err != nil {
			return err
		}
	}
	// The controller's own picture of the node follows with the next report.
	for {
		var image struct {
			Attributes map[string]any `json:"attributes"`
		}
		if err := c.call(ctx, "get_node", obj{"node_id": n.ID}, &image); err != nil {
			return err
		}
		maps.DeleteFunc(image.Attributes, func(p string, _ any) bool { return !slices.Contains(paths, p) })
		if reflect.DeepEqual(image.Attributes, n.Attributes) {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("get_node answers %v, want %v", image.Attributes, n.Attributes)
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// foreign pairs the device node b with go-fabric's reference controller and
// gives it the labels.
func (o *origin) foreign(ctx context.Context, b declared) (node, error) {
	n := node{ID: "4660", Is: b.Key, Foreign: true, Attributes: map[string]any{}}
	run := func(args ...string) ([]byte, error) {
		args = append([]string{"--db", "/work/controller.db", "--attestation", "accept"}, args...)
		o.Commands = append(o.Commands, "reference-controller "+strings.Join(args, " "))
		cmd := exec.CommandContext(ctx, "/reference-controller", args...)
		cmd.Stderr = os.Stderr
		out, err := cmd.Output()
		fmt.Fprintf(os.Stderr, "%s\n", out)
		return out, err
	}
	if _, err := run("pair", "--code", b.code, "--node-id", n.ID.String()); err != nil {
		return n, err
	}
	write := [][2]string{{"0/BasicInformation/NodeLabel", "Node label 1"}}
	for _, d := range b.Devices {
		write = append(write, [2]string{strconv.Itoa(d.Endpoint) + "/BridgedDeviceBasicInformation/NodeLabel", "My " + d.Key})
	}
	for _, w := range write {
		if _, err := run("write", n.ID.String(), w[0], strconv.Quote(w[1])); err != nil {
			return n, err
		}
	}
	return n, nil
}

// officialChain writes the attestation of a certified device: a chain under the
// CSA's test root and a declaration of type 2 (official), signed by the CSA's
// test signer.
func officialChain(dir string) error {
	chain, err := attestation.BuildTestChain(0xFFF1, 0x8001)
	if err != nil {
		return err
	}
	cd, err := attestation.BuildTestCertificationDeclaration(0xFFF1, 0x8001)
	if err != nil {
		return err
	}
	// certificationType is the last member of the declaration, context tag 8;
	// the signature over the declaration is the last member of the whole.
	start := bytes.Index(cd, []byte{0x15, 0x24, 0x00, 0x01})
	end := start + bytes.Index(cd[start:], []byte{0x24, 0x08, 0x00, 0x18}) + 4
	cd[end-2] = 2
	sum := sha256.Sum256(cd[start:end])
	for tries := 0; ; tries++ {
		sig, err := ecdsa.SignASN1(rand.Reader, attestation.TestCMSSignerPrivateKey, sum[:])
		if err != nil {
			return err
		}
		// One of the same length keeps the lengths around it.
		if at := len(cd) - len(sig); cd[at-1] == byte(len(sig)) && cd[at-2] == 0x04 {
			copy(cd[at:], sig)
			break
		}
		if tries == 10000 {
			return errors.New("no signature of the length")
		}
	}
	key, err := x509.MarshalPKCS8PrivateKey(chain.DACSigner)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	for name, b := range map[string][]byte{"dac.pem": chain.DAC, "dac-key.pem": key, "pai.pem": chain.PAI, "cd.der": cd} {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// lockCode gives the lock a user with a PIN code.
func (c *conn) lockCode(ctx context.Context, id json.Number, endpoint int) error {
	var resp map[string]any
	if err := c.call(ctx, "device_command", obj{
		"node_id": id, "endpoint_id": endpoint, "cluster_id": 0x101, "command_name": "SetCredential", "timed_request_timeout_ms": 10000,
		"payload": obj{
			"operationType": 0, "credential": obj{"credentialType": 1, "credentialIndex": 1},
			"credentialData": []byte(lockPIN), "userIndex": nil, "userStatus": nil, "userType": nil,
		},
	}, &resp); err != nil {
		return err
	}
	if s, _ := resp["status"].(json.Number); s != "0" {
		return fmt.Errorf("SetCredential: %v", resp)
	}
	return nil
}

type declared struct {
	bridge
	code string
}

func (d declared) endpoint(key string) int {
	return d.Devices[slices.IndexFunc(d.Devices, func(d device) bool { return d.Key == key })].Endpoint
}

// declare feeds the device node key ("" is the first one): three devices, the
// first of which goes again, so that the endpoint numbers of the others do not
// follow from their order.
func declare(ctx context.Context, key string, lock bool) (d declared, err error) {
	path, name := "/bridge", "default"
	if key != "" {
		path, name = path+"/"+key, key
	}
	c, _, err := dial(ctx, path)
	if err != nil {
		return d, err
	}
	docs := []string{
		`{"key":"gone","type":"OnOffLight"}`,
		`{"key":"lamp","type":"OnOffLight","name":"Lamp"}`,
		`{"key":"plug","type":"OnOffPlugInUnit","name":"Plug"}`,
	}
	if lock {
		docs = append(docs, `{"key":"door","type":"DoorLock","name":"Door","clusters":{"DoorLock":{"features":["PinCredential","CredentialOverTheAirAccess","User"],"initial":{"lockState":"Locked","requirePinForRemoteOperation":true,"wrongCodeEntryLimit":200,"userCodeTemporaryDisableTime":1,"numberOfTotalUsersSupported":4,"numberOfPinUsersSupported":4,"numberOfCredentialsSupportedPerUser":2,"minPinCodeLength":4,"maxPinCodeLength":8}}}}`)
	}
	d.Key = name
	for _, docs := range [][]string{docs, docs[1:]} {
		devices := make([]json.RawMessage, len(docs))
		for i, s := range docs {
			devices[i] = json.RawMessage(s)
		}
		var res struct {
			Devices []struct {
				Key      string `json:"key"`
				Endpoint *int   `json:"endpoint"`
				Error    string `json:"error"`
			} `json:"devices"`
		}
		if err := c.call(ctx, "declare", obj{"devices": devices}, &res); err != nil {
			return d, err
		}
		d.Devices = nil
		for i, r := range res.Devices {
			if r.Error != "" || r.Endpoint == nil {
				return d, fmt.Errorf("declare %s: %s", r.Key, r.Error)
			}
			d.Devices = append(d.Devices, device{Key: r.Key, Declaration: devices[i], Endpoint: *r.Endpoint})
		}
	}
	var codes struct {
		Manual string `json:"manual_code"`
		QR     string `json:"qr_code"`
	}
	if err := c.call(ctx, "pairing_codes", nil, &codes); err != nil {
		return d, err
	}
	d.code = codes.QR
	go func() {
		for {
			if _, _, err := c.ws.Read(ctx); err != nil {
				return
			}
		}
	}()
	return d, nil
}

func pages(ctx context.Context, method, path, body string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://"+page+"/api/v1"+path, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Fabric-UI", "1")
	return send(req)
}

func send(req *http.Request) ([]byte, error) {
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err == nil && resp.StatusCode >= 300 {
		err = fmt.Errorf("%s %s: %s: %s", req.Method, req.URL.Path, resp.Status, b)
	}
	return b, err
}

// createNode creates a further device node in the pages.
func createNode(ctx context.Context, label string) (string, error) {
	b, err := json.Marshal(obj{"label": label})
	if err != nil {
		return "", err
	}
	if b, err = pages(ctx, http.MethodPost, "/nodes", string(b)); err != nil {
		return "", err
	}
	var n struct {
		Key string `json:"key"`
	}
	return n.Key, json.Unmarshal(b, &n)
}

// tombstone deletes a device node whose store cannot be removed, being a mount
// point: nodes.json then names it as one to remove.
func tombstone(ctx context.Context) (string, error) {
	key, err := createNode(ctx, "Attic")
	if err != nil {
		return "", err
	}
	file := storage + "/bridge-" + key + ".db"
	if err := syscall.Mount(file, file, "", syscall.MS_BIND, ""); err != nil {
		return "", fmt.Errorf("mount: %w", err)
	}
	if _, err := pages(ctx, http.MethodDelete, "/nodes/"+key, ""); err == nil {
		return "", errors.New("the node's store was removed")
	}
	b, err := os.ReadFile(storage + "/nodes.json")
	fmt.Fprintf(os.Stderr, "write: nodes.json: %s\n", b)
	return key, err
}

// upload stores an OTA image of the test vendor.
func upload(ctx context.Context, ws *conn) error {
	img, err := otaimage.Create(otaimage.CreateOptions{
		VendorID: 0xFFF1, ProductID: 0x8001, SoftwareVersion: 99, SoftwareVersionString: "v99.0", Payload: bytes.Repeat([]byte{0x5A, 0xA5}, 1024),
	})
	if err != nil {
		return err
	}
	var t struct {
		ID string `json:"upload_id"`
	}
	if err := ws.call(ctx, "initiate_ota_upload", nil, &t); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+api+"/ota-upload/"+t.ID, bytes.NewReader(img))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	_, err = send(req)
	return err
}
