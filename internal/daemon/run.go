// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package daemon

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"thingfabric.dev/go-fabric-ui/fabricui"
	"thingfabric.dev/go-fabric-ui/fabricui/gofabric"
	"thingfabric.dev/go-fabric/ble/bluez"
	"thingfabric.dev/go-fabric/ble/esphome"
	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/attestation"
	"thingfabric.dev/go-fabric/controller/ble"
	"thingfabric.dev/go-fabric/controller/camera"
	"thingfabric.dev/go-fabric/controller/commissioner"
	"thingfabric.dev/go-fabric/controller/refresh"
	"thingfabric.dev/go-fabric/controller/topology"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/dcl"
	"thingfabric.dev/go-fabric/device"
	"thingfabric.dev/go-fabric/diag"
	"thingfabric.dev/go-fabric/node"
	expvarmetrics "thingfabric.dev/go-fabric/node/metrics/expvar"
	"thingfabric.dev/go-fabric/thread/otbr"

	"thingfabric.dev/go-fabric-server/bridgeapi"
	"thingfabric.dev/go-fabric-server/controllerapi"
	"thingfabric.dev/go-fabric-server/internal/sealfile"
	"thingfabric.dev/go-fabric-server/internal/version"
	"thingfabric.dev/go-fabric-server/protocol"
)

// Config is the daemon's configuration: the flags, each with an
// environment variable.
type Config struct {
	Listen string
	Token  string
	// TokenFile holds the token instead of --token (--token-file): read
	// at start, created with a new random token (mode 0600) when missing,
	// so the token stays off the command line and the environment.
	TokenFile string
	// ListenAllowedHosts are the DNS names a tokenless TCP listener
	// answers under besides loopback names and IP literals
	// (--listen-allowed-hosts, name[,name...]; protocol.AllowHosts).
	ListenAllowedHosts string
	StoragePath        string
	MatterListen       string
	// PrimaryInterface are the host interfaces the controller is held to,
	// comma-separated (--primary-interface, the name matterjs-server has for
	// its one; controller.Config.Interfaces); empty is every interface.
	PrimaryInterface        string
	VendorID                uint
	Trust                   string
	LogLevel                string
	DefaultFabricLabel      string
	DisableAutoSubscription bool
	// CustomClusterPollInterval is the time in seconds between two reads of
	// values a device keeps in its vendor's cluster and does not report
	// (--custom-cluster-poll-interval; checkPollInterval); 0 reads none.
	CustomClusterPollInterval int
	// DisableThreadTableRefresh leaves out the daily read of the Thread
	// nodes' tables (--disable-thread-table-refresh; refreshRules).
	DisableThreadTableRefresh bool
	// EnableTimeSync gives the nodes the host's time (--enable-time-sync), and
	// TimeZone, a name of the IANA database, the zone with it (--time-zone);
	// timeConfig.
	EnableTimeSync bool
	TimeZone       string
	// ThreadDiagnostics asks the Thread border routers around for the
	// diagnostics of their networks (--thread-diagnostics), on the TCP port
	// ThreadRESTProbePort (--thread-rest-probe-port; checkProbePort);
	// threadDiagnostics.
	ThreadDiagnostics   bool
	ThreadRESTProbePort int
	// RegulatoryLocation (indoor, outdoor or indoor-outdoor) and CountryCode
	// (two letters A-Z, or XX) are what a commissioning tells a device with
	// Wi-Fi or Thread about where it is used (--regulatory-location,
	// --country-code; checkRegulatory). Empty is the default,
	// indoor-outdoor and XX.
	RegulatoryLocation string
	CountryCode        string
	Controller         bool
	Bridge             bool
	// The bridge half's node (--bridge).
	BridgeListen        string
	BridgePasscode      uint
	BridgeDiscriminator uint
	// BridgeWindowWhileUnpaired keeps the commissioning window of every
	// device node open while the node has no fabric
	// (--bridge-window-while-unpaired); without it the window is opened on
	// request, by a /bridge client's open_pairing_window or on the pages.
	BridgeWindowWhileUnpaired bool
	BridgeVendorID            uint
	BridgeProductID           uint
	BridgeLabel               string
	BridgeResultTimeout       time.Duration
	// BridgeMDNSInterfaces are the host interfaces every device node's
	// mDNS responder announces and answers on, comma-separated
	// (--bridge-mdns-interfaces; go-fabric node.MDNSResponder.Interfaces): empty is
	// every multicast-capable interface. One host, one set: the configured
	// node and every registry node take it.
	BridgeMDNSInterfaces string
	// The bridge node's surface policies (node.Config.Surface, go-fabric
	// ADR 0030), comma-separated: the enabled "Ahead of matter.js"
	// register IDs (--bridge-extensions), the specification level
	// (--bridge-spec-level, "" the Matter version's newest patch) and the controller profiles
	// (--bridge-profile).
	BridgeExtensions string
	BridgeSpecLevel  string
	BridgeProfile    string
	// BridgeBluetoothAdapter is the BLE adapter of the first device node's
	// peripheral (--bridge-bluetooth-adapter: an HCI id, 0 for hci0, or an
	// adapter name; go-fabric node.Network.GATT through ble/bluez); empty is
	// no radio. BridgeWiFiInterface is the interface of its Wi-Fi driver
	// (--bridge-wifi-interface; node.Network.WiFi through
	// wifi/wpasupplicant); empty is no Wi-Fi driver. The first node only,
	// with --bridge (noderadio.go).
	BridgeBluetoothAdapter string
	BridgeWiFiInterface    string
	// NodeLimit is the most device nodes the pages may create beside the
	// --bridge-* one (--node-limit): the node registry's (nodes.json)
	// cap.
	NodeLimit int
	// ControllerDiagnosticsCapacity is the controller's diagnostic trace
	// size in events (--controller-diagnostics-capacity): 0 keeps
	// go-fabric's diag.DefaultDiagnosticsCapacity; negative is refused.
	ControllerDiagnosticsCapacity int
	// MaxConnections bounds the /ws clients served at once
	// (--max-connections; controllerapi.Options.MaxConnections): 0 is
	// controllerapi.DefaultMaxConnections, negative is refused.
	MaxConnections int
	// ControllerKeepOnboardingCodes keeps the pairing code of a device
	// the controller pairs in its own (Basic) commissioning mode (--controller-keep-onboarding-codes; go-fabric
	// controller.Config.KeepOnboardingCodes) and serves the pages'
	// onboarding inventory (go-fabric-ui gofabric.ControllerOptions
	// .OnboardingCodes, served to an admin only). Off by default: the
	// database then holds one setup code per paired device.
	ControllerKeepOnboardingCodes bool
	// SealKeyFile is the key file sealing the secrets of the controller's
	// database and of every device node's store at rest (--seal-key-file,
	// #76; go-fabric controller.Config.Sealer and node.Store.Sealer):
	// 64 hex digits, created when missing, owner-only. Empty is no
	// sealing. One-way: a sealed store does not open without the key.
	SealKeyFile string
	// SealKeyPreviousFile is the key the stores were sealed under before
	// (--seal-key-previous-file): each store is resealed from it to
	// SealKeyFile's at start (controller.Reseal, node.Reseal).
	SealKeyPreviousFile string
	// SealKeyPreviousRemove (--seal-key-previous-remove)
	// removes the SealKeyPreviousFile file once everything in StoragePath
	// is under SealKeyFile's key (sealing.removePrevious), before the
	// daemon serves; without it the file is never removed.
	SealKeyPreviousRemove bool
	ShowVersion           bool
	// HealthCheck, when set, is a URL to probe instead of running: exit 0
	// when it answers 200 (the image's HEALTHCHECK; distroless has no
	// shell or curl).
	HealthCheck string
	// Backup, when set, is a host's backup hook instead of running:
	// snapshot or remove, asked of the running daemon on BackupSocket
	// (backupHook).
	Backup string
	// BackupSocket is the hot backup's Unix socket: the daemon serves
	// the snapshots on it, the hooks call it. Empty serves none.
	BackupSocket string
	// SnapshotOnStop copies every store to its backup snapshot once the
	// controller and the nodes stopped (snapshotAtStop).
	SnapshotOnStop bool
	// EnableTestNetDCL trusts the CSA test roots as well (matterjs-server's
	// --enable-test-net-dcl): --trust development; and the OTA push asks
	// the test-net ledger too and offers its test images
	// (controller.OTAConfig.AllowTestImages); uploaded (local) images are
	// offered without it (AllowLocalImages).
	EnableTestNetDCL bool
	// DisableOTA turns the OTA push off (--disable-ota): no update manager,
	// no provider, no upload route; the OTA commands answer as
	// matterjs-server with OTA disabled.
	DisableOTA bool
	// DCLOffline asks no ledger (--dcl-offline): the OTA push offers the
	// stored images only, get_vendor_names answers from the snapshot.
	DCLOffline bool
	// RevocationSetsDir and CertificatesDir hold the operator's revocation
	// sets and Product Attestation Authority certificates
	// (--revocation-sets-dir, --certificates-dir), read at every start; empty
	// is none.
	RevocationSetsDir string
	CertificatesDir   string
	// OTAUploadMaxInFlight and OTAUploadMaxSizeMB bound the uploads
	// (--ota-upload-max-in-flight, --ota-upload-max-size-mb).
	OTAUploadMaxInFlight int
	OTAUploadMaxSizeMB   int
	// BluetoothAdapter is the HCI id of the BLE adapter commission_with_code
	// may commission over (matterjs-server's --bluetooth-adapter); empty
	// is no BLE.
	BluetoothAdapter string
	// BluetoothProxies are the ESPHome Bluetooth proxies commission_with_code
	// may commission through (--bluetooth-proxy, repeatable;
	// thingfabric.dev/go-fabric/ble/esphome); one BLE backend, so not
	// with BluetoothAdapter.
	BluetoothProxies []esphome.Proxy
	// Web is the address of the pages (go-fabric-ui: the node family over
	// the bridge node, the controller family over the controller); empty
	// serves none. WebAdmin lets the pages write (token mode), WebAdminSource
	// admits only requests from that address as an admin (an Ingress
	// proxy); without either the pages show the status only.
	// WebAdminHomeAssistant (--web-admin-homeassistant) says the
	// WebAdminSource proxy is Home Assistant's Ingress: of its requests only
	// those of a Home Assistant administrator are an admin's.
	// WebAllowedHosts are the DNS names the pages answer under besides
	// loopback names and IP addresses (--web-allowed-hosts, name[,name...];
	// go-fabric-ui Options.AllowedHosts).
	// WebProxySource is the address of a proxy that forwards the
	// browser's Host unchanged and authenticates the user
	// (--web-proxy-source; go-fabric-ui Options.AllowHost): its requests
	// pass the host check under any name.
	// WebAdminUnauthenticated accepts an admin without a credential
	// (--web-admin-unauthenticated): --web-admin,
	// where every client reaching the pages is their admin — every local
	// process on a loopback --web, every network client beyond it — or a
	// --web-admin-source every local process shares (loopback,
	// unspecified, an address of this host).
	Web                     string
	WebAdmin                bool
	WebAdminUnauthenticated bool
	WebAdminSource          string
	WebAdminHomeAssistant   bool
	WebAllowedHosts         string
	WebProxySource          string
	// IssueURL is where the pages file an issue about a diagnostic
	// report (--issue-url, go-fabric-ui's Options.IssueURL): an http or
	// https URL with a host and no credentials, {title} and {body} its
	// placeholders; "off" offers only the copy (checkIssueURL makes it
	// empty).
	IssueURL string

	// reports is the server's own diagnostic report (kind server), set
	// by Run: it hears both halves' connections and adds its section to
	// every report go-fabric keeps. Not a flag.
	reports *serverReports

	// unknownEnv are the FABRIC_SERVER_ variables no flag reads. Not a flag.
	unknownEnv []string

	// supervisor is what WebAdminHomeAssistant relies on, set by Run. Not a
	// flag.
	supervisor *supervisorGate

	// apiAddr is the API listener's bound address, set by Run once it is
	// open: the pages' admin reads the integration URL from it
	// (apiSecrets). Not a flag.
	apiAddr net.Addr

	// Ready, when set, is called once, on Run's goroutine, when the
	// daemon serves the API: with the listener's bound address, the real
	// port also for a --listen on port 0. A start that fails never calls
	// it. For a caller of Run in the same process; not a flag.
	Ready func(bound net.Addr)
}

