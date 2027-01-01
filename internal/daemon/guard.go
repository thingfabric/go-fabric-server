// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-fabric-server/internal/sealfile"
	"thingfabric.dev/go-fabric-server/internal/version"
	"thingfabric.dev/go-fabric-server/protocol"
)

// The start rules of the daemon's exposure: the API credential, the Host
// check of a tokenless listener, the pages' admin modes, the storage
// directory, the bridge node's passcode and the HTTP servers' timeouts.

// tokenSize is the bytes of a token --token-file creates; written as hex,
// so it travels unescaped in a ?token= query.
const tokenSize = 32

// apiToken is the API listener's token: --token or the content of
// --token-file, white space trimmed from either. With
// create, a missing token file is created with a new random token, mode
// 0600 (created reports it); a probe (--health-check) only reads. A token
// file readable by group or others, an empty token, one shorter than
// protocol.MinTokenLength, or both flags are refused; a blank file (blank) is
// drawn again with create.
func apiToken(c Config, create bool, log *slog.Logger) (token string, created bool, err error) {
	if c.TokenFile == "" {
		if c.Token == "" {
			return "", false, nil
		}
		token = strings.TrimSpace(c.Token)
		if token == "" {
			return "", false, errors.New("--token is white space only")
		}
		if err := protocol.CheckToken(token); err != nil {
			return "", false, fmt.Errorf("--token: %w", err)
		}
		return token, false, nil
	}
	if c.Token != "" {
		return "", false, errors.New("--token and --token-file: one credential, not both")
	}
	b, fi, err := readSecretFile(c.TokenFile)
	if err == nil && create && blank(b) {
		// Nobody holds a token of a blank file: no client was told one.
		switch removed, rerr := removeBlank(c.TokenFile); {
		case rerr != nil:
			return "", false, fmt.Errorf("--token-file: %w", rerr)
		case removed:
			log.Warn("fabricserver.token.blank", slog.String("file", c.TokenFile),
				slog.String("reason", "the token file has no content, as a power cut during its creation leaves it: a new token is drawn"))
			err = fs.ErrNotExist
		}
	}
	if errors.Is(err, fs.ErrNotExist) && create {
		raw := make([]byte, tokenSize)
		if _, err := rand.Read(raw); err != nil {
			return "", false, err
		}
		token = hex.EncodeToString(raw)
		err = createSecret(c.TokenFile, []byte(token+"\n"))
		if err == nil {
			return token, true, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", false, fmt.Errorf("--token-file: %w", err)
		}
		// Another start created it since the read: use that one.
		b, fi, err = readSecretFile(c.TokenFile)
	}
	if err != nil {
		return "", false, fmt.Errorf("--token-file: %w", err)
	}
	warnForeignOwner(c.TokenFile, fi, "fabricserver.token.foreign_owner", log)
	token = string(bytes.TrimSpace(b))
	if token == "" || blank(b) {
		return "", false, fmt.Errorf("--token-file: %s is empty", c.TokenFile)
	}
	if err := protocol.CheckToken(token); err != nil {
		return "", false, fmt.Errorf("--token-file %s: %w", c.TokenFile, err)
	}
	return token, false, nil
}

// createSecret is createSecretFile; a variable so a test can create the
// file first, as a concurrent start would.
var createSecret = createSecretFile

// createSecretFile writes b to path, which must not exist, mode 0600: a
// temporary file beside it, synced, linked to path, and the directory synced.
// A power cut leaves no file or the whole one. A file system without hard
// links gets the file under its name at once, where a cut can leave it blank
// (blank).
func createSecretFile(path string, b []byte) error {
	dir := filepath.Dir(path)
	tmp, err := writeTemp(dir, filepath.Base(path), b)
	if err != nil {
		return err
	}
	err = linkSecret(tmp, path)
	_ = os.Remove(tmp)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return err
		}
		if err := writeExclusive(path, b); err != nil {
			return err
		}
	}
	return syncDir(dir)
}

// linkSecret is os.Link; a variable so a test can stand in a file system
// without hard links.
var linkSecret = os.Link

// writeExclusive writes b to path, which must not exist, mode 0600, synced.
func writeExclusive(path string, b []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // G304: the operator names the file
	if err != nil {
		return err
	}
	return writeSynced(f, b)
}

// writeSynced writes b to f, syncs and closes it; a file that did not take it
// whole is removed.
func writeSynced(f *os.File, b []byte) error {
	_, err := f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}

