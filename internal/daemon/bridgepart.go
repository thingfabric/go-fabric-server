// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"

	"thingfabric.dev/go-fabric-server/internal/sealfile"
	"thingfabric.dev/go-fabric-server/protocol"
)

// bridgePart is the bridge half: the default device node of the --bridge-*
// flags, then the node registry's (nodes.json), each its own node, store, mDNS
// advertiser and bridge half (startBridge), started, tried again, erased and
// ended by one lifecycle. A node that does not start, a passcode file or a
// nodes.json that cannot be read, costs what hangs on it and no more.
type bridgePart struct {
	c    Config
	log  *slog.Logger
	seal *sealing

	// The default node's passcode: given, or kept in
	// bridge-credentials.json, or drawn in memory on the first start and
	// written once the default node's store opened (files). kept: no
	// --bridge-passcode, the file holds it. sealed: the file waits for the
	// key (unseal).
	kept, sealed bool
	// write: the file is to be written; drawn: for the first time.
	write, drawn bool
	// refused is why the default node cannot start, before it is tried.
	refused error
	// named: the stores no node names were logged.
	named bool

	// Set by start.
	def   *bridgeHalf
	life  *nodeLifecycle
	reg   *nodeRegistry
	radio *nodeRadio
}

// newBridgePart checks the device nodes' configuration and reads nodes.json and
// the passcode file, before the listener or any store opens. Its error is a
// setting that refuses the half as a whole.
func newBridgePart(c Config, listen protocol.Listen, log *slog.Logger) (*bridgePart, error) {
	b := &bridgePart{c: c, log: log, kept: c.BridgePasscode == 0}
	if err := errors.Join(checkBridgeListen(c, listen), checkBridgeLabel(c)); err != nil {
		return nil, err
	}
	// A file in clear is read here, before the checks that need it.
	if b.sealed = bridgeCredentialsSealed(c); !b.sealed {
		passcode, drawn, _, err := bridgePasscode(c, sealfile.Keys{})
		if err != nil {
			b.refused = err
		}
		b.c.BridgePasscode, b.drawn, b.write = passcode, drawn, drawn
	}
	if err := checkNodeRadio(b.c); err != nil {
		return nil, err
	}
	if err := checkBridgeConfig(b.c, log); err != nil {
		return nil, errors.Join(b.refused, err)
	}
	warnPublicPasscode(b.c, log)
	warnFormerExtensions(c, log)
	o := b.registry()
	reg, err := openRegistry(o)
	if err != nil {
		reg = closeRegistry(o, err)
	}
	b.reg = reg
	return b, nil
}

func (b *bridgePart) registry() registryOptions {
	return registryOptions{dir: b.c.StoragePath, limit: b.c.NodeLimit, primary: primaryNode(b.c)}
}

// unseal opens what waited for the key: a sealed nodes.json and a sealed
// passcode file. What is in clear, or under the previous key, is written again
// once the default node's store opened (files).
func (b *bridgePart) unseal(seal *sealing) {
	b.seal = seal
	if b.reg.closed == nil {
		if err := b.reg.unseal(seal.files()); err != nil {
			b.reg = closeRegistry(b.registry(), seal.explain(err))
		}
	}
	if b.reg.closed != nil {
		b.c.parts.set(partRegistry, partFailed, fmt.Errorf("the device nodes of %s do not start: %w", registryFile, b.reg.closed))
	}
	b.reg.unproved = seal.sealer() != nil
	switch {
	case b.refused != nil:
	case b.sealed:
		passcode, _, reseal, err := bridgePasscode(b.c, seal.files())
		if err != nil {
			b.refused = seal.explain(err)
			return
		}
		b.c.BridgePasscode, b.write = passcode, reseal
		// The passcode's own checks, which could not run before the key.
		warnPublicPasscode(b.c, b.log)
		b.refused = checkNodeRadio(b.c)
	case b.kept:
		b.write = b.drawn || seal.sealer() != nil
	}
}

// start starts the default node, then the registry's.
func (b *bridgePart) start(ctx context.Context, routes *bridgeRoutes, starts *starter, store storeCheck) {
	b.radio = newNodeRadio(b.c, b.log)
	b.life = newNodeLifecycle(ctx, nodeStarter(b.c, b.radio, b.seal, b.log), routes, b.log)
	b.life.dir, b.life.reports, b.life.starts = b.c.StoragePath, b.c.reports, starts
	lifecycleCreated(b.life)
	b.reg.nodeLifecycle = b.life
	b.def = b.life.newHalf(primaryNode(b.c))
	if b.refused == nil {
		b.refused = store.check(primaryStore, bridgeCredentialsFile)
	}
	if b.refused != nil {
		b.life.refuse(b.def, b.refused)
	} else {
		_ = b.life.bring(b.def, func() { _ = starts.start(partBridgeFiles, b.files) }) //nolint:contextcheck // a start ends with the daemon's stop (starter.ctx); the ledger has the errors
	}
	for _, key := range b.reg.startAll(store) { //nolint:contextcheck // the node lives as long as the daemon
		b.seal.keep("the registry node " + key + " did not start")
	}
}

// files writes what waits for the default node's store, which opened under the
// key now: a nodes.json in clear, or under the previous key, is sealed; the
// removals nodes.json records are finished; a passcode drawn is written the one
// time, sealed under the key the store proved and in clear only without one, a
// kept one in clear or under the previous key is sealed.
func (b *bridgePart) files(context.Context) error {
	if b.reg.closed == nil {
		if err := b.reg.sealAtRest(); err != nil {
			return err
		}
		b.reg.finishRemovals() //nolint:contextcheck // nothing of it waits
	}
	if !b.named {
		b.named = true
		// A store file nodes.json names neither way is never removed, and
		// keeps a rotation's previous key with its name in the reason.
		for _, name := range b.reg.unnamedStores() {
			b.log.Warn("fabricserver.registry.unnamed_store", slog.String("file", name),
				slog.String("reason", "no node and no removal in nodes.json names this store: it is kept, never removed by the daemon (docs/operations.md, Deleting a node)"))
			b.seal.keep(name + " is named by no node and no removal in nodes.json (kept)")
		}
	}
	if !b.write {
		return nil
	}
	file := filepath.Join(b.c.StoragePath, bridgeCredentialsFile)
	if err := writeBridgeCredentials(b.c.StoragePath, b.c.BridgePasscode, b.seal.files()); err != nil {
		return err
	}
	b.write = false
	if b.drawn {
		b.log.Info("fabricserver.bridge.passcode_drawn", slog.String("file", file),
			slog.String("reason", "the bridge node's passcode is a random one, kept there; the pages' admin sees the pairing codes"))
	}
	if b.seal.sealer() != nil {
		b.log.Info("fabricserver.seal.sealed", slog.String("file", file))
	}
	return nil
}

// close stops the registry's nodes, then the default one — each half's current
// node, the one an erase brought back if any —, then the radio it ran on.
func (b *bridgePart) close(td *teardown) {
	if b.life == nil {
		return // nothing started
	}
	td.step("the device nodes", func(ctx context.Context) error { b.reg.stopAll(ctx); return nil })
	td.step("the default device node", func(ctx context.Context) error { b.def.stop(ctx, b.log); return nil })
	td.step("the device node's radio", noContext(b.radio.close))
}