// The migrations of the flags the node registry replaced (go-fabric-ui
// contract 0.6.0: the first node is configuration, every further node is
// registry state created in the pages).
const (
	removedBridgeNode  = "--bridge-node: create further device nodes in the pages (--web with --web-admin or --web-admin-source, the node selector's \"Create node…\"); each keeps its own port, discriminator, passcode and store"
	removedNodeDefault = "--node-default: the default node is the --bridge-* one; create further device nodes in the pages (--web, the node selector's \"Create node…\")"
)

// env returns the environment variable name of a flag.
func env(flagName string) string {
	return "FABRIC_SERVER_" + strings.ToUpper(strings.ReplaceAll(flagName, "-", "_"))
}

// actionFlags are the flags that are actions, not configuration: they
// make the binary print its version or probe a URL instead of running,
// so no environment variable supplies them — a
// FABRIC_SERVER_VERSION left in a unit's environment would otherwise stop
// the daemon (a parse error) or make it exit 0, which Restart=on-failure
// does not restart.
var actionFlags = map[string]bool{"version": true, "health-check": true, "backup": true}

// These flags are matterjs-server's options, taken for compatibility
// (packages/matter-server/src/cli.ts:208-393 at 8e5c5ea4): --storage-path,
// --log-level, --primary-interface, --custom-cluster-poll-interval,
// --enable-time-sync, --thread-rest-probe-port,
// --default-fabric-label, --enable-test-net-dcl, --dcl-offline,
// --bluetooth-adapter, --disable-ota, --ota-upload-max-in-flight,
// --ota-upload-max-size-mb, --disable-auto-subscription, --revocation-sets-dir
// and --certificates-dir under their names, --vendor-id for its --vendorid. The
// others are this daemon's.