// writeTemp writes b to a new temporary file for name in dir (os.CreateTemp:
// mode 0600, never an existing file or a symlink), synced, and returns its
// path.
func writeTemp(dir, name string, b []byte) (string, error) {
	f, err := os.CreateTemp(dir, name+".tmp-*")
	if err != nil {
		return "", err
	}
	return f.Name(), writeSynced(f, b)
}

// blank reports whether a secret file's content is nothing anybody wrote: no
// byte, or zeros only, what a power cut leaves of a file whose content had not
// reached the disk.
func blank(b []byte) bool { return len(bytes.Trim(b, "\x00")) == 0 }

// removeBlank removes the blank secret file at path so that a new one can be
// created; a link or anything else that is no plain file stays, and false is
// returned.
func removeBlank(path string) (bool, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return false, err
	}
	if !fi.Mode().IsRegular() {
		return false, nil
	}
	return true, os.Remove(path)
}

// checkBridgeListen refuses --bridge on a TCP listener without a token:
// /bridge hands its client every node's pairing codes and
// the devices' writes, so it is never served to an unauthenticated peer
// over TCP. A Unix socket is the file system's to guard.
func checkBridgeListen(c Config, l protocol.Listen) error {
	if c.Bridge && c.Token == "" && l.Network == "tcp" {
		return fmt.Errorf("--bridge on the TCP listener %s needs --token or --token-file (or a Unix socket, --listen unix:/path)", l)
	}
	return nil
}

// checkWebAdmin is the pages' admin rule:
// one admin mode, not both. With an API token (--token, --token-file) the
// token mode (--web-admin) asks for it (fabricui.Options.AdminSecret,
// go-fabric-ui 0.18.0): the pages have the API's credential and need no
// acceptance, on loopback or beyond it, as the API itself on a TCP
// listener with the token. Without a token the token mode has no
// credential of its own — its drawn token is in the pages' open answer —
// so it needs --web-admin-unauthenticated on every --web: on loopback
// every local process (not trusted) would be the pages' admin,
// beyond it every network client. The same rule as --bridge on a
// tokenless TCP listener: the pages hand out the same
// pairing codes.
//
// A source address is a credential only where the proxy alone produces
// it: a --web-admin-source that every local process shares
// (loopback, unspecified, an address of this host) needs the same
// acceptance; a --web-proxy-source of that kind is refused outright, as a
// browser on the host connects from it under any name a rebinding gives.
func checkWebAdmin(c Config) error {
	if c.WebAdmin && c.WebAdminSource != "" {
		return errors.New("--web-admin and --web-admin-source: one admin mode, not both (the token mode, or the admitted proxy)")
	}
	if c.WebAdminHomeAssistant && c.WebAdminSource == "" {
		return errors.New("--web-admin-homeassistant needs --web-admin-source, the Ingress proxy's address (172.30.32.2)")
	}
	if c.WebAdminUnauthenticated && !c.WebAdmin && c.WebAdminSource == "" {
		return errors.New("--web-admin-unauthenticated needs --web-admin or --web-admin-source")
	}
	if c.WebProxySource != "" {
		shared, err := sharedSource("--web-proxy-source", c.WebProxySource)
		if err != nil {
			return err
		}
		if shared != "" {
			return fmt.Errorf("--web-proxy-source %s is %s: every browser on this host connects from it, so a page of any site whose name is rebound to this host would pass the pages' host check; name a proxy on another address (an Ingress proxy's own, 172.30.32.2 in a Home Assistant add-on)", c.WebProxySource, shared)
		}
	}
	if c.WebAdminSource != "" {
		shared, err := sharedSource("--web-admin-source", c.WebAdminSource)
		if err != nil {
			return err
		}
		if shared != "" && !c.WebAdminUnauthenticated {
			return fmt.Errorf("--web-admin-source %s is %s: every local process connects from it and would be the pages' admin (pairing codes, erase, the API token); put the authenticating proxy on another address (another host or a container), or accept it with --web-admin-unauthenticated", c.WebAdminSource, shared)
		}
		return nil
	}
	if c.Web == "" || !c.WebAdmin || c.WebAdminUnauthenticated || c.Token != "" || c.TokenFile != "" {
		return nil
	}
	who := "every client that reaches the pages (plain HTTP)"
	if (protocol.Listen{Network: "tcp", Address: c.Web}).Loopback() {
		who = "every local process"
	}
	return fmt.Errorf("--web-admin on --web %s without a credential: %s would be their admin (pairing codes, erase, the controller's admin routes); set an API token (--token-file or --token), which the pages then ask for, use --web-admin-source with an authenticating proxy on another address (not loopback, not this host's), or accept it with --web-admin-unauthenticated", c.Web, who)
}

