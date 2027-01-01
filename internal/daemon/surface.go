// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"thingfabric.dev/go-fabric/node"
	"thingfabric.dev/go-fabric/schema"
	"thingfabric.dev/go-fabric/surface"
)

// matterVersion is the Matter version of everything the daemon runs: the device
// nodes, their devices and the controller. The nodes the controller pairs each
// have their own.
const matterVersion = surface.Matter16

// matterProfile is matterVersion's profile. go-fabric serves the version, so an
// error is a mistake in this program.
func matterProfile() *schema.VersionProfile {
	p, err := matterVersion.Profile()
	if err != nil {
		panic(err)
	}
	return p
}

// surfacePolicies are the bridge node's surface policies
// (node.Config.Surface, go-fabric ADR 0030) at matterVersion, from --bridge-extensions,
// --bridge-spec-level and --bridge-profile. Mirrors go-fabric
// examples/reference-bridge/surface.go:33 at v0.36.0 surfacePolicies (its
// --extensions, --spec-level and --profile): every register ID must be
// one go-fabric declares (node.AheadRows) or one it declared before
// (formerExtensions, which selects nothing), the level
// one of schema.Levels up to matterVersion's newest patch and every profile one of surface.Profiles; a typo
// stops the daemon with the list of the known ones.
func surfacePolicies(c Config) (surface.Policies, error) {
	known := extensionList()
	p := surface.Policies{Version: matterVersion}
	var ids []string
	for id := range strings.SplitSeq(c.BridgeExtensions, ",") {
		if id = strings.TrimSpace(id); id == "" {
			continue
		}
		if formerExtensions[id] != "" && !slices.Contains(known, id) {
			continue // warnFormerExtensions names it
		}
		if !slices.Contains(known, id) {
			return surface.Policies{}, fmt.Errorf("--bridge-extensions: %q is no extension go-fabric declares; known: %s", id, strings.Join(known, ", "))
		}
		ids = append(ids, id)
	}
	if len(ids) > 0 {
		p.Extensions = surface.NewExtensions(ids...)
	}
	// "" is the version's newest patch; an unknown level, or one of a later
	// Matter version, stops the daemon with the list of the version's levels
	// (surface.Policies.Validate).
	p.Level = schema.Level(strings.TrimSpace(c.BridgeSpecLevel))
	if err := (surface.Policies{Version: p.Version, Level: p.Level}).Validate(); err != nil {
		return surface.Policies{}, fmt.Errorf("--bridge-spec-level: %w", err)
	}
	for name := range strings.SplitSeq(c.BridgeProfile, ",") {
		if name = strings.TrimSpace(name); name != "" {
			p.Profiles = append(p.Profiles, name)
		}
	}
	// An unknown profile, or two whose levels differ without
	// --bridge-spec-level, stops the daemon.
	if err := p.Validate(); err != nil {
		return surface.Policies{}, fmt.Errorf("--bridge-profile: %w (profiles: %s)", err, profileList())
	}
	return p, nil
}

// formerExtensions are the register IDs an earlier release of this server
// took for --bridge-extensions and go-fabric has removed since, with what
// became of them: a configuration that names one still starts.
//
// Schedules was taken by 0.4.5 to 0.12.0; go-fabric removed it with v0.36.0
// (CHANGELOG.md:1981 at v0.52.0). Suggestions was taken by 0.6.1 to 0.9.3,
// with go-fabric v0.18.0 to v0.22.2; its rows are gone since v0.24.0.
var formerExtensions = map[string]string{
	"BD-chip-Thermostat-Schedules":   "go-fabric v0.36.0 removed it",
	"BD-chip-Thermostat-Suggestions": "go-fabric v0.24.0 removed it",
}

// warnFormerExtensions names each of --bridge-extensions' former IDs, which
// surfacePolicies leaves out.
func warnFormerExtensions(c Config, log *slog.Logger) {
	known := extensionList()
	for id := range strings.SplitSeq(c.BridgeExtensions, ",") {
		id = strings.TrimSpace(id)
		if why := formerExtensions[id]; why != "" && !slices.Contains(known, id) {
			log.Warn("fabricserver.bridge.extension_dropped", slog.String("id", id),
				slog.String("reason", why+": it has no effect, remove it from --bridge-extensions ("+env("bridge-extensions")+")"))
		}
	}
}

// extensionHelp is --bridge-extensions' list for the help, from
// go-fabric's rows alone: the IDs node.AheadRows declares.
func extensionHelp() string {
	return "known: " + strings.Join(extensionList(), ", ")
}

// extensionList is the "Ahead of matter.js" register IDs go-fabric
// declares (node.AheadRows: the root servers' and the device layer's
// rows), sorted, each once.
func extensionList() []string {
	known := slices.Clone(node.AheadRows())
	slices.Sort(known)
	return slices.Compact(known)
}

// profileList names the selectable controller profiles (surface.Profiles)
// for the flag's help; go-fabric examples/reference-bridge/surface.go:76
// profileList at v0.32.0.
func profileList() string {
	names := make([]string, 0, len(surface.Profiles()))
	for _, p := range surface.Profiles() {
		names = append(names, p.Name)
	}
	return strings.Join(names, ", ")
}

// levelList names the selectable specification levels for the flag's help:
// those of schema.Levels matterVersion can be limited to. Mirrors go-fabric
// examples/reference-bridge/surface.go levelsOf and levelList.
func levelList() string {
	names := make([]string, 0, len(schema.Levels()))
	for _, l := range schema.Levels() {
		if (surface.Policies{Version: matterVersion, Level: l}).Validate() == nil {
			names = append(names, string(l))
		}
	}
	return strings.Join(names, ", ")
}