// ParseFlags reads the flags; an environment variable FABRIC_SERVER_<FLAG>
// supplies a flag that is not given, except the actionFlags.
func ParseFlags(args []string, stderr io.Writer) (Config, error) {
	var c Config
	fs := flag.NewFlagSet("fabric-server", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&c.Listen, "listen", "", "the API listener: host:port, or unix:/path (default unix:$XDG_RUNTIME_DIR/fabric-server.sock)")
	fs.StringVar(&c.Token, "token", "", "the bearer token every request must carry, at least 16 bytes, white space trimmed (required on a TCP listener beyond loopback, and with --bridge on any TCP listener); prefer --token-file or FABRIC_SERVER_TOKEN, as the command line is readable by every local user")
	fs.StringVar(&c.TokenFile, "token-file", "", "read the token from this file instead of --token (created with a new random token, mode 0600, when missing; readable by its owner only)")
	fs.StringVar(&c.ListenAllowedHosts, "listen-allowed-hosts", "", "the DNS names a TCP --listen without a token answers under, name[,name...] (host names only, no port); loopback names and IP literals always pass, every other Host is answered 403")
	fs.StringVar(&c.StoragePath, "storage-path", defaultStorage(), "the directory of the controller's database and the server's settings")
	fs.StringVar(&c.MatterListen, "matter-listen", "", "the controller's UDP address for Matter (default [::]:0)")
	fs.StringVar(&c.PrimaryInterface, "primary-interface", "", "the host interfaces the controller finds devices on, name[,name...]; one the host does not have stops the start; empty is every interface")
	fs.UintVar(&c.VendorID, "vendor-id", 0, "our fabric's vendor id on the first run (default 0xFFF1)")
	fs.StringVar(&c.Trust, "trust", "production", "the attestation roots: production (the DCL snapshot) or development (plus the CSA test roots)")
	fs.StringVar(&c.LogLevel, "log-level", "info", "the log level: critical, error, warning, notice, info or debug")
	fs.StringVar(&c.DefaultFabricLabel, "default-fabric-label", "", "pin the fabric label, at most 32 bytes (trimmed; blank is no pin); set_default_fabric_label then has no effect")
	fs.BoolVar(&c.DisableAutoSubscription, "disable-auto-subscription", false, "pair new nodes without the server's own subscription; enables subscribe and unsubscribe")
	fs.IntVar(&c.CustomClusterPollInterval, "custom-cluster-poll-interval", defaultPollInterval, "the seconds between two reads of values a device keeps in its vendor's cluster and does not report (the consumption of an Eve plug without the standard power cluster): "+strconv.Itoa(minPollInterval)+" to "+strconv.Itoa(maxPollInterval)+"; 0 reads none")
	fs.BoolVar(&c.DisableThreadTableRefresh, "disable-thread-table-refresh", false, "do not read the neighbour and route tables of the Thread nodes once a day; the network topology then shows them as last reported or read")
	fs.BoolVar(&c.EnableTimeSync, "enable-time-sync", false, "give the nodes with a clock this host's time: at commissioning, once a day, when they reconnect and when they report a time failure; only on a host whose clock a reliable service sets")
	fs.StringVar(&c.TimeZone, "time-zone", "", "with --enable-time-sync: the time zone the nodes get too, an IANA name (Europe/Berlin); it replaces the one a node has; empty sends none")
	fs.BoolVar(&c.ThreadDiagnostics, "thread-diagnostics", false, "ask the Thread border routers around for the diagnostics of their networks: every one DNS-SD announces on this host's networks gets requests to the REST API of OpenThread Border Router; without it get_thread_diagnostics has none")
	fs.IntVar(&c.ThreadRESTProbePort, "thread-rest-probe-port", otbr.DefaultPort, "with --thread-diagnostics: the TCP port of the border routers' REST API; 0 is the default")
	fs.StringVar(&c.RegulatoryLocation, "regulatory-location", "indoor-outdoor", "where the devices are used, told to a device with Wi-Fi or Thread at commissioning: indoor, outdoor or indoor-outdoor; a device that supports one of the two only gets that one")
	fs.StringVar(&c.CountryCode, "country-code", controllerapi.DefaultCountryCode, "the country the devices are used in, told to a device with Wi-Fi or Thread at commissioning: two letters A-Z (ISO 3166-1 alpha-2: DE), or XX for none stated")
	fs.BoolVar(&c.Controller, "controller", true, "run the controller half (/ws)")
	fs.BoolVar(&c.Bridge, "bridge", false, "run the bridge half (/bridge): a bridge node whose devices a client declares")
	fs.StringVar(&c.BridgeListen, "bridge-listen", "", "the bridge node's UDP address for Matter (default :5540)")
	fs.UintVar(&c.BridgePasscode, "bridge-passcode", 0, "the bridge node's setup passcode; unset (0) is a random one drawn on the first start and kept in --storage-path's "+bridgeCredentialsFile+" (the pages' admin sees the pairing codes)")
	fs.UintVar(&c.BridgeDiscriminator, "bridge-discriminator", 3840, "the bridge node's discriminator")
	fs.BoolVar(&c.BridgeWindowWhileUnpaired, "bridge-window-while-unpaired", false, "keep every device node's commissioning window open, on its configured passcode, while the node has no fabric; without it a node is commissionable only once a /bridge client (open_pairing_window) or the pages open a window")
	fs.UintVar(&c.BridgeVendorID, "bridge-vendor-id", 0xFFF1, "the bridge node's vendor id (the CSA test vendor by default)")
	fs.UintVar(&c.BridgeProductID, "bridge-product-id", 0x8001, "the bridge node's product id")
	fs.StringVar(&c.BridgeLabel, "bridge-label", "fabric-server bridge", "the bridge node's NodeLabel, at most 32 bytes")
	fs.StringVar(&c.BridgeMDNSInterfaces, "bridge-mdns-interfaces", "", "the host interfaces the device nodes announce and answer mDNS on, name[,name...] (a dual-homed host behind an mDNS reflector names its LAN interface); empty is every multicast-capable interface")
	fs.DurationVar(&c.BridgeResultTimeout, "bridge-result-timeout", 5*time.Second, "how long a write or command event waits for the bridge client's result")
	fs.StringVar(&c.BridgeExtensions, "bridge-extensions", "", "the ahead-of-matter.js register IDs the bridge node enables, id[,id...] (go-fabric notes/parity/by_design.md); a declaration selecting a feature of one not enabled is refused; "+extensionHelp())
	fs.StringVar(&c.BridgeSpecLevel, "bridge-spec-level", "", "the specification level the bridge node composes at (default "+string(matterProfile().Level())+"): "+levelList())
	fs.StringVar(&c.BridgeProfile, "bridge-profile", "", "the controller profiles the bridge node composes for, name[,name...]: "+profileList())
	fs.StringVar(&c.BridgeBluetoothAdapter, "bridge-bluetooth-adapter", "", "the BLE adapter (0 for hci0, or an adapter name) the first device node is commissioned over while it has no fabric — a node without a network at first boot; needs --bridge and a --bridge-passcode other than the public test passcode 20202021 (anyone in Bluetooth range could commission the node), and not the --bluetooth-adapter one; the host runs bluetoothd and lets the daemon use org.bluez on the system bus (Linux, BlueZ); empty is no radio")
	fs.StringVar(&c.BridgeWiFiInterface, "bridge-wifi-interface", "", "the Wi-Fi interface (wlan0) the first device node joins the network a commissioner provisions on, through wpa_supplicant; needs --bridge; the host runs wpa_supplicant with its D-Bus interface (fi.w1.wpa_supplicant1 on the system bus) and NetworkManager does not manage the interface; empty is no Wi-Fi driver")
	fs.IntVar(&c.NodeLimit, "node-limit", defaultNodeLimit, "the most device nodes the pages may create beside the --bridge-* one (the node registry, nodes.json)")
	fs.BoolVar(&c.ControllerKeepOnboardingCodes, "controller-keep-onboarding-codes", false, "keep the pairing code of a device the controller pairs in its own (Basic) commissioning mode and show it in the pages' onboarding inventory (admins only); the database then holds one setup code per paired device")
	fs.IntVar(&c.ControllerDiagnosticsCapacity, "controller-diagnostics-capacity", 0, "the events the controller's diagnostic trace keeps (the pages' Diagnostics tab), the oldest dropped first; 0 is go-fabric's default ("+strconv.Itoa(diag.DefaultDiagnosticsCapacity)+")")
	fs.IntVar(&c.MaxConnections, "max-connections", 0, "the /ws clients served at once; one more is answered 503 before the upgrade; 0 is "+strconv.Itoa(controllerapi.DefaultMaxConnections))
	fs.Var(removedFlag(removedBridgeNode), "bridge-node", "removed: "+removedBridgeNode)
	fs.Var(removedFlag(removedNodeDefault), "node-default", "removed: "+removedNodeDefault)
	fs.StringVar(&c.SealKeyFile, "seal-key-file", "", "seal the secrets of the controller's database and of every device node's store at rest under the key in this file (64 hex digits; created with a new random key when missing; readable by its owner only); one-way: a sealed store does not open without the key — keep it outside the storage directory's backup")
	fs.StringVar(&c.SealKeyPreviousFile, "seal-key-previous-file", "", "rotate: reseal every store from the key in this file to --seal-key-file's at start; a store already under the new key is left as it is")
	fs.BoolVar(&c.SealKeyPreviousRemove, "seal-key-previous-remove", false, "remove the --seal-key-previous-file file once everything in --storage-path is under --seal-key-file's key (every store file opened in this start, every sealed settings file opens under the key), before serving; kept otherwise, with the reasons logged; needs --seal-key-previous-file")
	fs.BoolVar(&c.ShowVersion, "version", false, "print the version and exit")
	fs.StringVar(&c.HealthCheck, "health-check", "", "probe this /health URL and exit 0 when healthy, instead of running")
	fs.StringVar(&c.Backup, "backup", "", "snapshot or remove: ask the daemon running on --backup-socket for the hot backup's store snapshots, or to remove them, and exit instead of running (a host's pre- and post-backup hook); remove exits 0 also when the daemon does not answer")
	fs.StringVar(&c.BackupSocket, "backup-socket", "", "the hot backup's Unix socket (directory created 0700, socket 0600): the daemon serves the store snapshots on it, --backup asks it; empty serves none")
	fs.BoolVar(&c.SnapshotOnStop, "snapshot-on-stop", false, "copy every store to its backup snapshot (<store>.snapshot) when the daemon stops, for a host that backs up a stopped daemon's directory without its live stores; the next start removes them")
	fs.BoolVar(&c.EnableTestNetDCL, "enable-test-net-dcl", false, "trust the CSA test roots besides the production DCL (as --trust development); OTA also asks the test-net DCL and offers its test images")
	fs.BoolVar(&c.DisableOTA, "disable-ota", false, "turn the OTA push off: no update manager, no OTA provider, no /ota-upload route; check_node_update, update_node and initiate_ota_upload answer \"OTA is disabled\"")
	fs.BoolVar(&c.DCLOffline, "dcl-offline", false, "ask no DCL ledger: OTA offers the stored images only, get_vendor_names answers from the embedded snapshot")
	fs.StringVar(&c.RevocationSetsDir, "revocation-sets-dir", "", "refuse to commission a device whose certificate a revocation set in this directory lists: every *.json, as connectedhomeip's generate_revocation_set.py writes it, read at every start; an invalid file is logged and skipped, a directory that cannot be read stops the start; empty is no revocation check")
	fs.StringVar(&c.CertificatesDir, "certificates-dir", "", "trust the PAA certificates in this directory: *.paa.der and *.paa.pem as test roots (with --enable-test-net-dcl or --trust development only), *.prod.paa.der and *.prod.paa.pem as production roots; read at every start, the files stay")
	fs.IntVar(&c.OTAUploadMaxInFlight, "ota-upload-max-in-flight", controllerapi.DefaultOTAUploadsInFlight, "the OTA upload ids issued and not yet finished at once; 0 is the default")
	fs.IntVar(&c.OTAUploadMaxSizeMB, "ota-upload-max-size-mb", controllerapi.DefaultOTAUploadSize>>20, "the largest OTA image an upload accepts, in MiB; 0 is the default")
	fs.StringVar(&c.BluetoothAdapter, "bluetooth-adapter", "", "the BLE adapter commission_with_code may commission over: an HCI id (0 for hci0) or an adapter name (hci1); empty is no BLE (Linux, BlueZ)")
	fs.Var((*proxyList)(&c.BluetoothProxies), "bluetooth-proxy", "an ESPHome Bluetooth proxy commission_with_code may commission through: host[:port][,key] (port 6053, key the base64 API encryption key); repeatable; not with --bluetooth-adapter")
	fs.StringVar(&c.Web, "web", "", "serve the pages (go-fabric-ui) on this address — the bridge node's with --bridge, the controller's with --controller; the status only unless --web-admin or --web-admin-source; a DNS name in the Host only with --web-allowed-hosts")
	fs.BoolVar(&c.WebAdmin, "web-admin", false, "let the pages write, show the pairing code and use the controller's admin routes (the page's token mode, no credential); only with --web-admin-unauthenticated; not with --web-admin-source")
	fs.BoolVar(&c.WebAdminUnauthenticated, "web-admin-unauthenticated", false, "accept an admin without a credential: --web-admin (every client that reaches the pages, over plain HTTP — every local process on a loopback --web, every network client beyond it), or a --web-admin-source that is loopback or this host's (every local process)")
	fs.StringVar(&c.WebAllowedHosts, "web-allowed-hosts", "", "the DNS names the pages answer under, name[,name...] (host names only, no port); loopback names and IP addresses always pass")
	fs.StringVar(&c.WebProxySource, "web-proxy-source", "", "the IP address of a proxy that forwards the browser's Host unchanged and authenticates the user (an Ingress proxy: 172.30.32.2 in a Home Assistant add-on): its requests pass the pages' host check under any name; never an address a browser connects from (a loopback, unspecified or host address is refused)")
	fs.StringVar(&c.IssueURL, "issue-url", DefaultIssueURL, "where the pages' \"Open issue\" files an issue about a diagnostic report: an http or https URL with a host and no credentials, {title} and {body} its placeholders (the report's public variant); "+IssueURLOff+" offers only \"Copy issue text\"")
	fs.StringVar(&c.WebAdminSource, "web-admin-source", "", "admit page requests from this IP address only, as an admin (an Ingress proxy: 172.30.32.2 in a Home Assistant add-on); a loopback, unspecified or host address only with --web-admin-unauthenticated, as every local process shares it")
	fs.BoolVar(&c.WebAdminHomeAssistant, "web-admin-homeassistant", false, "the --web-admin-source proxy is Home Assistant's Ingress and this is an add-on: only a Home Assistant administrator is the pages' admin, by the groups Supervisor "+minSupervisorText+" or later states; every other user, and everyone on an older Supervisor, sees the status only")
	set := map[string]bool{}
	if err := fs.Parse(args); err != nil {
		return c, err
	}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	var errs []error
	known := map[string]bool{}
	fs.VisitAll(func(f *flag.Flag) {
		known[env(f.Name)] = true
		if set[f.Name] || actionFlags[f.Name] {
			return
		}
		v, ok := os.LookupEnv(env(f.Name))
		if !ok {
			return
		}
		values := []string{v}
		if f.Name == "bluetooth-proxy" {
			// The list form: one entry per line, so a host passes the
			// proxies' keys outside the command line; an entry keeps its
			// spaces (esphome.ParseProxy trims around the comma).
			values = nil
			for line := range strings.SplitSeq(v, "\n") {
				if line = strings.TrimSpace(line); line != "" {
					values = append(values, line)
				}
			}
		}
		for _, v := range values {
			if err := fs.Set(f.Name, v); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", env(f.Name), err))
			}
		}
		set[f.Name] = true
	})
	// A credential named without a value is a mistake (a variable that did
	// not expand, a secret that is not there), and starting without one would
	// open the API to whom it was meant to keep out.
	for _, f := range []struct{ name, value string }{{"token", c.Token}, {"token-file", c.TokenFile}} {
		if set[f.name] && f.value == "" {
			errs = append(errs, fmt.Errorf("--%s (or %s) is given without a value: give one, or leave it out for an API without a token", f.name, env(f.name)))
		}
	}
	c.unknownEnv = unknownEnv(known)
	return c, errors.Join(errs...)
}