// checkAdminSecret refuses, at start, an API token the pages cannot take
// as their admin secret (go-fabric-ui's rule for Options.AdminSecret:
// visible ASCII, 0x21 to 0x7e, since a header carries it; its length is
// protocol.CheckToken's). It applies where the pages use it: --web with
// --web-admin. The token is in no message.
func checkAdminSecret(c Config) error {
	if c.Web == "" || !c.WebAdmin || c.Token == "" {
		return nil
	}
	for i := range len(c.Token) {
		if b := c.Token[i]; b < 0x21 || b > 0x7e {
			return fmt.Errorf("--web-admin: the API token has a byte outside visible ASCII at offset %d; the pages take it as their admin secret in a header, which cannot carry it: use a token of visible ASCII (the one --token-file creates is hex)", i)
		}
	}
	return nil
}

// sharedSource parses the source address of flag and says why every
// local process shares it — "a loopback address", "the unspecified
// address", "an address of this host" — or "" when only another host or
// container can connect from it.
func sharedSource(flag, value string) (string, error) {
	a, err := netip.ParseAddr(value)
	if err != nil {
		return "", fmt.Errorf("%s %q: %w", flag, value, err)
	}
	a = a.Unmap().WithZone("")
	switch {
	case a.IsLoopback():
		return "a loopback address", nil
	case a.IsUnspecified():
		return "the unspecified address", nil
	}
	own, err := hostAddrs()
	if err != nil {
		return "", fmt.Errorf("%s: listing this host's addresses: %w", flag, err)
	}
	if slices.Contains(own, a) {
		return "an address of this host", nil
	}
	return "", nil
}

// hostAddrs is the addresses of this host's interfaces, unmapped and
// without zones; a variable so a test can name them.
var hostAddrs = func() ([]netip.Addr, error) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	out := make([]netip.Addr, 0, len(addrs))
	for _, a := range addrs {
		var ip net.IP
		switch v := a.(type) {
		case *net.IPNet:
			ip = v.IP
		case *net.IPAddr:
			ip = v.IP
		}
		if x, ok := netip.AddrFromSlice(ip); ok {
			out = append(out, x.Unmap().WithZone(""))
		}
	}
	return out, nil
}

// apiHandler is the API listener's handler: the routes behind the token
// and, on a tokenless TCP listener, behind the Host check
// (protocol.AllowHosts, loopback names and IP literals and
// --listen-allowed-hosts), which runs first, on every route.
func apiHandler(c Config, l protocol.Listen, s *apiSurface, log *slog.Logger) (http.Handler, error) {
	h := muxRoutes(s, c.Token, version.Version, log)
	if c.Token != "" || l.Network != "tcp" {
		return h, nil
	}
	guarded, err := protocol.AllowHosts(hostList(c.ListenAllowedHosts), h)
	if err != nil {
		return nil, fmt.Errorf("--listen-allowed-hosts: %w", err)
	}
	return guarded, nil
}

// bridgeCredentialsFile keeps the default node's drawn passcode beside
// the stores, as nodes.json keeps the registry nodes'.
const bridgeCredentialsFile = "bridge-credentials.json" //nolint:gosec // G101: a file name, not a credential

type bridgeCredentials struct {
	Passcode uint32 `json:"passcode"`
}

// bridgePasscode is the default node's passcode: --bridge-passcode when
// given, else the one kept in bridgeCredentialsFile, else one drawn with
// go-fabric's node.NewCommissioningCredentials (drawn reports it). A drawn
// passcode is held in memory, not written here: Run writes it
// (writeBridgeCredentials) once, after the default node's store opened —
// sealed under the key when one is set, in clear only without one — so a
// start that fails before leaves no passcode behind, and none in clear
// under a key. A kept passcode is not drawn again when the
// node refuses it (node.Config.Validate names it at the start): the
// node's pairing codes would change silently.
//
// The file is sealed with keys as server.json and nodes.json are
// (internal/sealfile): a kept file in clear, or under the
// previous key, opens and
// reports reseal — Run writes it again under the current key
// (sealBridgeCredentials) once the default node's store opened under it.
// A sealed file without the key, or under another, is refused.
func bridgePasscode(c Config, keys sealfile.Keys) (passcode uint, drawn, reseal bool, err error) {
	if c.BridgePasscode != 0 {
		return c.BridgePasscode, false, false, nil
	}
	path := filepath.Join(c.StoragePath, bridgeCredentialsFile)
	b, _, err := readSecretFile(path)
	if err == nil {
		if b, reseal, err = sealfile.Open(path, b, keys); err != nil {
			return 0, false, false, fmt.Errorf("the bridge node's passcode: %w", err)
		}
		var kept bridgeCredentials
		if err := json.Unmarshal(b, &kept); err != nil {
			return 0, false, false, fmt.Errorf("%s: %w", path, err)
		}
		if kept.Passcode == 0 {
			return 0, false, false, fmt.Errorf("%s: no passcode", path)
		}
		return uint(kept.Passcode), false, reseal, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return 0, false, false, err
	}
	creds, err := node.NewCommissioningCredentials()
	if err != nil {
		return 0, false, false, err
	}
	return uint(creds.Passcode), true, false, nil
}

