// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/attestation"
	"thingfabric.dev/go-fabric/node"
	secattestation "thingfabric.dev/go-fabric/secure/attestation"

	"thingfabric.dev/go-fabric-server/protocol"
)

// writeFiles writes files, content by name, into a new directory.
func writeFiles(t *testing.T, files map[string][]byte) string {
	t.Helper()
	dir := t.TempDir()
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// revocationSet is a set that lists the certificate der.
func revocationSet(t *testing.T, der []byte) []byte {
	t.Helper()
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Appendf(nil, `[{"issuer_subject_key_id": "%x", "revoked_serial_numbers": ["%X"]}]`, cert.AuthorityKeyId, cert.SerialNumber.Bytes())
}

// revoked reports whether store says the certificate der is revoked.
func revoked(t *testing.T, store *controller.TrustStore, der []byte) bool {
	t.Helper()
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	is, err := store.IsRevoked(t.Context(), cert.AuthorityKeyId, cert.SerialNumber.Bytes(), cert.RawIssuer)
	if err != nil {
		t.Fatal(err)
	}
	return is
}

func testChain(t *testing.T) *node.AttestationChain {
	t.Helper()
	chain, err := secattestation.BuildTestChain(0xFFF1, 0x8001)
	if err != nil {
		t.Fatal(err)
	}
	return chain
}

// pemOf is ders as CERTIFICATE blocks.
func pemOf(ders ...[]byte) []byte {
	var out bytes.Buffer
	for _, der := range ders {
		_ = pem.Encode(&out, &pem.Block{Type: "CERTIFICATE", Bytes: der}) // a Buffer takes every write
	}
	return out.Bytes()
}

// otherKey is the certificate der under another key: the same names and key
// identifier, which a trust store with the first one refuses.
func otherKey(t *testing.T, der []byte) []byte {
	t.Helper()
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert.PublicKey = &key.PublicKey
	out, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// newRoot is a self-signed PAA certificate with a key of its own, the CSA
// test PAA's in everything else but the key identifier.
func newRoot(t *testing.T, skid byte) []byte {
	t.Helper()
	cert, err := x509.ParseCertificate(secattestation.TestPAANoVIDCert)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert.SubjectKeyId = bytes.Repeat([]byte{skid}, 20)
	cert.AuthorityKeyId = cert.SubjectKeyId
	cert.PublicKey = &key.PublicKey
	out, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// root is what store has for the key identifier of the certificate der.
func root(t *testing.T, store *controller.TrustStore, der []byte) (attestation.PAA, bool) {
	t.Helper()
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return store.PAA(t.Context(), cert.SubjectKeyId)
}

func TestTrustDirFlags(t *testing.T) {
	t.Setenv("FABRIC_SERVER_CERTIFICATES_DIR", "from-env")
	c, err := ParseFlags([]string{"--revocation-sets-dir", "sets"}, io.Discard)
	if err != nil || c.RevocationSetsDir != "sets" || c.CertificatesDir != "from-env" {
		t.Fatalf("%q %q %v", c.RevocationSetsDir, c.CertificatesDir, err)
	}
}

// TestRevocationSets: every *.json of the directory is in force, whatever
// the case of its name; a file that is no set is logged with its name and
// leaves the others in force; the files stay.
func TestRevocationSets(t *testing.T) {
	first, second, other := testChain(t), testChain(t), testChain(t)
	files := map[string][]byte{
		"a.json":     revocationSet(t, first.DAC),
		"b.json":     []byte(`[{"issuer_subject_key_id": "xyz"}]`),
		"c.JSON":     revocationSet(t, second.PAI),
		"other.txt":  revocationSet(t, other.DAC),
		".hid.json~": []byte("x"),
	}
	dir := writeFiles(t, files)
	if err := os.Mkdir(filepath.Join(dir, "dir.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	store, err := trustStore(t.Context(), Config{Trust: "production", RevocationSetsDir: dir}, slog.New(slog.NewTextHandler(&out, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if !revoked(t, store, first.DAC) || !revoked(t, store, second.PAI) {
		t.Errorf("a listed certificate is not revoked: %v %v", revoked(t, store, first.DAC), revoked(t, store, second.PAI))
	}
	if revoked(t, store, first.PAI) || revoked(t, store, other.DAC) {
		t.Error("a certificate no *.json lists is revoked")
	}
	for _, want := range []string{
		"msg=fabricserver.trust.revocation_set file=a.json entries=1 serials=1 added=1",
		"level=ERROR msg=fabricserver.trust.revocation_set_skipped file=b.json",
		"msg=fabricserver.trust.revocation_set file=c.JSON entries=1 serials=1 added=1",
		"file=other.txt", "files=2 entries=2 skipped=1",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in the log:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "dir.json") || strings.Contains(out.String(), ".hid.json~") {
		t.Errorf("a directory or a hidden file is logged above debug:\n%s", out.String())
	}
	for name, data := range files {
		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || !bytes.Equal(got, data) {
			t.Errorf("%s did not stay: %v", name, err)
		}
	}
}

// TestRevocationSetsDirRefused: a directory that is missing or is none, and a
// set that cannot be read, refuse the start; a directory without a set starts
// with a warning.
func TestRevocationSetsDirRefused(t *testing.T) {
	dir := writeFiles(t, map[string][]byte{"set.json": []byte("[]")})
	unreadable := writeFiles(t, map[string][]byte{"set.json": []byte("[]")})
	if err := os.Symlink(filepath.Join(unreadable, "none"), filepath.Join(unreadable, "link.json")); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	for _, bad := range []string{filepath.Join(dir, "none"), filepath.Join(dir, "set.json"), unreadable} {
		if store, err := trustStore(t.Context(), Config{Trust: "production", RevocationSetsDir: bad}, log); err == nil || store != nil ||
			!strings.Contains(err.Error(), "--revocation-sets-dir") || !strings.Contains(err.Error(), bad) {
			t.Errorf("%s: %v", bad, err)
		}
	}
	var out bytes.Buffer
	if _, err := trustStore(t.Context(), Config{Trust: "production", RevocationSetsDir: t.TempDir()}, slog.New(slog.NewTextHandler(&out, nil))); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "level=WARN msg=fabricserver.trust.revocation_sets ") {
		t.Errorf("an empty directory is no warning:\n%s", out.String())
	}
}

// TestCertificates: the name says format and kind; a file is taken whole or
// not at all, also when what refuses it is a root of a file before it; the
// files stay.
func TestCertificates(t *testing.T) {
	one, two, three, four, five, late := newRoot(t, 1), newRoot(t, 2), newRoot(t, 3), newRoot(t, 4), newRoot(t, 5), newRoot(t, 6)
	partly := newRoot(t, 7)
	sameID := otherKey(t, partly)
	files := map[string][]byte{
		"a.paa.der":      one,
		"b.PROD.paa.pem": append([]byte("subject=two and three\n"), pemOf(two, three)...),
		// The second certificate does not parse.
		"c.paa.pem": pemOf(partly, []byte("no certificate")),
		// The second has the key identifier of a.paa.der's and another key.
		"d.paa.pem": pemOf(five, otherKey(t, one)),
		// A key beside the certificate, a block cut off, a PEM file as DER.
		"e.paa.pem": append(pemOf(four), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte{1}})...),
		"f.paa.pem": append(pemOf(five), pemOf(four)[:60]...),
		"g.paa.der": pemOf(four),
		"h.pem":     pemOf(four),
		"i.paa.der": late,
		// The key identifier of c.paa.pem's first and another key: nothing of
		// a refused file stands in its way.
		"j.paa.der": sameID,
	}
	dir := writeFiles(t, files)
	var out bytes.Buffer
	store, err := trustStore(t.Context(), Config{Trust: "production", CertificatesDir: dir}, slog.New(slog.NewTextHandler(&out, nil)))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name              string
		der               []byte
		known, production bool
	}{
		{"a", one, true, false},
		{"b, first", two, true, true},
		{"b, second", three, true, true},
		{"e, f, g and h", four, false, false},
		{"d and f", five, false, false},
		{"i, after the refused files", late, true, false},
		{"j, in place of c's first", sameID, true, false},
	} {
		got, known := root(t, store, c.der)
		if known != c.known || got.Production != c.production || known && !bytes.Equal(got.DER, c.der) {
			t.Errorf("%s: known %v production %v, want %v %v", c.name, known, got.Production, c.known, c.production)
		}
	}
	if store.AcceptsTestCertificates() {
		t.Error("the files made a production store accept test certificates")
	}
	for _, want := range []string{
		"msg=fabricserver.trust.certificate file=a.paa.der certificate=1 of=1 outcome=added production=false skid=01010101",
		"msg=fabricserver.trust.certificate file=b.PROD.paa.pem certificate=2 of=2 outcome=added production=true",
		"file=h.pem", "files=4 certificates=5 skipped=5",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in the log:\n%s", want, out.String())
		}
	}
	for _, name := range []string{"c.paa.pem", "d.paa.pem", "e.paa.pem", "f.paa.pem", "g.paa.der"} {
		if !strings.Contains(out.String(), "level=ERROR msg=fabricserver.trust.certificate_skipped file="+name) {
			t.Errorf("%s is not logged as skipped:\n%s", name, out.String())
		}
	}
	if n := strings.Count(out.String(), "attestation.paa.production"); n != 2 {
		t.Errorf("%d warnings of production roots, want one for each of 2", n)
	}
	for name, data := range files {
		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || !bytes.Equal(got, data) {
			t.Errorf("%s did not stay: %v", name, err)
		}
	}
}

