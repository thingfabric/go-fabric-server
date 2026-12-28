// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package main

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
)

// adapterArgs is the command line the suite's adapter starts its server
// with (matter.js support/chip-testing/src/matter-server/matter-server-process.ts:195-208
// at 3724f2949).
func adapterArgs(storage string) []string {
	return []string{
		"--disable-auto-subscription", "--enable-test-net-dcl", "--dcl-offline",
		"--log-level", "debug", "--storage-path", storage,
		"--listen-address", "127.0.0.1", "--port", "0",
	}
}

func TestConfigOf(t *testing.T) {
	dir := t.TempDir()
	c, err := configOf(adapterArgs(dir), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != "127.0.0.1:0" || c.StoragePath != dir || c.LogLevel != "debug" ||
		!c.DisableAutoSubscription || !c.EnableTestNetDCL || !c.DCLOffline {
		t.Fatalf("%+v", c)
	}
	if c.RevocationSetsDir != "" {
		t.Fatalf("revocation sets directory %q without the option", c.RevocationSetsDir)
	}
	if !c.Controller || c.Bridge || c.Trust != "production" {
		t.Fatalf("not the daemon's defaults: controller %v, bridge %v, trust %q", c.Controller, c.Bridge, c.Trust)
	}
	if c, err := configOf(append(adapterArgs(dir), "--revocation-sets-dir", "sets"), io.Discard); err != nil || c.RevocationSetsDir != "sets" {
		t.Fatalf("--revocation-sets-dir sets: %q, %v", c.RevocationSetsDir, err)
	}
	if c.PrimaryInterface != "" {
		t.Fatalf("held to %q without being told", c.PrimaryInterface)
	}
	// Before the adapter's own options, where run-cert.sh sets it.
	if c, err := configOf(append([]string{"--primary-interface", "docker0"}, adapterArgs(dir)...), io.Discard); err != nil || c.PrimaryInterface != "docker0" {
		t.Fatalf("--primary-interface docker0: held to %q, %v", c.PrimaryInterface, err)
	}
	c, err = configOf([]string{"--storage-path", dir, "--listen-address", "::1", "--port", "5580"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != "[::1]:5580" || c.DisableAutoSubscription || c.EnableTestNetDCL || c.DCLOffline {
		t.Fatalf("%+v", c)
	}
}

func TestConfigOfRefuses(t *testing.T) {
	dir := t.TempDir()
	for _, c := range []struct {
		args []string
		want string
	}{
		{append(adapterArgs(dir), "--port", "70000"), "--port 70000"},
		{append(adapterArgs(dir), "--fabricid", "1"), "fabricid"},
		{append(adapterArgs(dir), "extra"), `unexpected argument "extra"`},
		{[]string{"--listen-address", "127.0.0.1"}, "--storage-path is required"},
		{[]string{"--storage-path", dir}, "--listen-address is required"},
	} {
		if _, err := configOf(c.args, io.Discard); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: %v, want %q", c.args, err, c.want)
		}
	}
}

// TestRunWritesTheReadinessLine runs the daemon under the adapter's command
// line: the readiness line carries the bound port, the API answers there,
// and the end of ctx (the adapter's SIGTERM) ends the run without an error.
func TestRunWritesTheReadinessLine(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the daemon's controller half needs mDNS: not on windows")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, stdout := io.Pipe()
	done := make(chan error, 1)
	storage := t.TempDir()
	go func() {
		err := run(ctx, adapterArgs(storage), stdout, io.Discard)
		_ = stdout.Close()
		done <- err
	}()
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatalf("no readiness line: %v, run: %v", err, <-done)
	}
	m := regexp.MustCompile(`^Webserver listening on (http://127\.0\.0\.1:[1-9]\d*)\n$`).FindStringSubmatch(line)
	if m == nil {
		t.Fatalf("readiness line %q", line)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m[1]+"/health", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("/health at the readiness line's address: %s", res.Status)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