// unknownEnv are the names of the environment's FABRIC_SERVER_ variables that
// belong to no flag, sorted. They are named in the log and do not stop the
// start: Kubernetes sets some of its own for a service called fabric-server
// (FABRIC_SERVER_SERVICE_HOST).
func unknownEnv(known map[string]bool) []string {
	var out []string
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); strings.HasPrefix(name, env("")) && !known[name] {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// defaultStorage is $STATE_DIRECTORY (systemd's StateDirectory), else
// $XDG_STATE_HOME/fabric-server, else ./data.
func defaultStorage() string {
	if d := os.Getenv("STATE_DIRECTORY"); d != "" {
		return strings.Split(d, ":")[0]
	}
	if d := os.Getenv("XDG_STATE_HOME"); d != "" {
		return filepath.Join(d, "fabric-server")
	}
	return "data"
}

// levels are the values of --log-level, six of matterjs-server's nine
// (LOG_LEVELS, packages/matter-server/src/cli.ts:40 at 8e5c5ea4).
var levels = map[string]slog.Level{
	"critical": slog.LevelError + 4, "error": slog.LevelError, "warning": slog.LevelWarn,
	"notice": slog.LevelInfo + 2, "info": slog.LevelInfo, "debug": slog.LevelDebug,
}

// Run runs the daemon until ctx ends.
//
//nolint:funlen // the composition root builds everything in one place, in order
func Run(ctx context.Context, c Config, stderr io.Writer) error {
	if c.ShowVersion {
		_, _ = fmt.Fprintln(stderr, version.String())
		return nil
	}
	if c.HealthCheck != "" {
		token, _, err := apiToken(c, false, slog.New(slog.DiscardHandler))
		if err != nil {
			return err
		}
		return probe(ctx, c.HealthCheck, token)
	}
	if c.Backup != "" {
		return backupHook(ctx, c, stderr)
	}
	lvl := new(slog.LevelVar)
	l, ok := levels[strings.ToLower(c.LogLevel)]
	if !ok {
		return fmt.Errorf("--log-level %q, want critical, error, warning, notice, info or debug", c.LogLevel)
	}
	lvl.Set(l)
	log, ring := newLogger(stderr, lvl)
	// Every deferred stop below shares one budget.
	td := newTeardown(ctx, teardownBudget, log)
	defer td.close()
	ops := operations{ring: ring, started: time.Now()}
	listen, err := protocol.ParseListen(c.Listen)
	if err != nil {
		return err
	}
	if err := checkWebAdmin(c); err != nil {
		return err
	}
	if c.IssueURL, err = checkIssueURL(c.IssueURL); err != nil {
		return err
	}
	c.reports = newServerReports(log)
	if err := checkSealKeyPlace(c); err != nil {
		return err
	}
	if err := prepareStorage(c.StoragePath, log); err != nil {
		return err
	}
	// One daemon at a time in the directory, from here to the snapshots at
	// the stop (deferred first, so it runs last): a second start ends before
	// it touches a file there.
	unlock, err := lockStorage(c.StoragePath)
	if err != nil {
		return err
	}
	defer unlock()
	if err := tidySettings(c.StoragePath, log); err != nil {
		return err
	}
	// A hot backup's snapshot is adopted, or one beside its live store
	// removed, before any store opens (go-fabric
	// docs/guides/persistence.md, "Hot backup of a running node", step 4,
	// at v0.38.0).
	if err := adoptSnapshots(c.StoragePath, log); err != nil {
		return err
	}
	// The stores' snapshots at the stop run last, after every store
	// closed (the deferred stops below run before this one), and only
	// after a start that served.
	var serving bool
	if c.SnapshotOnStop {
		defer func() {
			if serving {
				snapshotAtStop(c.StoragePath, log)
			}
		}()
	}
	token, tokenCreated, err := apiToken(c, true, log)
	if err != nil {
		return err
	}
	c.Token = token
	if err := protocol.CheckListen(listen, c.Token); err != nil {
		return err
	}
	if err := checkAdminSecret(c); err != nil {
		return err
	}
	if err := checkBridgeListen(c, listen); err != nil {
		return err
	}
	if _, err := protocol.AllowHosts(hostList(c.ListenAllowedHosts), http.NotFoundHandler()); err != nil {
		return fmt.Errorf("--listen-allowed-hosts: %w", err)
	}
	// The default node's passcode: given, or kept in
	// bridge-credentials.json, or drawn in memory on the first start and
	// written once the default node's store opened (below).
	// A file in clear is read here, before the checks that need it; a
	// sealed one waits for the key (below, after openSealing).
	var credsSealed, passcodeDrawn bool
	// passcodeKept: no --bridge-passcode, the file holds the passcode.
	passcodeKept := c.Bridge && c.BridgePasscode == 0
	if c.Bridge {
		if credsSealed = bridgeCredentialsSealed(c); !credsSealed {
			passcode, drawn, _, err := bridgePasscode(c, sealfile.Keys{})
			if err != nil {
				return err
			}
			c.BridgePasscode, passcodeDrawn = passcode, drawn
		}
		warnPublicPasscode(c, log)
	}
	if c.VendorID > 0xFFFF {
		return fmt.Errorf("--vendor-id %d is above 0xFFFF", c.VendorID)
	}
	if err := checkRegulatory(c); err != nil {
		return err
	}
	if err := checkInterfaces(c); err != nil {
		return err
	}
	if err := checkPollInterval(c); err != nil {
		return err
	}
	if _, err := timeZone(c); err != nil {
		return err
	}
	if err := checkProbePort(c); err != nil {
		return err
	}
	if err := checkNodeRadio(c); err != nil {
		return err
	}
	if err := checkBridgeLabel(c); err != nil {
		return err
	}
	c.DefaultFabricLabel = strings.TrimSpace(c.DefaultFabricLabel)
	if err := checkFabricLabel(c); err != nil {
		return err
	}
	if c.Controller || c.Trust != "" {
		if _, err := trustMode(c); err != nil {
			return err
		}
	}
	// The device nodes' configuration and the registry's nodes.json are
	// checked here, before the listener, the controller's database or a
	// node's store opens.
	var reg *nodeRegistry
	if c.Bridge {
		if err := checkBridgeConfig(c, log); err != nil {
			return err
		}
		warnFormerExtensions(c, log)
		if reg, err = openRegistry(registryOptions{dir: c.StoragePath, limit: c.NodeLimit, primary: primaryNode(c)}); err != nil {
			return err
		}
	}
	log.Info("fabricserver.start", slog.String("version", version.Version), slog.String("go_fabric", version.GoFabric()), slog.String("listen", listen.String()))
	if tokenCreated {
		log.Info("fabricserver.token.created", slog.String("file", c.TokenFile), slog.String("reason", "a new API token: clients send it as Authorization: Bearer <token> or ?token=<token>"))
	}
	if len(c.unknownEnv) > 0 {
		log.Warn("fabricserver.env.unknown", slog.Any("names", c.unknownEnv),
			slog.String("reason", "no flag reads these variables: a mistyped name has no effect"))
	}
	if listen.Network == "tcp" && c.Token == "" {
		log.Info("fabricserver.api.no_token", slog.String("listen", listen.String()),
			slog.String("reason", "the API takes requests without a token: every user and process of this host may use it"))
	}
	warnTrust(c, log)
	warnWebAdmin(c, log)
	warnPlainToken(c, listen, log)
	// The API listener first, before the stores open and the controller
	// or a node starts: an instance with another storage directory on a live
	// socket, or a tokenless listener bound beyond loopback, refuses before it
	// touches fabric-server.db or a node's store. It accepts no request until
	// Serve below (the kernel queues the connections).
	ln, err := listen.Open(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = ln.Close() }()
	if err := protocol.CheckBound(ln.Addr(), c.Token); err != nil {
		return err
	}
	c.apiAddr = ln.Addr()
	seal, err := openSealing(c, log)
	if err != nil {
		return err
	}
	// nodes.json opens under the key; a sealed file waited
	// for it, before any store opens.
	if reg != nil {
		if err := reg.unseal(seal.files()); err != nil {
			return seal.explain(err)
		}
	}
	// The default node's kept passcode under the key: a
	// sealed bridge-credentials.json opens now; one in clear, or under the
	// previous key, is sealed once the node's store opened.
	var resealCredentials bool
	switch {
	case credsSealed:
		passcode, _, reseal, err := bridgePasscode(c, seal.files())
		if err != nil {
			return seal.explain(err)
		}
		c.BridgePasscode, resealCredentials = passcode, reseal
		// The passcode's own checks, which could not run before the key.
		warnPublicPasscode(c, log)
		if err := checkNodeRadio(c); err != nil {
			return err
		}
	case passcodeKept:
		// In clear (kept or drawn above): sealed once a key is set.
		resealCredentials = seal.sealer() != nil
	}
	if seal == nil && c.Controller && c.ControllerKeepOnboardingCodes {
		log.Warn("fabricserver.seal.off", slog.String("reason", "--controller-keep-onboarding-codes without --seal-key-file: the database keeps the codes unsealed"))
	}

	var api *controllerapi.Server
	var ctrl *controller.Controller
	var ctrlPages fabricui.ControllerSource
	if c.Controller {
		if c.MaxConnections < 0 {
			return fmt.Errorf("--max-connections %d is negative", c.MaxConnections)
		}
		if c.ControllerDiagnosticsCapacity < 0 {
			return fmt.Errorf("--controller-diagnostics-capacity %d is negative", c.ControllerDiagnosticsCapacity)
		}
		if err := checkOTAFlags(c); err != nil {
			return err
		}
		trust, err := trustStore(ctx, c, log)
		if err != nil {
			return err
		}
		central, err := bleCentral(ctx, c, log)
		if err != nil {
			return err
		}
		// The central goes before the controller (registered again after
		// the controller's close below, so it runs first); once, also when
		// the start fails before the controller exists.
		closeCentral := sync.OnceFunc(func() {
			if cl, ok := central.(io.Closer); ok {
				_ = cl.Close()
			}
		})
		defer closeCentral()
		// The controller's database through go-fabric's opener
		// (controller.OpenDB, since v0.12.1): no SQLite driver of our own.
		if c.ControllerKeepOnboardingCodes && c.Web == "" {
			// The codes are kept, and without --web nothing shows them
			// (no /ws command, #74).
			log.Warn("fabricserver.onboarding_codes.unserved", slog.String("reason", "--controller-keep-onboarding-codes without --web: the database keeps the codes and no page shows them"))
		}
		// server.json under the keys before the database is touched: one
		// under a third key is refused before Reseal rewrites
		// fabric-server.db; controllerapi.New opens it
		// again below.
		if err := seal.checkFile(filepath.Join(c.StoragePath, controllerapi.SettingsFile)); err != nil {
			return seal.explain(err)
		}
		dbPath := filepath.Join(c.StoragePath, controllerStore)
		_, statErr := os.Stat(dbPath)
		db, err := controller.OpenDB(dbPath)
		if err != nil {
			return err
		}
		defer func() { _ = db.Close() }()
		if err := seal.resealController(ctx, db, dbPath, statErr == nil); err != nil {
			return err
		}
		// server.json opens under the key; a success marks
		// nothing as opened, since a clear file proves no key.
		ledger := dclClient(c, log)
		apiOpts := controllerOptions(c, log, lvl, central, seal, ledger)
		apiOpts.Connections = connObserver(c.reports)
		api, err = controllerapi.New(apiOpts)
		if err != nil {
			return seal.explain(err)
		}
		cfg := controller.Config{
			Version: matterVersion,
			DB:      db, Attestation: trust, Listen: c.MatterListen,
			VendorID: datatype.VendorID(c.VendorID), Label: api.FabricLabel(), Logger: log, //nolint:gosec // checked above
			// The nodes start once every observer is registered on the
			// registry (Registry().Start below): a registration sees a
			// node's events from the moment it is made (go-fabric
			// controller/controller.go:138-145 at v0.36.1; before v0.36.1
			// that Start started no stored node, go-fabric #729).
			ManualStart:         true,
			KeepOnboardingCodes: c.ControllerKeepOnboardingCodes,
			Sealer:              seal.sealer(),
		}
		if err := controllerFlags(&cfg, c, log); err != nil {
			return err
		}
		controllerTelemetry(&cfg, c)
		// The OTA push: the update manager and the provider
		// on the controller's own identity, over the file-backed image
		// store and the ledger client get_vendor_names shares.
		ota, err := openOTA(c, ledger, log)
		if err != nil {
			return err
		}
		if ota != nil {
			cfg.OTA = ota.config
		}
		// The controller pages' stream: go-fabric-ui's hooks, which
		// register on the controller's registry in gofabric.ControllerOf
		// (go-fabric-ui v0.20.0), beside the half's own observers.
		var pageHooks *gofabric.Hooks
		if c.Web != "" {
			pageHooks = gofabric.NewHooks()
		}
		// The controller side of cameras, always on, as matterjs-server
		// composes its camera controller endpoint unconditionally
		// (packages/ws-controller/src/controller/ControllerNode.ts:147 at
		// 8e5c5ea4): the controller serves
		// the Camera Controller endpoint with its requestor, and opens
		// outgoing TCP, which camera.New requires and which falls back to
		// UDP for a peer without TCP (go-fabric
		// controller/controller.go:225-227, :236-240 at v0.32.0).
		cfg.Camera = &controller.CameraConfig{}
		cfg.TCP = controller.TCPConfig{Outgoing: true}
		controllerapi.RegisterClusters()
		ctrl, err = controller.New(ctx, cfg)
		if err := seal.explain(err); err != nil {
			return fmt.Errorf("controller: %w", err)
		}
		seal.storeOpened(dbPath)
		// The half's observers first, so a node's changes reach /ws
		// before the services built below see them.
		stopObserving := api.Observe(ctrl.Registry())
		// The network graph of the nodes (go-fabric controller/topology,
		// matterjs-server's packages/ws-controller/src/controller/
		// NetworkTopologyService.ts at 8e5c5ea4): built with or without
		// --web, get_network_topology needs it; topology.New observes the
		// controller's registry itself (go-fabric v0.36.0).
		topo := topology.New(ctrl, topology.Config{})
		// The values the nodes do not report, read again on a schedule
		// (refreshRules).
		reread := refresh.New(ctrl, refresh.Config{Rules: refreshRules(c), Logger: log})
		var cam *camera.Service
		defer func() { //nolint:contextcheck // the teardown outlives ctx
			// The camera service ends the sessions the closing sockets did
			// not release (api.Shutdown closes every socket first), then
			// the graph stops before the pages' hooks and the controller
			// (Service.Close detaches it from the registry and cancels a
			// refresh in flight); the pages' hooks stop their
			// node_updated timers and their topology subscription before
			// the controller goes (gofabric.Hooks.Close).
			if cam != nil {
				if err := cam.Close(td.context()); err != nil {
					log.Warn("fabricserver.camera.close_failed", slog.Any("error", err))
				}
			}
			if err := reread.Close(td.context()); err != nil {
				log.Warn("fabricserver.refresh.close_failed", slog.Any("error", err))
			}
			topo.Close()
			stopObserving()
			if pageHooks != nil {
				pageHooks.Close()
			}
			if err := ctrl.Close(td.context()); err != nil {
				log.Warn("fabricserver.controller.close_failed", slog.Any("error", err))
			}
		}()
		defer closeCentral()
		cam, err = camera.New(ctx, ctrl, camera.Config{Observer: api.CameraObserver(), Logger: log})
		if err != nil {
			return fmt.Errorf("camera: %w", err)
		}
		// The controller's diagnostic reports, one source for /ws and the
		// pages, with the server's section in each and its own kind.
		c.reports.addSections(ctrl)
		reports := controllerReports(ctrl, c.reports)
		if err := api.Start(ctx, ctrl, controllerapi.Services{Topology: topo, Camera: cam, OTA: ota.services(ctrl), Reports: wireReports{reports}}); err != nil {
			return err
		}
		if pageHooks != nil {
			ctrlPages = controllerSource(ctrl, topo, api, pageHooks, ota.imageStore(), c.ControllerKeepOnboardingCodes, reports, log)
		}
		// Every observer is registered: the commissioned nodes start.
		if err := ctrl.Registry().Start(ctx); err != nil {
			return fmt.Errorf("controller: %w", err)
		}
	}

	// The device nodes: the default one of the --bridge-* flags, then
	// the node registry's (nodes.json), each its own node, store, mDNS
	// advertiser and bridge half (startBridge), started, erased and ended
	// by one lifecycle. The registry's nodes stop before the default one;
	// each stop stops the half's current node, the one an erase brought
	// back if any.
	var def *bridgeHalf
	var life *nodeLifecycle
	routes := newBridgeRoutes()
	if c.Bridge {
		spec := primaryNode(c)
		// The first node's radio and Wi-Fi, opened before it is built and
		// closed after its last run stopped (deferred before def.stop, so
		// it runs after it).
		radio, err := openNodeRadio(ctx, c, log)
		if err != nil {
			return err
		}
		defer radio.close()
		life = newNodeLifecycle(ctx, nodeStarter(c, radio, seal, log), routes, log)
		life.dir = c.StoragePath
		life.reports = c.reports
		lifecycleCreated(life)
		def, err = life.startHalf(spec)
		if err != nil {
			return err
		}
		defer func() { _ = def.stop(td.context(), log) }() //nolint:contextcheck // the teardown outlives ctx
		reg.nodeLifecycle = life
		// The default node's store opened under the key: a nodes.json in
		// clear, or under the previous key, is sealed now.
		if err := reg.sealAtRest(); err != nil {
			return err
		}
		// The removals nodes.json records are finished; a
		// store file it names neither way is never removed, and keeps a
		// rotation's previous key with its name in the reason.
		reg.finishRemovals()
		for _, name := range reg.unnamedStores() {
			log.Warn("fabricserver.registry.unnamed_store", slog.String("file", name),
				slog.String("reason", "no node and no removal in nodes.json names this store: it is kept, never removed by the daemon (docs/operations.md, Deleting a node)"))
			seal.keep(name + " is named by no node and no removal in nodes.json (kept)")
		}
		// A drawn passcode is written now, the one time: sealed under the
		// key the store proved, in clear only without a key; a kept one in
		// clear, or under the previous key, is sealed now.
		if passcodeDrawn || (resealCredentials && seal.sealer() != nil) {
			file := filepath.Join(c.StoragePath, bridgeCredentialsFile)
			if err := writeBridgeCredentials(c.StoragePath, c.BridgePasscode, seal.files()); err != nil {
				return err
			}
			if passcodeDrawn {
				log.Info("fabricserver.bridge.passcode_drawn", slog.String("file", file),
					slog.String("reason", "the bridge node's passcode is a random one, kept there; the pages' admin sees the pairing codes"))
			}
			if seal.sealer() != nil {
				log.Info("fabricserver.seal.sealed", slog.String("file", file))
			}
		}
		for _, key := range reg.startAll() {
			seal.keep("the registry node " + key + " did not start")
		}
		defer func() { reg.stopAll(td.context()) }() //nolint:contextcheck // the teardown outlives ctx
	}
	if c.Web != "" {
		if c.WebAdminHomeAssistant {
			c.supervisor = newSupervisorGate(log)
			gctx, gcancel := context.WithCancel(ctx)
			gone := make(chan struct{})
			go func() { defer close(gone); c.supervisor.run(gctx) }()
			defer func() { gcancel(); <-gone }()
		}
		stop, err := serveWeb(ctx, c, life, def, reg, ctrlPages, ops, log)
		if err != nil {
			return err
		}
		defer stop()
	}

	// The stores of this start opened under the key: the previous key
	// file goes when asked, if nothing else in the storage
	// directory still needs it; what the key does not cover is named.
	seal.removePrevious()
	seal.reportUnsealed()
	if c.BackupSocket != "" {
		// The hot backup's socket, once every store is open: a snapshot
		// never meets a store's start; the hook waits for the socket. It
		// ends before the controller and the nodes stop (deferred after
		// their stops, so it runs first).
		if bl, err := listenBackup(ctx, c.BackupSocket); err != nil {
			log.Error("fabricserver.backup.listen_failed", slog.String("socket", c.BackupSocket), slog.Any("error", err),
				slog.String("reason", "the daemon serves no hot backup: a backup hook fails until the socket opens"))
		} else {
			hb := &hotBackup{dir: c.StoragePath, ctrl: ctrl, life: life, reg: reg, log: log}
			bctx, bcancel := context.WithCancel(ctx)
			backupDone := make(chan struct{})
			go func() {
				defer close(backupDone)
				if err := serveBackup(bctx, bl, c.BackupSocket, hb); err != nil {
					log.Error("fabricserver.backup.serve", slog.Any("error", err))
				}
			}()
			defer func() { bcancel(); <-backupDone }()
		}
	}
	handler, err := apiHandler(c, listen, api, routes, log)
	if err != nil {
		return err
	}
	srv := newHTTPServer(handler)
	served := make(chan error, 1)
	limited := limitConns(ln, apiLimits(c), log)
	go func() { served <- serveAPI(srv, limited) }()
	log.Info("fabricserver.listening", slog.String("listen", protocol.Listen{Network: listen.Network, Address: ln.Addr().String()}.String()))
	serving = true
	if c.Ready != nil {
		c.Ready(ln.Addr())
	}
	// A listener that fails ends the daemon like a signal, through the
	// same shutdown, and Run returns its error after it.
	var serveErr error
	select {
	case <-ctx.Done():
	case err := <-served:
		if !errors.Is(err, http.ErrServerClosed) {
			serveErr = err
			log.Error("fabricserver.serve", slog.Any("error", err))
		}
	}
	if life != nil {
		life.stopping()
	}
	var halves []shutdowner
	for _, h := range routes.all() {
		halves = append(halves, h.Server)
	}
	var whole shutdowner
	if api != nil {
		whole = api
	}
	shutdownHalves(ctx, whole, halves)
	// The halves closed their clients: what the HTTP server still holds
	// is a request in flight (a page's), bounded alike.
	shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), halfShutdownBudget)
	defer cancel()
	_ = srv.Shutdown(shutdown)
	afterAPIShutdown()
	if serveErr != nil {
		return serveErr
	}
	log.Info("fabricserver.stopped")
	return nil
}