// TestCertificatesDirMissing: a missing directory is a warning, one that
// cannot be read an error in the log; the start goes on.
func TestCertificatesDirMissing(t *testing.T) {
	file := filepath.Join(writeFiles(t, map[string][]byte{"file": nil}), "file")
	for dir, level := range map[string]string{filepath.Join(t.TempDir(), "none"): "WARN", file: "ERROR"} {
		var out bytes.Buffer
		store, err := trustStore(t.Context(), Config{Trust: "production", CertificatesDir: dir}, slog.New(slog.NewTextHandler(&out, nil)))
		if err != nil || store == nil {
			t.Fatalf("%s: %v", dir, err)
		}
		if !strings.Contains(out.String(), "level="+level+" msg=fabricserver.trust.certificates_unread") {
			t.Errorf("%s: no %s line:\n%s", dir, level, out.String())
		}
	}
}

// TestCertificatesStopped: a start that ends while the certificates are read
// is no start with fewer of them.
func TestCertificatesStopped(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	dir := writeFiles(t, map[string][]byte{"a.paa.der": newRoot(t, 1)})
	if _, err := trustStore(ctx, Config{Trust: "production", CertificatesDir: dir}, slog.New(slog.DiscardHandler)); !errors.Is(err, context.Canceled) {
		t.Fatalf("%v, want %v", err, context.Canceled)
	}
}

