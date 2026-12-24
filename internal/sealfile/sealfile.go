// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

// Package sealfile seals the server's own settings files at rest —
// server.json (the Wi-Fi passwords, the Thread datasets) and nodes.json
// (the device nodes' passcodes) — under the key the databases are sealed
// with (--seal-key-file, #85). It does no cryptography of its
// own: the sealer is go-fabric's (controller.NewAESGCMSealer, the
// store.Sealer the controller's database and every node's store take).
//
// A sealed file is a JSON document of its own, {"sealed": "v1", "data":
// "<base64>"}: data is the file's clear JSON sealed under the key and
// bound to the file's name (the sealer's additional data), so a sealed
// file copied over the other does not open. A file without the "sealed"
// member is in clear.
package sealfile

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
)

// Sealer is go-fabric's store.Sealer (node.Sealer, controller.Config.Sealer).
type Sealer interface {
	Seal(plain, aad []byte) ([]byte, error)
	Open(sealed, aad []byte) ([]byte, error)
}

// Keys are the sealers of a start: Current seals what is written (nil:
// sealing is off, files are written in clear); Previous, when set, opens a
// file sealed before a rotation (--seal-key-previous-file).
type Keys struct {
	Current, Previous Sealer
}

// The errors of Open.
var (
	// ErrNoKey: the file is sealed and no key is set.
	ErrNoKey = errors.New("the file is sealed and no seal key is set")
	// ErrWrongKey: the file is sealed under neither key.
	ErrWrongKey = errors.New("the file is sealed under another key")
)

// version is the envelope's "sealed" value.
const version = "v1"

type envelope struct {
	Sealed string `json:"sealed"`
	Data   []byte `json:"data"`
}

// aad binds a sealed file to its name.
func aad(path string) []byte { return []byte("go-fabric-server:" + filepath.Base(path)) }

// IsSealed reports whether b, a file's content, is a sealed envelope.
func IsSealed(b []byte) bool {
	var probe struct {
		Sealed *string `json:"sealed"`
	}
	t := bytes.TrimSpace(b)
	return len(t) > 0 && t[0] == '{' && json.Unmarshal(t, &probe) == nil && probe.Sealed != nil
}

// Open returns the clear JSON of b, the content of the file at path, and
// whether the file should be written again under k.Current: a clear file
// while a key is set (it is sealed at its next write), and one that opened
// under k.Previous (a rotation). A sealed file without a key is ErrNoKey,
// one under neither key ErrWrongKey.
func Open(path string, b []byte, k Keys) (plain []byte, rewrite bool, err error) {
	if !IsSealed(b) {
		return b, k.Current != nil, nil
	}
	var e envelope
	if err := json.Unmarshal(b, &e); err != nil {
		return nil, false, fmt.Errorf("%s: %w", path, err)
	}
	if e.Sealed != version {
		return nil, false, fmt.Errorf("%s: sealed as %q, this version reads %q", path, e.Sealed, version)
	}
	if k.Current == nil {
		return nil, false, fmt.Errorf("%s: %w", path, ErrNoKey)
	}
	if plain, err := k.Current.Open(e.Data, aad(path)); err == nil {
		return plain, false, nil
	}
	if k.Previous != nil {
		if plain, err := k.Previous.Open(e.Data, aad(path)); err == nil {
			return plain, true, nil
		}
	}
	return nil, false, fmt.Errorf("%s: %w", path, ErrWrongKey)
}

// Seal returns what the file at path stores for its clear JSON plain:
// plain sealed under s in the envelope, or plain itself when s is nil.
func Seal(path string, plain []byte, s Sealer) ([]byte, error) {
	if s == nil {
		return plain, nil
	}
	data, err := s.Seal(plain, aad(path))
	if err != nil {
		return nil, fmt.Errorf("%s: sealing: %w", path, err)
	}
	b, err := json.MarshalIndent(envelope{Sealed: version, Data: data}, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}
