// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"thingfabric.dev/go-fabric-server/client"
)

// caseFile is a file as the adapter writes it (matter.js
// support/chip-testing/src/matter-server/matter-server-cert-context.ts:52-66
// at 3724f2949).
const caseFile = `{
    "keySets": [
        {"groupKeySetId": 1, "epochKey0": "d0d1d2d3d4d5d6d7d8d9dadbdcdddedf", "epochStartTime0": 2220000, "groupKeySecurityPolicy": "TrustFirst"}
    ],
    "groupKeyMap": [
        {"groupId": 259, "groupKeySetId": 1, "addressPolicy": "IanaAddr"},
        {"groupId": 260, "groupKeySetId": 1}
    ]
}`

func writeContext(t *testing.T, storage, content string) string {
	t.Helper()
	path := filepath.Join(storage, certContextFile)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestParseCertContext(t *testing.T) {
	groups, keySets, err := parseCertContext([]byte(caseFile))
	if err != nil || keySets != 1 || len(groups) != 2 {
		t.Fatalf("%+v %d %v", groups, keySets, err)
	}
	if g := groups[0]; g.GroupID != 259 || g.KeySetID != 1 || g.AddressPolicy != client.GroupAddressIANA || g.KeySecurityPolicy != "TrustFirst" ||
		len(g.Epochs) != 1 || !bytes.HasPrefix(g.Epochs[0].Key, []byte{0xD0, 0xD1}) || g.Epochs[0].StartTime != 946684802220000 {
		t.Errorf("%+v", g)
	}
	if groups[1].AddressPolicy != "" {
		t.Errorf("a group without a policy has %q", groups[1].AddressPolicy)
	}
	const later = `"epochStartTime0": 1700000000000000`
	groups, _, err = parseCertContext([]byte(strings.Replace(caseFile, `"epochStartTime0": 2220000`, later+`, "epochKey1": "00", "epochStartTime1": 1700000000000001, "label": "x", "_comment": ["y"]`, 1)))
	if err != nil || len(groups[0].Epochs) != 2 || groups[0].Epochs[0].StartTime != 1700000000000000 {
		t.Errorf("%+v %v", groups, err)
	}
	for _, c := range []struct{ from, to, want string }{
		{`{`, `[`, "invalid character"},
		{`"groupKeyMap"`, `"groups"`, "unknown field"},
		{`"groupKeyMap"`, `"_comment"`, "must be arrays"},
		{`"groupId": 260`, `"groupId": 259`, "duplicates group 259"},
		{`"groupId": 260`, `"groupId": 65281`, "application group id"},
		{`"groupId": 260, "groupKeySetId": 1`, `"groupId": 260, "groupKeySetId": 2`, "does not define"},
		{`"IanaAddr"`, `"iana"`, "addressPolicy must be"},
		{`"groupKeySecurityPolicy": "TrustFirst"`, `"label": 1`, "groupKeySecurityPolicy is required"},
		{`"epochStartTime0": 2220000`, `"label": 1`, "must be set together"},
		{`"epochStartTime0": 2220000`, `"epochStartTime0": 2, "epochKey1": "00", "epochStartTime1": 2`, "must be greater"},
		{`"epochStartTime0": 2220000`, `"epochStartTime0": 2, "epochKey2": "00", "epochStartTime2": 3`, "needs epochKey1"},
	} {
		_, _, err := parseCertContext([]byte(strings.Replace(caseFile, c.from, c.to, 1)))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s for %s: %v, want %q", c.to, c.from, err, c.want)
		}
	}
}

// startDUT runs the command on storage and returns its output line by line.
func startDUT(ctx context.Context, storage string) (lines *bufio.Scanner, done <-chan error) {
	out, stdout := io.Pipe()
	ended := make(chan error, 1)
	go func() {
		err := run(ctx, adapterArgs(storage), stdout, io.Discard)
		_ = stdout.Close()
		ended <- err
	}()
	return bufio.NewScanner(out), ended
}

// TestRunInstallsTheGroups: the line that names the file and what it holds
// comes before the readiness line, the daemon has the groups then, and a
// second start on the same storage drops those its file no longer names.
func TestRunInstallsTheGroups(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the daemon's controller half needs mDNS: not on windows")
	}
	storage := t.TempDir()
	path := writeContext(t, storage, caseFile)
	for _, start := range []struct {
		loaded string
		groups []uint16
	}{
		{"1 key sets, 2 groups", []uint16{259, 260}},
		{"1 key sets, 1 groups", []uint16{260}},
	} {
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		t.Cleanup(cancel)
		lines, done := startDUT(ctx, storage)
		if !lines.Scan() || lines.Text() != "Loaded group key configuration from "+path+": "+start.loaded {
			t.Fatalf("first line %q", lines.Text())
		}
		if !lines.Scan() {
			t.Fatalf("no readiness line: %v", <-done)
		}
		m := regexp.MustCompile(`^Webserver listening on http://(.+)$`).FindStringSubmatch(lines.Text())
		if m == nil {
			t.Fatalf("readiness line %q", lines.Text())
		}
		c, err := client.Dial(ctx, "ws://"+m[1]+"/ws", client.Options{})
		if err != nil {
			t.Fatal(err)
		}
		held, err := c.GetGroups(ctx)
		if err != nil || len(held) != len(start.groups) {
			t.Fatalf("get_groups %+v %v", held, err)
		}
		for i, id := range start.groups {
			if held[i].GroupID != id {
				t.Errorf("get_groups %+v, want %v", held, start.groups)
			}
		}
		_ = c.Close()
		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		writeContext(t, storage, strings.Replace(caseFile, `{"groupId": 259, "groupKeySetId": 1, "addressPolicy": "IanaAddr"},`, "", 1))
	}
}

// TestRunRefusesTheFile: a file it cannot read, one that is not valid, and one
// the daemon refuses end the run without a readiness line, in words the adapter
// finds (matter.js
// support/chip-testing/src/matter-server/matter-server-cert-context.ts:84 at
// 3724f2949).
func TestRunRefusesTheFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the daemon's controller half needs mDNS: not on windows")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	refused := func(storage, want string) {
		t.Helper()
		var out bytes.Buffer
		err := run(ctx, adapterArgs(storage), &out, io.Discard)
		var refusal *certContextError
		if !errors.As(err, &refusal) || !strings.HasPrefix(err.Error(), want+" group key configuration") || out.Len() > 0 {
			t.Errorf("%v, output %q, want %q", err, out.String(), want)
		}
		if err != nil && strings.Contains(err.Error(), "d0d1d2") {
			t.Errorf("the refusal shows the key: %v", err)
		}
	}
	unreadable := t.TempDir()
	if err := os.Mkdir(filepath.Join(unreadable, certContextFile), 0o700); err != nil {
		t.Fatal(err)
	}
	refused(unreadable, "Cannot read")
	invalid := t.TempDir()
	writeContext(t, invalid, "{}")
	refused(invalid, "Invalid")
	short := t.TempDir()
	writeContext(t, short, strings.Replace(caseFile, "dcdddedf", "", 1))
	refused(short, "Cannot install")
}

// TestCertContextNeedsTheFlag: without --disable-auto-subscription the file is
// named as ignored.
func TestCertContextNeedsTheFlag(t *testing.T) {
	storage := t.TempDir()
	path := writeContext(t, storage, "{}")
	cfg, err := configOf(adapterArgs(storage)[1:], io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if groups, err := loadCertContext(cfg, &out); groups != nil || err != nil || out.String() != path+" ignored: only read with --disable-auto-subscription\n" {
		t.Fatalf("%v %v %q", groups, err, out.String())
	}
}