// serveAPI is the API server's Serve on ln; a variable so a test can make
// the listener fail.
var serveAPI = func(srv *http.Server, ln net.Listener) error { return srv.Serve(ln) }

// lifecycleCreated sees the device nodes' lifecycle Run made (a seam: a
// test checks Run's stop marks it stopping on every path).
var lifecycleCreated = func(*nodeLifecycle) {}

// warnPlainToken warns where the API token crosses plain HTTP beyond
// loopback: /ws on a non-loopback TCP listener (ws://), and
// the pages beyond loopback with the token as their admin secret (the
// browser sends it in a header over http://). Both are accepted, as the
// same rule for both; the warning advises a TLS proxy in front. In
// source mode (--web-admin-source) the pages hand the token to the
// source's requests (HostSecrets) over plain HTTP too, but the operator
// named the only peer it goes to: one info line naming the source, not
// the warning. The token is in no line.
func warnPlainToken(c Config, listen protocol.Listen, log *slog.Logger) {
	if c.Token == "" {
		return
	}
	if listen.Network == "tcp" && !listen.Loopback() {
		log.Warn("fabricserver.api.plain_ws", slog.String("listen", listen.String()),
			slog.String("reason", "the API token crosses this listener in clear (ws://, no TLS): beyond this host, put a TLS proxy or an SSH tunnel in front"))
	}
	if c.Web == "" || (protocol.Listen{Network: "tcp", Address: c.Web}).Loopback() {
		return
	}
	switch {
	case c.WebAdmin:
		log.Warn("fabricserver.web.plain_http", slog.String("web", c.Web),
			slog.String("reason", "the pages take the API token as their admin secret over plain HTTP (no TLS): beyond this host, put a TLS proxy in front"))
	case c.WebAdminSource != "":
		reason := "the pages hand the API token to --web-admin-source's requests, and to no other, over plain HTTP (no TLS)"
		if c.WebAdminHomeAssistant {
			reason = "the pages hand the API token to a Home Assistant administrator's requests through --web-admin-source, and to no other, over plain HTTP (no TLS)"
		}
		log.Info("fabricserver.web.token_to_source", slog.String("web", c.Web), slog.String("admin_source", c.WebAdminSource),
			slog.String("reason", reason))
	}
}

