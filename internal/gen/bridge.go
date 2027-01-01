// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const goFabricModule = "thingfabric.dev/go-fabric"

// defPackage is one typed cluster package of go-fabric
// (cluster/spec/<dir>, imported as <dir>def): its directory, the
// cluster Name its definition states and its typed server's setters of command
// handlers (Handle<Command>), in the package's order.
type defPackage struct {
	dir     string
	name    string
	setters []string
}

// goFabricDir is the directory of the go-fabric module this build uses —
// the module cache entry of the pinned version, or a replace target.
func goFabricDir() (string, error) {
	out, err := exec.CommandContext(context.Background(), "go", "list", "-m", "-f", "{{.Dir}}", goFabricModule).Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return "", fmt.Errorf("go list -m %s: %w: %s", goFabricModule, err, ee.Stderr)
		}
		return "", fmt.Errorf("go list -m %s: %w", goFabricModule, err)
	}
	dir := strings.TrimSpace(string(out))
	if dir == "" {
		return "", fmt.Errorf("go list -m %s: no directory (is the module downloaded?)", goFabricModule)
	}
	return dir, nil
}

// defPackages lists go-fabric's typed cluster packages by cluster name: a
// directory under cluster/spec with a generated definition and server
// (definition_gen.go, server_gen.go) whose definition states its Name.
func defPackages() (map[string]defPackage, error) {
	root, err := goFabricDir()
	if err != nil {
		return nil, err
	}
	specDir := filepath.Join(root, "cluster", "spec")
	entries, err := os.ReadDir(specDir)
	if err != nil {
		return nil, err
	}
	out := map[string]defPackage{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(specDir, e.Name())
		if _, err := os.Stat(filepath.Join(dir, "server_gen.go")); err != nil {
			continue
		}
		name, err := clusterName(filepath.Join(dir, "definition_gen.go"))
		if err != nil {
			return nil, err
		}
		if name == "" {
			continue
		}
		setters, err := handlerSetters(filepath.Join(dir, "server_gen.go"))
		if err != nil {
			return nil, err
		}
		out[name] = defPackage{dir: e.Name(), name: name, setters: setters}
	}
	return out, nil
}

// clusterName is the string constant Name a definition file declares.
func clusterName(path string) (string, error) {
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
	if err != nil {
		return "", err
	}
	for _, d := range f.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok || gd.Tok != token.CONST {
			continue
		}
		for _, s := range gd.Specs {
			vs, ok := s.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, n := range vs.Names {
				if n.Name != "Name" || i >= len(vs.Values) {
					continue
				}
				if lit, ok := vs.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
					return strconv.Unquote(lit.Value)
				}
			}
		}
	}
	return "", nil
}

// handlerSetters are the Handle<Command> methods of the Server a server file
// declares.
func handlerSetters(path string) ([]string, error) {
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Recv == nil || !strings.HasPrefix(fd.Name.Name, "Handle") {
			continue
		}
		ptr, ok := fd.Recv.List[0].Type.(*ast.StarExpr)
		if !ok {
			continue
		}
		if id, ok := ptr.X.(*ast.Ident); ok && id.Name == "Server" {
			out = append(out, fd.Name.Name)
		}
	}
	return out, nil
}

// bridgeSource is bridgeapi/clusters_gen.go: one entry per snapshot
// cluster go-fabric has a typed package for, in the snapshot's order —
// the per-cluster switch of the declaration decoder.
// maxDeclaredDevices and maxKeyBytes are bridgeapi.MaxDeclaredDevices and
// MaxKeyBytes, the declaration decoder's caps, stated in the schema;
// kept here so the generator does not build the package it
// writes clusters_gen.go into; internal/daemon's TestDeclarationSchemaCaps
// holds the served schema to bridgeapi's values.
// JSON Schema's maxLength counts characters, so the key's byte bound is in
// its description.
const (
	maxDeclaredDevices = 8192
	maxKeyBytes        = 256
)

func (g *gen) bridgeSource(pkgs map[string]defPackage) ([]byte, error) {
	var imports, entries bytes.Buffer
	var missing []string
	for i := range g.s.Clusters {
		c := &g.s.Clusters[i]
		p, ok := pkgs[c.Name]
		if !ok {
			missing = append(missing, c.Name)
			continue
		}
		alias := p.dir + "def"
		fmt.Fprintf(&imports, "\t%s %q\n", alias, goFabricModule+"/cluster/spec/"+p.dir)
		fmt.Fprintf(&entries, "\t%[1]s.ClusterID: newKit[%[1]s.Patch, %[1]s.State, %[1]s.Declare](at, %[1]s.Name, device.ServerOf[%[1]s.Server], ", alias)
		if len(p.setters) == 0 {
			entries.WriteString("nil),\n")
			continue
		}
		entries.WriteString("setters{\n")
		for _, m := range p.setters {
			fmt.Fprintf(&entries, "%q: (*%s.Server).%s,\n", m, alias, m)
		}
		entries.WriteString("}),\n")
	}
	var b bytes.Buffer
	b.WriteString(generatedHead + "\n\n// Code generated by internal/gen from go-fabric's parity/schema.json and its cluster/spec packages. DO NOT EDIT.\n\n")
	b.WriteString("package bridgeapi\n\n")
	b.WriteString("import (\n")
	b.Write(imports.Bytes())
	fmt.Fprintf(&b, "\t%q\n", goFabricModule+"/device")
	b.WriteString(")\n\n")
	b.WriteString("// newKits are the clusters a declaration may name, at one Matter version:\n// every cluster of the snapshot go-fabric generates a typed package for, by\n// cluster id.\n")
	if len(missing) > 0 {
		b.WriteString("// Without a typed package, and so not declarable: " + strings.Join(missing, ", ") + ".\n")
	}
	b.WriteString("func newKits(at kitVersion) kitSet {\n\treturn kitSet{\n")
	b.Write(entries.Bytes())
	b.WriteString("}\n}\n")
	out, err := format.Source(b.Bytes())
	if err != nil {
		return b.Bytes(), fmt.Errorf("format: %w", err)
	}
	return out, nil
}

