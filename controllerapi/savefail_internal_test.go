// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"thingfabric.dev/go-fabric/surface"

	"thingfabric.dev/go-fabric-server/protocol"
)

// TestFailedSaveIsNoInvalidArgument: a setting the store cannot save
// (here a read-only storage directory) is UnknownError on /ws and an
// unwrapped error on the host surface, not InvalidArguments or
// ErrInvalidCredential; a refused value still is.
func TestFailedSaveIsNoInvalidArgument(t *testing.T) {
	dir := t.TempDir()
	s, err := New(Options{MatterVersion: surface.Matter16, StoragePath: dir})
	if err != nil {
		t.Fatal(err)
	}
	cmd := func(command, args string) *protocol.Error {
		_, perr := s.dispatch(context.Background(), &call{req: protocol.Request{Command: command, Args: json.RawMessage(args)}})
		return perr
	}
	// A refused value, with a writable directory.
	if perr := cmd("set_wifi_credentials", `{"ssid":"home","credentials":""}`); perr == nil || perr.ErrorCode != protocol.InvalidArguments {
		t.Fatalf("a blank password for a new entry: %+v", perr)
	}
	if err := s.SetWiFiCredential("", "home", ""); !errors.Is(err, ErrInvalidCredential) {
		t.Fatalf("host, a blank password: %v", err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if f, err := os.CreateTemp(dir, "probe"); err == nil {
		_ = f.Close()
		t.Skip("the directory stays writable (running as root)")
	}
	for _, c := range []struct{ command, args string }{
		{"set_wifi_credentials", `{"ssid":"home","credentials":"secret"}`},
		{"set_thread_dataset", `{"dataset":"0e080000000000010000"}`},
	} {
		if perr := cmd(c.command, c.args); perr == nil || perr.ErrorCode != protocol.UnknownError {
			t.Fatalf("%s with a failed save: %+v", c.command, perr)
		}
	}
	if err := s.SetWiFiCredential("", "home", "secret"); err == nil || errors.Is(err, ErrInvalidCredential) {
		t.Fatalf("host, a failed save: %v", err)
	}
	if _, err := s.SetThreadDataset(t.Context(), "", []byte{0x0e, 0x08, 0, 0, 0, 0, 0, 1, 0, 0}); err == nil || errors.Is(err, ErrInvalidCredential) {
		t.Fatalf("host thread, a failed save: %v", err)
	}
	if got := s.Credentials(); len(got) != 0 {
		t.Fatalf("credentials after the failed saves: %+v", got)
	}
}