// warnWebAdmin logs the accepted unauthenticated admin of the pages:
// with --web, where checkWebAdmin made --web-admin-unauthenticated a
// condition of --web-admin and of a --web-admin-source every local
// process shares; without --web no page is served.
func warnWebAdmin(c Config, log *slog.Logger) {
	switch {
	case c.Web == "":
	case c.WebAdmin && c.Token != "":
		// The pages ask for the API token: nothing to
		// accept.
		if c.WebAdminUnauthenticated {
			log.Info("fabricserver.web.admin_unauthenticated_unused", slog.String("web", c.Web),
				slog.String("reason", "--web-admin-unauthenticated has no effect: with an API token the pages ask for it as their admin secret"))
		}
	case c.WebAdmin:
		log.Warn("fabricserver.web.admin_unauthenticated", slog.String("web", c.Web),
			slog.String("reason", "--web-admin-unauthenticated: every client that reaches the pages is their admin (pairing codes, erase, the controller's admin routes); --web-admin-source with an authenticating proxy on another address needs no such acceptance"))
	case c.WebAdminSource != "" && c.WebAdminUnauthenticated:
		// Only a shared source needs the acceptance; for a
		// source only a proxy produces the flag does nothing.
		if shared, err := sharedSource("--web-admin-source", c.WebAdminSource); err == nil && shared != "" {
			log.Warn("fabricserver.web.admin_unauthenticated", slog.String("web", c.Web), slog.String("source", c.WebAdminSource),
				slog.String("reason", "--web-admin-unauthenticated: --web-admin-source is "+shared+", so every local process is the pages' admin (pairing codes, erase, the API token)"))
			return
		}
		log.Info("fabricserver.web.admin_unauthenticated_unused", slog.String("source", c.WebAdminSource),
			slog.String("reason", "--web-admin-unauthenticated has no effect: --web-admin-source is an address only another host or container connects from"))
	}
}

// shutdowner is a half of the API: Shutdown sends server_shutdown and
// closes its clients within ctx.
type shutdowner interface{ Shutdown(ctx context.Context) }

// halfShutdownBudget bounds one half's shutdown: server_shutdown
// written, the clients closed, the calls in flight ended (the controller
// half cancels the work its calls detached, so this is the bound of a
// stalled client, not of a commissioning). A variable so a test can shorten
// it.
var halfShutdownBudget = 5 * time.Second

// shutdownHalves shuts the controller half api (nil: none) and the bridge
// halves down at once, each within its own halfShutdownBudget: a half
// that uses all of its time leaves the others theirs, and the teardown
// (teardownBudget) starts at most halfShutdownBudget after the signal —
// well within a supervisor's 10 s default stop timeout, though the
// teardown needs more (docs/operations.md, Stopping).
func shutdownHalves(ctx context.Context, api shutdowner, halves []shutdowner) {
	var wg sync.WaitGroup
	for _, h := range append([]shutdowner{api}, halves...) {
		if h == nil {
			continue
		}
		wg.Go(func() {
			shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), halfShutdownBudget)
			defer cancel()
			h.Shutdown(shutdown)
		})
	}
	wg.Wait()
}

// afterAPIShutdown runs once the API's server is shut down; a variable so a
// test can bind the next instance's socket there. Nothing removes a Unix
// socket's path after it: the listener's close unlinked its own file, and
// the path may already hold the next instance's live socket.
var afterAPIShutdown = func() {}

// bridgeSalt is the PBKDF salt of the bridge node's passcode verifier, a
// constant of the daemon as of any host (go-fabric's
// docs/guides/embed-in-a-daemon.md §2). Since go-fabric v0.25.0 it answers
// no commissioning window any more, but node.Config.Validate still checks
// it — an empty salt fails (node/config.go:481-488, :956-966) — so it
// stays.
var bridgeSalt = []byte("go-fabric-server bridge node")