// declarationSchema is protocol/schema/declaration.schema.json: the JSON
// Schema of the bridge half's declaration document and of a set's patch,
// names not ids. Struct members are keyed by property
// name, the form a host writes.
func (g *gen) declarationSchema(pkgs map[string]defPackage) ([]byte, error) {
	defs := map[string]any{}
	clusterProps := map[string]any{}
	g.named = true
	defer func() { g.named = false }()
	for i := range g.s.Clusters {
		c := &g.s.Clusters[i]
		if _, ok := pkgs[c.Name]; !ok {
			continue
		}
		props := map[string]any{}
		for i := range c.Attributes {
			a := &c.Attributes[i]
			if a.ID >= 0xF000 {
				continue
			}
			s := g.valueSchema(a.Effective, c, defs)
			s["title"] = a.Name
			if a.Effective.Quality.Nullable {
				s = nullable(s)
			}
			// As schema.json marks it (jsonSchema): a host or a log filter
			// that redacts by x-secret sees the mark in a patch too.
			secret(s, a.Effective.Secret)
			props[camelize(a.Name)] = s
		}
		defs["patch."+c.Name] = map[string]any{
			"title":                c.Name + " patch",
			"description":          fmt.Sprintf("A change to the %s cluster (0x%04X, %s): attributes by property name, matched without regard to case; null sets a nullable attribute to null.", c.Name, c.ID, revisionText(c)),
			"type":                 "object",
			"properties":           props,
			"additionalProperties": false,
		}
		features := make([]string, 0, 2*len(c.Features))
		for _, f := range c.Features {
			features = append(features, f.Effective.Title, f.Name)
		}
		var commands []string
		for i := range c.Commands {
			if d, _, _ := g.command(c, &c.Commands[i]); d == "request" {
				commands = append(commands, c.Commands[i].Name)
			}
		}
		entry := map[string]any{
			"initial":       map[string]any{"$ref": "#/$defs/patch." + c.Name},
			"handle_writes": map[string]any{"type": "boolean", "description": "the host answers each controller write of this cluster (the write event)"},
		}
		if len(features) > 0 {
			entry["features"] = map[string]any{"type": "array", "items": map[string]any{"enum": features}, "uniqueItems": true}
		}
		if len(commands) > 0 {
			entry["handle_commands"] = map[string]any{"type": "array", "items": map[string]any{"enum": commands}, "uniqueItems": true}
		}
		defs["cluster."+c.Name] = map[string]any{
			"title":                c.Name,
			"type":                 "object",
			"properties":           entry,
			"additionalProperties": false,
		}
		clusterProps[c.Name] = map[string]any{"$ref": "#/$defs/cluster." + c.Name}
	}
	types := make([]string, 0, len(g.s.DeviceTypes))
	for _, d := range g.s.DeviceTypes {
		types = append(types, d.Name)
	}
	sort.Strings(types)
	str := map[string]any{"type": "string"}
	defs["device"] = map[string]any{
		"title": "device",
		"type":  "object",
		"properties": map[string]any{
			"key":        map[string]any{"type": "string", "minLength": 1, "description": fmt.Sprintf("the host's stable key: the device keeps its endpoint number under it; at most %d bytes of UTF-8", maxKeyBytes)},
			"type":       map[string]any{"enum": types, "description": "the device type by name"},
			"name":       str,
			"vendor":     str,
			"device_key": map[string]any{"type": "string", "description": fmt.Sprintf("groups the declarations that are one physical device (opaque, never served); absent: the device is its own; at most %d bytes of UTF-8", maxKeyBytes)},
			"reachable":  map[string]any{"type": "boolean"},
			"clusters":   map[string]any{"type": "object", "properties": clusterProps, "additionalProperties": false},
		},
		"required":             []string{"key", "type"},
		"additionalProperties": false,
	}
	doc := map[string]any{
		"$schema":                "https://json-schema.org/draft/2020-12/schema",
		"$id":                    "https://thingfabric.dev/go-fabric-server/protocol/schema/declaration.schema.json",
		"title":                  "go-fabric-server bridge declaration",
		"description":            "The declare document of the bridge half (/bridge): the devices, their device type by name and their clusters by name with the initial state. $defs/patch.<Cluster> is the patch of a set. Names are matched without regard to case.",
		"x-go-fabric-version":    g.version,
		"x-matter-revision":      g.s.Matter.Revision,
		"x-matter-source-commit": g.s.Matter.SourceCommit,
		"type":                   "object",
		"properties": map[string]any{
			"devices": map[string]any{"type": "array", "maxItems": maxDeclaredDevices, "items": map[string]any{"$ref": "#/$defs/device"}},
		},
		"required":             []string{"devices"},
		"additionalProperties": false,
		"$defs":                defs,
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", " ")
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