// bridgeCredentialsSealed reports whether bridge-credentials.json is
// sealed (its passcode needs the key) for a node without
// --bridge-passcode.
func bridgeCredentialsSealed(c Config) bool {
	if c.BridgePasscode != 0 {
		return false
	}
	b, _, err := readSecretFile(filepath.Join(c.StoragePath, bridgeCredentialsFile))
	return err == nil && sealfile.IsSealed(b)
}

// writeBridgeCredentials writes bridgeCredentialsFile under dir, sealed
// under keys.Current when set.
func writeBridgeCredentials(dir string, passcode uint, keys sealfile.Keys) error {
	out, err := json.Marshal(bridgeCredentials{Passcode: uint32(passcode)}) //nolint:gosec // a passcode node.Config.Validate bounds
	if err != nil {
		return err
	}
	path := filepath.Join(dir, bridgeCredentialsFile)
	if out, err = sealfile.Seal(path, out, keys.Current); err != nil {
		return fmt.Errorf("the bridge node's passcode: %w", err)
	}
	if err := writeFileAtomic(dir, bridgeCredentialsFile, out); err != nil {
		return fmt.Errorf("the bridge node's passcode: %w", err)
	}
	return nil
}

// prepareStorage makes the storage directory private: a new one is
// created 0700; an existing one of the daemon's user is tightened to
// 0700; one of another user is refused when group or others may write it
// and otherwise kept with a warning.
func prepareStorage(dir string, log *slog.Logger) error {
	fi, err := os.Stat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("--storage-path: %w", err)
		}
		if err := os.Chmod(dir, 0o700); err != nil { //nolint:gosec // G302: a directory, owner-only with its search bit
			return fmt.Errorf("--storage-path: %w", err)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("--storage-path: %w", err)
	}
	if !fi.IsDir() {
		return fmt.Errorf("--storage-path %s is not a directory", dir)
	}
	if runtime.GOOS == "windows" {
		return nil
	}
	perm := fi.Mode().Perm()
	if uid, ok := fileOwner(fi); ok && uid != os.Getuid() {
		if perm&0o022 != 0 {
			return fmt.Errorf("--storage-path %s belongs to another user and group or others may write it (mode %v)", dir, perm)
		}
		log.Warn("fabricserver.storage.foreign_owner", slog.String("path", dir), slog.Int("owner", uid), slog.String("mode", perm.String()))
		return nil
	}
	if perm&0o077 != 0 {
		if err := os.Chmod(dir, 0o700); err != nil { //nolint:gosec // G302: a directory, owner-only with its search bit
			return fmt.Errorf("--storage-path: %w", err)
		}
		log.Info("fabricserver.storage.tightened", slog.String("path", dir), slog.String("was", perm.String()), slog.String("now", "drwx------"))
	}
	return nil
}

// writeFileAtomic replaces dir/name with b: a temporary file in dir
// (writeTemp), renamed over name, and the directory synced, so a crash leaves
// the old content or the new one.
func writeFileAtomic(dir, name string, b []byte) error {
	tmp, err := writeTemp(dir, name, b)
	if err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(dir, name)); err != nil { //nolint:gosec // G703: a temporary file of the operator's directory
		_ = os.Remove(tmp) //nolint:gosec // G703: as above
		return err
	}
	return syncDir(dir)
}

// syncDir makes a rename or create in dir durable; Windows cannot open a
// directory for it.
func syncDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(dir) //nolint:gosec // G304: the storage directory
	if err != nil {
		return err
	}
	if err := d.Sync(); err != nil {
		_ = d.Close()
		return err
	}
	return d.Close()
}

// checkSealKeyPlace refuses a --seal-key-file inside --storage-path:
// the key would sit in the same backup as the stores it seals.
func checkSealKeyPlace(c Config) error {
	if c.SealKeyFile == "" {
		return nil
	}
	inside, err := within(c.StoragePath, c.SealKeyFile)
	if err != nil {
		return fmt.Errorf("--seal-key-file: %w", err)
	}
	if inside {
		return fmt.Errorf("--seal-key-file %s is inside --storage-path %s: the key would be in the same backup as the stores it seals; keep it elsewhere", c.SealKeyFile, c.StoragePath)
	}
	return nil
}