// checkBridgeLabel refuses a --bridge-label beyond the NodeLabel's 32
// bytes (go-fabric v0.25.0 node/config.go:1066-1068: the advertised name
// the label stands in for), naming the flag and its byte count, before
// anything opens — only with --bridge, as the label is the first node's
// and an unused flag blocks no start. A registry node's label is the
// pages' (64 characters) and is cut instead (bridgeConfig).
func checkBridgeLabel(c Config) error {
	if !c.Bridge || device.ComposeNodeLabel(matterProfile(), c.BridgeLabel, "") == c.BridgeLabel {
		return nil
	}
	return fmt.Errorf("--bridge-label (%s) is %d bytes: the node's NodeLabel holds at most 32 bytes", env("bridge-label"), len(c.BridgeLabel))
}

// checkFabricLabel refuses a --default-fabric-label (trimmed by Run;
// blank is no pin) beyond the fabric label's 32 bytes
// (commissioner.MaxLabelLength: go-fabric refuses a longer one at the
// controller's start), naming the flag, its variable and the byte count —
// only with --controller, as the label is the controller's. A pin is the
// operator's statement, refused rather than cut (as --bridge-label);
// matterjs-server cuts it (docs/protocol.md, Deliberate differences).
func checkFabricLabel(c Config) error {
	if !c.Controller || len(c.DefaultFabricLabel) <= commissioner.MaxLabelLength {
		return nil
	}
	return fmt.Errorf("--default-fabric-label (%s) is %d bytes: the fabric label holds at most %d bytes", env("default-fabric-label"), len(c.DefaultFabricLabel), commissioner.MaxLabelLength)
}

// The BasicInformation names of every device node.
const (
	bridgeVendorName  = "go-fabric-server"
	bridgeProductName = "fabric-server bridge"
)

// nodeStarter is the lifecycle's startFunc: each device node built by
// startBridge with its bridge half bound, the first one on radio; the
// lifecycle starts it (nodeLifecycle.launch).
func nodeStarter(c Config, radio *nodeRadio, seal *sealing, log *slog.Logger) startFunc {
	return func(ctx context.Context, s nodeSpec, primed func()) (liveNode, error) {
		br, n, err := startBridge(ctx, c, s, primed, radio, seal, log)
		if err != nil {
			return liveNode{}, err
		}
		return liveNode{node: n, srv: br}, nil
	}
}

// bridgeConfig is a device node's configuration: its commissioning
// identity from its spec (the --bridge-* flags or its registry entry),
// its store under --storage-path, the daemon's logger, the
// surface policies and the mDNS interfaces every node shares
// (surfacePolicies, interfaceNames), and — the first node only — the
// radio's BLE peripheral and Wi-Fi driver (nodeRadio.apply); the store
// sealed under --seal-key-file's key (nil seal: not sealed).
func bridgeConfig(c Config, s nodeSpec, radio *nodeRadio, seal *sealing, log *slog.Logger) (node.Config, error) {
	// Widths only: node.New validates the values (Config.Validate).
	if s.Passcode > math.MaxUint32 || s.Discriminator > math.MaxUint16 || s.VendorID > math.MaxUint16 || s.ProductID > math.MaxUint16 {
		return node.Config{}, errors.New("--bridge-passcode, --bridge-discriminator, --bridge-vendor-id or --bridge-product-id is wider than its field")
	}
	policies, err := surfacePolicies(c)
	if err != nil {
		return node.Config{}, err
	}
	network := node.Network{Listen: s.Listen, MDNS: node.MDNSResponder{Interfaces: interfaceNames(c.BridgeMDNSInterfaces)}}
	radio.apply(s, &network)
	return node.Config{
		Network: network,
		Commissioning: node.Commissioning{
			Passcode: uint32(s.Passcode), Discriminator: uint16(s.Discriminator), //nolint:gosec // checked above
			PBKDFIterations: 1000, Salt: bridgeSalt,
			WindowOnDemand: !c.BridgeWindowWhileUnpaired,
		},
		// DeviceType: the Aggregator's, stated, so the commissionable
		// record names it before any device is declared — zero would infer
		// it from the first bridged endpoint, RootNode until then (go-fabric
		// v0.25.0 node/config.go:671-680).
		ProductDescription: node.ProductDescription{
			VendorID: datatype.VendorID(s.VendorID), ProductID: uint16(s.ProductID), //nolint:gosec // checked above
			DeviceType: device.AggregatorType(matterProfile()).ID,
		},
		BasicInformation: node.BasicInformation{
			// A registry label holds 64 characters; the node serves it cut
			// to the NodeLabel's 32 bytes on a rune boundary.
			VendorName: bridgeVendorName, ProductName: bridgeProductName, NodeLabel: device.ComposeNodeLabel(matterProfile(), s.Label, ""),
			SerialNumber: s.Serial, SoftwareVersionString: version.Version,
		},
		Store:   node.StorePath{Path: filepath.Join(c.StoragePath, s.Store), Sealer: seal.sealer()},
		Logger:  log,
		Surface: policies,
	}, nil
}

// interfaceNames is --bridge-mdns-interfaces or --primary-interface as a list, each name
// trimmed; nil for none. An empty name stays, so node.Config.Validate or
// checkInterfaces refuses it ("eth0,," is a typo, not every interface).
func interfaceNames(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	var out []string
	for name := range strings.SplitSeq(value, ",") {
		out = append(out, strings.TrimSpace(name))
	}
	return out
}

// checkInterfaces refuses a --primary-interface with an empty or repeated name
// or one the host has no interface for, as controller.New does, but by the
// flag's name and before a store opens. An interface that is down is taken.
func checkInterfaces(c Config) error {
	if !c.Controller {
		return nil
	}
	names := interfaceNames(c.PrimaryInterface)
	for i, name := range names {
		var why string
		switch _, err := net.InterfaceByName(name); {
		case name == "":
			why = "a name is empty"
		case slices.Contains(names[:i], name):
			why = fmt.Sprintf("%q stands twice", name)
		case err != nil:
			why = fmt.Sprintf("the host has no interface %q", name)
		default:
			continue
		}
		return fmt.Errorf("--primary-interface (%s) %q: %s", env("primary-interface"), c.PrimaryInterface, why)
	}
	return nil
}

// startBridge builds one device node with its bridge half's observers and
// binds the half to it, the node not started: the lifecycle starts it
// (nodeLifecycle.launch), and primed is the half's Options.Primed, called
// when the client's first declaration is applied. With
// --seal-key-previous-file its store is resealed first, once per run.
func startBridge(ctx context.Context, c Config, s nodeSpec, primed func(), radio *nodeRadio, seal *sealing, log *slog.Logger) (*bridgeapi.Server, *node.Node, error) {
	if s.Key != fabricui.DefaultNodeKey {
		log = log.With(slog.String("node", s.Key))
	}
	cfg, err := bridgeConfig(c, s, radio, seal, log)
	if err != nil {
		return nil, nil, err
	}
	store, _ := cfg.Store.(node.StorePath) // bridgeConfig builds a StorePath
	storePath := store.Path
	if err := seal.resealNode(ctx, storePath); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", nodeName(s.Key), err)
	}
	br := bridgeapi.New(bridgeapi.Options{
		Version: version.Version, GoFabricVersion: version.GoFabric(), ResultTimeout: c.BridgeResultTimeout,
		Logger: log, Metrics: expvarmetrics.New(bridgeMetricsPrefix(s.Key)),
		// The node's policies: the half builds every declared device under
		// them (node.ErrPolicyMismatch otherwise).
		Surface: cfg.Surface, Node: s.Key, Primed: primed,
		Connections: connObserver(c.reports),
		// The node's reports, the node pages' source, with the server's
		// own kind.
		Reports: func(n *node.Node) protocol.ReportSource { return wireReports{nodeReports(n, c.reports)} },
	})
	// The node pages' event stream observes the node itself (go-fabric-ui
	// v0.1.2: the handler's Node.Observe), so only the half's observers go
	// into the config.
	cfg.Observers = br.Observers()
	n, err := node.New(ctx, cfg)
	if err := seal.explain(err); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", nodeName(s.Key), err)
	}
	seal.storeOpened(storePath)
	c.reports.addSections(n)
	if err := br.Start(ctx, n); err != nil {
		_ = n.Stop(context.WithoutCancel(ctx))
		return nil, nil, err
	}
	return br, n, nil
}

// nodeName names a device node in a start error: "bridge node" for the
// default node, as before several nodes, "bridge node <key>" for another.
func nodeName(key string) string {
	if key == fabricui.DefaultNodeKey {
		return "bridge node"
	}
	return "bridge node " + key
}

// bridgeMetricsPrefix is a bridge half's expvar prefix: the default
// node's as before several nodes, another's under its key (expvar names
// are process-wide; one prefix would merge their counters).
func bridgeMetricsPrefix(key string) string {
	if key == fabricui.DefaultNodeKey {
		return "fabricserver.bridge."
	}
	return "fabricserver.bridge." + key + "."
}

// controllerMetricsPrefix is the controller's expvar prefix on
// GET /metrics: go-fabric's controller metric names (contract.MetricNames)
// under it, apart from the controller half's own fabricserver. ones.
const controllerMetricsPrefix = "fabricserver.controller."

// controllerFlags gives the controller what c's flags say of its interfaces
// (--primary-interface), of the Thread border routers (threadDiagnostics) and of
// the time the nodes get (timeConfig).
func controllerFlags(cfg *controller.Config, c Config, log *slog.Logger) (err error) {
	cfg.Interfaces = interfaceNames(c.PrimaryInterface)
	cfg.ThreadDiagnostics = threadDiagnostics(c, log)
	cfg.Time, err = timeConfig(c, log)
	return err
}