// commissionRefused commissions e's device over /ws and is the details of the
// refusal, which has to be the attestation's.
func commissionRefused(t *testing.T, e *pagesEnv) string {
	t.Helper()
	payload, err := e.dev.Node().SetupPayload()
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.ws.CommissionWithCode(e.ctx, payload.QR, true)
	var pe *protocol.Error
	if !errors.As(err, &pe) || pe.ErrorCode != protocol.NodeCommissionFailed || pe.Reason == nil || *pe.Reason != protocol.ReasonAttestationRejected {
		t.Fatalf("commission_with_code: %v, want error %d with reason %s", err, protocol.NodeCommissionFailed, protocol.ReasonAttestationRejected)
	}
	return pe.Details
}

// TestCommissionRevoked: a device whose DAC, or PAI, a set of
// --revocation-sets-dir lists is refused over /ws as revoked, a broken file
// beside the set or not.
func TestCommissionRevoked(t *testing.T) {
	for _, of := range []string{"DAC", "PAI"} {
		t.Run(of, func(t *testing.T) {
			chain := testChain(t)
			der := chain.DAC
			if of == "PAI" {
				der = chain.PAI
			}
			dir := writeFiles(t, map[string][]byte{"a.json": []byte("{"), "b.json": revocationSet(t, der)})
			e := newPagesEnvWith(t, Config{Trust: "development", RevocationSetsDir: dir}, func(cfg *node.Config) {
				cfg.Attestation = node.AttestationMaterial{Chain: chain}
			}, nil)
			if details := commissionRefused(t, e); !strings.Contains(details, string(attestation.CertificateRevoked)) {
				t.Fatalf("refused with %q, want %s", details, attestation.CertificateRevoked)
			}
		})
	}
}

// TestCommissionCertificates: what a file of --certificates-dir says of the
// root of the site's device, a CSA test PAA, decides its commissioning over
// /ws with --trust production: without the file the root is not trusted, as a
// test root it is a finding, as a production root none, and the store logs the
// warning. The device's Certification Declaration has the test signer's
// signature, which no file changes, so the last one is refused for that alone.
func TestCommissionCertificates(t *testing.T) {
	const (
		testHint    = "test/development certificate"
		rootFinding = " is one for tests"
		cdFinding   = "The CD has the test signer's signature"
	)
	for _, c := range []struct {
		name, file, refusal string
		testRoot            bool
	}{
		{"none", "ignored.der", string(attestation.PaaNotTrusted), false},
		{"test", "csa.paa.der", testHint, true},
		{"production", "csa.prod.paa.der", testHint, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := writeFiles(t, map[string][]byte{c.file: secattestation.TestPAANoVIDCert})
			e := newPagesEnvWith(t, Config{Trust: "production", CertificatesDir: dir}, nil, nil)
			if details := commissionRefused(t, e); !strings.Contains(details, c.refusal) {
				t.Fatalf("refused with %q, want %q", details, c.refusal)
			}
			out := e.out.String()
			if got := strings.Contains(out, rootFinding); got != c.testRoot {
				t.Errorf("a finding on the root %v, want %v:\n%s", got, c.testRoot, out)
			}
			if got := strings.Contains(out, cdFinding); got != (c.refusal == testHint) {
				t.Errorf("a finding on the declaration %v:\n%s", got, out)
			}
			if got := strings.Contains(out, "attestation.paa.production") && strings.Contains(out, "csa_test_root=true"); got != (c.name == "production") {
				t.Errorf("the warning of a production root %v:\n%s", got, out)
			}
		})
	}
}