// within reports whether path lies under dir, both made absolute and with
// the symlinks of their existing parts resolved.
func within(dir, path string) (bool, error) {
	d, err := resolved(dir)
	if err != nil {
		return false, err
	}
	p, err := resolved(path)
	if err != nil {
		return false, err
	}
	rel, err := filepath.Rel(d, p)
	if err != nil {
		return false, nil //nolint:nilerr // another volume: not inside
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)), nil
}

// resolved is path absolute, the symlinks of its longest existing prefix
// resolved.
func resolved(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	rest := ""
	for p := abs; ; p = filepath.Dir(p) {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Join(r, rest), nil
		}
		if filepath.Dir(p) == p {
			return abs, nil
		}
		rest = filepath.Join(filepath.Base(p), rest)
	}
}

// warnTrust logs what --trust development and --enable-test-net-dcl
// admit: roots whose keys are public, so attestation no longer
// tells a counterfeit device apart; and that the test DCL wins over
// --trust production.
func warnTrust(c Config, log *slog.Logger) {
	if !c.EnableTestNetDCL && c.Trust != "development" {
		return
	}
	reason := "--trust development: the CSA test roots are trusted, whose keys are public; attestation then admits devices with test certificates and no longer tells a counterfeit apart"
	if c.EnableTestNetDCL {
		reason = "--enable-test-net-dcl: the CSA test roots are trusted, whose keys are public; attestation then admits devices with test certificates and no longer tells a counterfeit apart"
		if c.Trust != "development" {
			reason += " (--enable-test-net-dcl wins over --trust " + c.Trust + ")"
		}
	}
	log.Warn("fabricserver.trust.development", slog.String("reason", reason))
}

// timeouts are the HTTP servers' timeouts; a variable so a
// test can shorten them.
type timeouts struct{ header, read, idle time.Duration }

var serverTimeouts = timeouts{header: 10 * time.Second, read: 30 * time.Second, idle: 120 * time.Second}

// newHTTPServer is the API's and the pages' server: a request (headers
// and body) must arrive within the read timeout, and a keep-alive
// connection idle for the idle timeout is closed. A WebSocket upgrade
// hijacks the connection, which clears its deadlines (net/http's
// hijackLocked), so /ws and /bridge are not cut. No WriteTimeout, as the
// pages' event streams write for as long as they are open: the listener
// (limitConns) bounds each write instead, and the number of connections.
func newHTTPServer(h http.Handler) *http.Server {
	return &http.Server{
		Handler: h, ReadHeaderTimeout: serverTimeouts.header,
		ReadTimeout: serverTimeouts.read, IdleTimeout: serverTimeouts.idle,
		MaxHeaderBytes: maxHeaderBytes, ConnState: connState,
	}
}

// DefaultIssueURL is where the pages file an issue about a diagnostic
// report unless --issue-url says otherwise: this project's bug form, the
// issue text in its report field. The shared issue guard closes an issue
// whose body matches no form; the form's report field, carrying the
// report's schema marker, stands in for the raw log and report uploads.
const DefaultIssueURL = "https://github.com/thingfabric/go-fabric-server/issues/new?template=bug_report.yml&title={title}&report={body}"

// legacyDefaultIssueURL is the default before the issue went through the
// form: a free body the issue guard closes. Home Assistant keeps an
// add-on's stored options, so an install carries it on in issue_url;
// checkIssueURL maps it onto DefaultIssueURL.
const legacyDefaultIssueURL = "https://github.com/thingfabric/go-fabric-server/issues/new?title={title}&body={body}"

// IssueURLOff is the --issue-url that offers no issue link, only the
// copy of the issue text.
const IssueURLOff = "off"

// checkIssueURL is --issue-url as go-fabric-ui's Options.IssueURL takes
// it, by the test of go-ha2fabric's validIssueURL (internal/config/config.go,
// 260a4b1): an http or https URL with a host and no credentials, the shape the
// pages open in a new tab; "off" or blank is "" (no link). A refused
// value is not echoed: one refused for its credentials would print them,
// so the error names its redacted form.
func checkIssueURL(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" || v == IssueURLOff {
		return "", nil
	}
	if v == legacyDefaultIssueURL {
		return DefaultIssueURL, nil
	}
	u, err := url.Parse(v)
	if err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil {
		return v, nil
	}
	got := "a value that is not a URL"
	if err == nil {
		got = strconv.Quote(u.Redacted())
	}
	return "", fmt.Errorf("--issue-url must be an http or https URL with a host and no credentials, or %s, got %s", IssueURLOff, got)
}