// controllerTelemetry gives the controller its diagnostic trace's
// capacity (--controller-diagnostics-capacity; the pages' Diagnostics tab
// reads the trace) and its metrics (GET /metrics, under
// controllerMetricsPrefix).
func controllerTelemetry(cfg *controller.Config, c Config) {
	cfg.Diagnostics = diag.Diagnostics{Capacity: c.ControllerDiagnosticsCapacity}
	cfg.Metrics = expvarmetrics.New(controllerMetricsPrefix)
}

// warnPublicPasscode warns when the default node's passcode is the public test
// passcode.
func warnPublicPasscode(c Config, log *slog.Logger) {
	if c.BridgePasscode == publicTestPasscode {
		log.Warn("fabricserver.bridge.public_passcode", slog.String("reason", "--bridge-passcode is the public test passcode: anyone who reaches the node while it has no fabric can commission it"))
	}
}

// probeClient carries the token to --health-check's URL and nowhere else: no
// redirect is followed, and no proxy of the environment is asked.
var probeClient = &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, CheckRedirect: noRedirect}

// probe is --health-check: GET url (with the token) and want 200.
func probe(ctx context.Context, url, token string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := probeClient.Do(req)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health: %s", resp.Status)
	}
	return nil
}

// checkBridgeConfig is the start check of the default node's configuration
// (the --bridge-* flags): --node-limit, the field widths, the surface
// policies and go-fabric's node.Config.Validate, so a typo refuses the
// start before anything opens. The radio is the node's own
// start's to open (checkNodeRadio checks its flags).
func checkBridgeConfig(c Config, log *slog.Logger) error {
	if c.NodeLimit < 0 {
		return fmt.Errorf("--node-limit %d is negative", c.NodeLimit)
	}
	if c.BridgePasscode == 0 {
		// A sealed bridge-credentials.json opens after the key (Run): the
		// rest of the configuration is checked with a stand-in drawn as
		// the kept one was; the node's start checks the kept one.
		creds, err := node.NewCommissioningCredentials()
		if err != nil {
			return err
		}
		c.BridgePasscode = uint(creds.Passcode)
	}
	cfg, err := bridgeConfig(c, primaryNode(c), nil, nil, log)
	if err != nil {
		return err
	}
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("%s: %w", nodeName(fabricui.DefaultNodeKey), err)
	}
	return nil
}

// trustMode is --trust, checked whether or not --controller is given:
// production or development; --enable-test-net-dcl makes
// a valid --trust development.
func trustMode(c Config) (attestation.TrustMode, error) {
	mode, err := attestation.ParseTrustMode(c.Trust)
	if err != nil || mode == attestation.None {
		return mode, fmt.Errorf("--trust %q, want production or development", c.Trust)
	}
	if c.EnableTestNetDCL {
		mode = attestation.Development
	}
	return mode, nil
}

// buildTrust is controller.Trust; a variable so a test can stand in a
// snapshot that does not load.
var buildTrust = controller.Trust

// trustStore is the attestation roots of --trust and --enable-test-net-dcl
// through go-fabric's one-call trust store (controller.Trust, go-fabric
// v0.33.0, thingfabric/go-fabric#667): production the embedded DCL
// snapshot, development the snapshot and the CSA test PAAs. A snapshot
// entry that does not load refuses the start in both modes:
// the partial store controller.Trust returns beside the
// error is not a trust anchor set. The operator's revocation sets and
// certificates are in it before the controller exists, so no commissioning
// runs without them.
func trustStore(ctx context.Context, c Config, log *slog.Logger) (*controller.TrustStore, error) {
	mode, err := trustMode(c)
	if err != nil {
		return nil, err
	}
	store, err := buildTrust(mode, controller.TrustOptions{Logger: log})
	if err != nil {
		return nil, fmt.Errorf("the trust store: %w", err)
	}
	if err := loadRevocationSets(ctx, c.RevocationSetsDir, store, log); err != nil {
		return nil, err
	}
	if err := loadCertificates(ctx, c.CertificatesDir, mode, store, log); err != nil {
		return nil, err
	}
	return store, nil
}

// newCentral opens a BlueZ central; a variable so a test can stand in
// for the system bus (no BLE in CI). The interface result keeps a failed
// open nil, never a nil *bluez.Central in a non-nil interface.
var newCentral = func(ctx context.Context, adapter string) (ble.Central, error) {
	c, err := bluez.NewCentral(ctx, adapter)
	if err != nil {
		return nil, err
	}
	return c, nil
}

// The central is closed through io.Closer at the stop (Run's
// closeCentral): a compile-time check, so a changed Close signature fails
// the build instead of silently skipping the close.
var _ io.Closer = (*bluez.Central)(nil)

// newProxyCentral opens the central over ESPHome Bluetooth proxies; a
// variable so a test can stand in for the proxies' sockets.
var newProxyCentral = func(ctx context.Context, proxies []esphome.Proxy, opts esphome.Options) (ble.Central, error) {
	c, err := esphome.NewCentral(ctx, proxies, opts)
	if err != nil {
		return nil, err
	}
	return c, nil
}

// proxyList is --bluetooth-proxy: each use appends one proxy, parsed by
// esphome.ParseProxy (host[:port][,key]).
type proxyList []esphome.Proxy

// String names the proxies by address only: never a key.
func (l *proxyList) String() string {
	if l == nil {
		return ""
	}
	return strings.Join(proxyAddrs(*l), " ")
}

func (l *proxyList) Set(spec string) error {
	p, err := esphome.ParseProxy(spec)
	if err != nil {
		return err
	}
	*l = append(*l, p)
	return nil
}

func proxyAddrs(proxies []esphome.Proxy) []string {
	addrs := make([]string, len(proxies))
	for i, p := range proxies {
		addrs[i] = p.Addr
	}
	return addrs
}

// bleCentral is the BLE central commission_with_code commissions over:
// the ESPHome proxies' of --bluetooth-proxy, the BlueZ adapter's of
// --bluetooth-adapter, or nil without either; both is a start-up error
// (one BLE backend; matterjs-server warns and takes --ble-proxy,
// packages/matter-server/src/MatterServer.ts:85-90 at 8e5c5ea4, where the
// proxy is a different mechanism).
func bleCentral(ctx context.Context, c Config, log *slog.Logger) (ble.Central, error) {
	if len(c.BluetoothProxies) > 0 {
		if c.BluetoothAdapter != "" {
			return nil, errors.New("--bluetooth-adapter and --bluetooth-proxy: one BLE backend, not both")
		}
		log.Info("fabricserver.ble_proxies", slog.Any("proxies", proxyAddrs(c.BluetoothProxies)))
		central, err := newProxyCentral(ctx, c.BluetoothProxies, esphome.Options{Logger: log})
		if err != nil {
			return nil, fmt.Errorf("--bluetooth-proxy: %w", err)
		}
		return central, nil
	}
	return adapterCentral(ctx, c.BluetoothAdapter)
}

// adapterCentral is the BlueZ central of --bluetooth-adapter
// (thingfabric.dev/go-fabric/ble/bluez); nil without the flag. The flag
// takes matterjs-server's HCI id ("0" is hci0); an adapter name (hci1) is
// passed as it is. Opening fails without system-bus rights to org.bluez or
// on a platform without BlueZ.
func adapterCentral(ctx context.Context, adapter string) (ble.Central, error) {
	if adapter == "" {
		return nil, nil //nolint:nilnil // no adapter is no central and no error
	}
	central, err := newCentral(ctx, adapterName(adapter))
	if err != nil {
		return nil, fmt.Errorf("--bluetooth-adapter %s: %w", adapter, err)
	}
	return central, nil
}

// controllerOptions are the controller half's options; BLE is the central
// of --bluetooth-proxy or --bluetooth-adapter, which commission_with_code
// commissions over.
func controllerOptions(c Config, log *slog.Logger, lvl *slog.LevelVar, central ble.Central, seal *sealing, ledger *dcl.Client) controllerapi.Options {
	o := controllerapi.Options{
		Vendors: controllerapi.DCLVendors(ledger),
		Sealer:  seal.sealer(), PreviousSealer: seal.previousSealer(),
		Version: version.Version, GoFabricVersion: version.GoFabric(), MatterVersion: matterVersion, StoragePath: c.StoragePath,
		DisableAutoSubscription: c.DisableAutoSubscription, DefaultFabricLabel: c.DefaultFabricLabel,
		Logger: log, LogLevel: lvl, Metrics: expvarmetrics.New("fabricserver."), BLE: central,
		MaxConnections: c.MaxConnections, RegulatoryCountryCode: c.CountryCode,
	}
	if l, ok := regulatoryLocations[c.RegulatoryLocation]; ok {
		o.RegulatoryLocation = &l
	}
	return o
}

// regulatoryLocations are the values of --regulatory-location.
var regulatoryLocations = map[string]controller.RegulatoryLocation{
	"indoor": node.RegulatoryIndoor, "outdoor": node.RegulatoryOutdoor, "indoor-outdoor": node.RegulatoryIndoorOutdoor,
}

// checkRegulatory refuses a --regulatory-location outside
// regulatoryLocations and a --country-code that is not two letters A-Z, before
// anything opens; go-fabric sends a country code as it is given. Empty is
// the default.
func checkRegulatory(c Config) error {
	if _, ok := regulatoryLocations[c.RegulatoryLocation]; !ok && c.RegulatoryLocation != "" {
		return fmt.Errorf("--regulatory-location (%s) %q, want indoor, outdoor or indoor-outdoor", env("regulatory-location"), c.RegulatoryLocation)
	}
	upper := func(b byte) bool { return 'A' <= b && b <= 'Z' }
	if cc := c.CountryCode; cc != "" && (len(cc) != 2 || !upper(cc[0]) || !upper(cc[1])) {
		return fmt.Errorf("--country-code (%s) %q, want two letters A-Z (DE), or XX for no country", env("country-code"), cc)
	}
	return nil
}
