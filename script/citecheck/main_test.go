// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// fakeFiles is a lister over fixed file lists per "source@pin".
func fakeFiles(m map[string][]string) lister {
	return func(src, pin string) ([]string, error) {
		if pin == "*" {
			var out []string
			for k, v := range m {
				if strings.HasPrefix(k, src+"@") {
					out = append(out, v...)
				}
			}
			return out, nil
		}
		return m[src+"@"+pin], nil
	}
}

var files = fakeFiles(map[string][]string{
	"matterjs-server@8ceddf9a": {"docs/websockets_api.md", "packages/ws-client/src/models/model.ts", "packages/dashboard/model.ts", "python_client/matter_server/client/models/models.py"},
	"go-fabric@v0.32.0":        {"controller/camera/session.go", "client/exchange/session.go", "node/surface.go"},
	"go-fabric@v0.18.0":        {"controller/camera/session.go"},
	"go-fabric-ui@v0.17.0":     {"fabricui/options.go"},
	"core@2026.11.0":           {"homeassistant/components/matter/config_flow.py", "homeassistant/components/abode/config_flow.py", "homeassistant/components/matter/models.py"},
	"matter.js@effbe2151":      {"packages/types/src/schema/PairingCodeSchema.ts"},
	"matter.js@db91886c":       {"packages/node/src/storage/client/RemoteWriter.ts"},
	"connectedhomeip@043d5633": {"examples/chip-tool/commands/clusters/CustomArgument.h"},
})

func cite(t *testing.T, file, text string) citation {
	t.Helper()
	cs := scanText(file, text)
	if len(cs) != 1 {
		t.Fatalf("%q: %d citations", text, len(cs))
	}
	return cs[0]
}

// TestResolve: a citation resolves to its source's file at its pin, or is
// refused with the reason; this repository's own files are not checked.
func TestResolve(t *testing.T) {
	own := map[string]bool{"internal/daemon/surface.go": true, "controllerapi/cache.go": true}
	aliases := map[[2]string]key{{"x.go", "handler.ts"}: {"matterjs-server", "8ceddf9a", "packages/h.ts"}}
	for _, c := range []struct {
		file, text, want, err string
	}{
		{"x.go", "// (docs/websockets_api.md:636-655).", "matterjs-server@8ceddf9a:docs/websockets_api.md", ""},
		// matterjs-server has one pin, whatever the paragraph says.
		{"x.go", "// docs/websockets_api.md:636 at a7922e85.", "matterjs-server@8ceddf9a:docs/websockets_api.md", ""},
		{"x.go", "// ws-client model.ts:12", "", "ambiguous in matterjs-server"},
		{"x.go", "// packages/ws-client/src/models/model.ts:12", "matterjs-server@8ceddf9a:packages/ws-client/src/models/model.ts", ""},
		{"x.go", "// handler.ts:786", "matterjs-server@8ceddf9a:packages/h.ts", ""},
		{"y.go", "// handler.ts:786", "", "no file of a pinned source"},
		{"x.go", "// go-fabric's controller/camera/session.go:22-26 at v0.32.0", "go-fabric@v0.32.0:controller/camera/session.go", ""},
		{"x.go", "// go-fabric v0.18.0 controller/camera/session.go:400", "go-fabric@v0.18.0:controller/camera/session.go", ""},
		{"x.go", "// go-fabric's controller/camera/session.go:22-26", "", "without a version"},
		{"x.go", "// session.go:22 at v0.32.0", "", "ambiguous in go-fabric"},
		{"x.go", "// fabricui/options.go:333-343", "", "go-fabric-ui without a version"},
		{"x.go", "// fabricui/options.go:333-343 at go-fabric-ui v0.17.0", "go-fabric-ui@v0.17.0:fabricui/options.go", ""},
		// The first version after the citation wins over an earlier one.
		{"x.go", "// go-fabric v0.18.0 removed it; node/surface.go:422-433 at v0.32.0", "go-fabric@v0.32.0:node/surface.go", ""},
		// A citation that lost its version does not borrow the next
		// citation's, near or far.
		{"x.go", "// go-fabric's node/surface.go:79, then controller/camera/session.go:22-26 at v0.32.0", "", "without a version"},
		{"x.go", "// go-fabric's node/surface.go:79 (" + strings.Repeat("x", 200) + ") and controller/camera/session.go:22-26 at v0.32.0", "", "without a version"},
		// A list shares its version.
		{"x.go", "// go-fabric's node/surface.go:79-80, :90,\n// controller/camera/session.go:22-26 at v0.32.0", "go-fabric@v0.32.0:node/surface.go", ""},
		{"d.md", "go-fabric's `node/surface.go:79` and `controller/camera/session.go:22-26` at v0.32.0", "go-fabric@v0.32.0:node/surface.go", ""},
		// A version before the citation still holds for it.
		{"x.go", "// go-fabric v0.32.0: node/surface.go:79, controller/camera/session.go:22-26", "go-fabric@v0.32.0:node/surface.go", ""},
		// Core: the Matter integration's file by its base name, at the
		// pin by default.
		{"d.md", "Home Assistant's `config_flow.py:41`", "core@2026.11.0:homeassistant/components/matter/config_flow.py", ""},
		{"d.md", "core `config_flow.py:272-273` at 2026.10.3", "core@2026.10.3:homeassistant/components/matter/config_flow.py", ""},
		// models.py: the python client's or core's — the nearest hint.
		{"d.md", "the python client's models.py:28", "matterjs-server@8ceddf9a:python_client/matter_server/client/models/models.py", ""},
		{"d.md", "Home Assistant's models.py:28", "core@2026.11.0:homeassistant/components/matter/models.py", ""},
		// matter.js and connectedhomeip at the commit the paragraph states.
		{"x.go", "// (packages/types/src/schema/PairingCodeSchema.ts:330-345 at effbe2151).", "matter.js@effbe2151:packages/types/src/schema/PairingCodeSchema.ts", ""},
		{"x.go", "// matter.js RemoteWriter.ts:111-114 at db91886c", "matter.js@db91886c:packages/node/src/storage/client/RemoteWriter.ts", ""},
		{"x.go", "// CustomArgument.h:32-36 of connectedhomeip at 043d5633", "connectedhomeip@043d5633:examples/chip-tool/commands/clusters/CustomArgument.h", ""},
		{"x.go", "// connectedhomeip's CustomArgument.h:32-36", "", "connectedhomeip without a version"},
		// This repository's own files.
		{"x.go", "// internal/daemon/surface.go:79-83", "self", ""},
		{"x.go", "// cache.go:383", "self", ""},
		{"x.go", "// go-fabric's node/surface.go:79 at v0.32.0, our surface.go:12", "", ""},
		// Not a pinned source at all: an unknown Go file without a hint.
		{"x.go", "// stage0.go:51", "self", ""},
	} {
		cs := scanText(c.file, c.text)
		if len(cs) == 0 {
			t.Errorf("%q: no citation", c.text)
			continue
		}
		r := resolve(cs[0], aliases, files, own)
		switch {
		case c.err != "":
			if r.err == nil || !strings.Contains(r.err.Error(), c.err) {
				t.Errorf("%q: %+v, want the refusal %q", c.text, r, c.err)
			}
		case c.want == "self":
			if !r.self {
				t.Errorf("%q: %+v, want this repository's", c.text, r)
			}
		case c.want != "":
			if r.err != nil || r.self || r.k.String() != c.want {
				t.Errorf("%q: %+v, want %s", c.text, r, c.want)
			}
		}
	}
}

// TestResolveAtModulePin: a citation without a version
// recognises go-fabric's files at the build list's pin, so a file new at
// that pin is refused as unversioned, not as no file of a pinned source;
// and the pins are the build list's, not a constant.
func TestResolveAtModulePin(t *testing.T) {
	cache := t.TempDir()
	for f, v := range map[string]string{"controller/open.go": "v0.32.0", "cluster/spec/specjson/specjson.go": "v0.33.0"} {
		for _, pin := range []string{"v0.32.0", "v0.33.0"} {
			if pin == "v0.32.0" && v == "v0.33.0" {
				continue // new at v0.33.0
			}
			name := filepath.Join(cache, "thingfabric.dev", "go-fabric@"+pin, filepath.FromSlash(f))
			if err := os.MkdirAll(filepath.Dir(name), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(name, []byte("package x\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	p := &pinned{gomodcache: cache, latest: map[string]string{"go-fabric": "v0.33.0"}, lists: map[string][]string{}}
	for _, c := range []struct{ text, err string }{
		{"// go-fabric's codec (cluster/spec/specjson/specjson.go:10) decodes", "without a version"},
		{"// go-fabric's opener (controller/open.go:88) builds", "without a version"},
	} {
		r := resolve(cite(t, "x.go", c.text), nil, p.files, map[string]bool{})
		if r.err == nil || !strings.Contains(r.err.Error(), c.err) {
			t.Errorf("%q: %+v, want the refusal %q", c.text, r, c.err)
		}
	}
	r := resolve(cite(t, "x.go", "// go-fabric's cluster/spec/specjson/specjson.go:10 at v0.33.0"), nil, p.files, map[string]bool{})
	if r.err != nil || r.k.String() != "go-fabric@v0.33.0:cluster/spec/specjson/specjson.go" {
		t.Errorf("versioned: %+v", r)
	}

	// The pins come from go.mod's build list.
	pins, err := modulePins()
	if err != nil {
		t.Fatal(err)
	}
	mod, err := os.ReadFile("../../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	for src, path := range goModules {
		m := regexp.MustCompile(`(?m)^\s*` + regexp.QuoteMeta(path) + `\s+(v\S+)`).FindSubmatch(mod)
		if m == nil {
			t.Fatalf("go.mod requires no %s", path)
		}
		if pins[src] != string(m[1]) {
			t.Errorf("%s pinned %q, go.mod %q", src, pins[src], m[1])
		}
	}
}

// TestScan: a Go file's comments only, paragraph by paragraph, with
// continuations; a document's paragraphs; the released sections of
// changelog.md are not read.
func TestScan(t *testing.T) {
	src := `package x

// readBatch (ControllerCommandHandler.ts:1285;
// docs/websockets_api.md:636-655, :676-728 and :730).
//
// A new paragraph: node/surface.go:10 at v0.32.0.
var s = "not.go:12" // the trailing comment cites x.ts:5
// (:56) is no continuation here: no citation before it.
`
	cs := scanText("x.go", src)
	got := make([]string, 0, len(cs))
	for _, c := range cs {
		got = append(got, c.where+" "+c.token+":"+rng(c))
	}
	want := []string{
		"x.go:3 ControllerCommandHandler.ts:1285-1285",
		"x.go:4 docs/websockets_api.md:636-655",
		"x.go:4 docs/websockets_api.md:676-728",
		"x.go:4 docs/websockets_api.md:730-730",
		"x.go:6 node/surface.go:10-10",
		"x.go:7 x.ts:5-5",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if c := cite(t, "d.md", "go-fabric's `node/surface.go:422-433`\nat v0.32.0"); pinOf(c, sourceByName("go-fabric")) != "v0.32.0" {
		t.Errorf("the pin on the next line: %q", pinOf(c, sourceByName("go-fabric")))
	}
	log := "# Changelog\n\n## [Unreleased]\n\nfoo.ts:1\n\n## [0.10.0]\n\nbar.ts:2\n"
	if cs := scanText("changelog.md", string(unreleased([]byte(log)))); len(cs) != 1 || cs[0].token != "foo.ts" {
		t.Errorf("changelog: %+v", cs)
	}
	for _, name := range []string{"held/x.md", "a/b_gen.go", "x/testdata/f.json", "licenses/x.txt", table, "script/citecheck/main_test.go", "logo.png"} {
		if !skipped(name) {
			t.Errorf("%s is read", name)
		}
	}
	for _, name := range []string{"docs/protocol.md", "x/testdata/README.md", "addon/config.yaml", "controllerapi/x.go"} {
		if skipped(name) {
			t.Errorf("%s is not read", name)
		}
	}
}

// TestCheck: without a clone, a citation is refused when its row is
// missing, when it is past the recorded file's end, when it names no
// version where one is owed; a recorded one holds.
func TestCheck(t *testing.T) {
	tb := &tableData{files: map[key]int{}, cites: map[string]string{}, aliases: map[[2]string]key{}}
	err := parseTable(strings.NewReader(`# comment
alias x.go handler.ts matterjs-server@8ceddf9a:packages/h.ts
file matterjs-server@8ceddf9a:docs/websockets_api.md 2546
file matterjs-server@8ceddf9a:packages/h.ts 3000
file go-fabric@v0.32.0:controller/camera/session.go 500
cite matterjs-server@8ceddf9a:docs/websockets_api.md:636-655 0123456789abcdef
cite matterjs-server@8ceddf9a:packages/h.ts:786-786 0123456789abcdef
cite go-fabric@v0.32.0:controller/camera/session.go:22-26 0123456789abcdef
`), tb)
	if err != nil {
		t.Fatal(err)
	}
	cs := make([]citation, 0, 3)
	for _, text := range []string{
		"// docs/websockets_api.md:636-655",
		"// handler.ts:786",
		"// go-fabric controller/camera/session.go:22-26 at v0.32.0",
	} {
		cs = append(cs, cite(t, "x.go", text))
	}
	if p := checkWith(tb, cs, nil); len(p) != 0 {
		t.Fatalf("recorded citations refused: %v", p)
	}
	for text, want := range map[string]string{
		"// docs/websockets_api.md:2932-2951":                        "past the file's 2546 lines",
		"// docs/websockets_api.md:636-654":                          "not in the table",
		"// go-fabric controller/camera/session.go:22-26":            "without a version",
		"// go-fabric controller/camera/session.go:22-26 at v0.33.0": "not in the table",
		"// go-fabric controller/camera/session.go:600 at v0.32.0":   "past the file's 500 lines",
	} {
		p := checkWith(tb, []citation{cite(t, "x.go", text)}, nil)
		if len(p) != 1 || !strings.Contains(p[0], want) {
			t.Errorf("%s: %v, want %q", text, p, want)
		}
	}
	// The table round-trips.
	name := filepath.Join(t.TempDir(), "t.txt")
	if err := writeTable(name, tb); err != nil {
		t.Fatal(err)
	}
	back, err := readTable(name)
	if err != nil || len(back.files) != 3 || len(back.cites) != 3 || len(back.aliases) != 1 {
		t.Fatalf("round trip: %+v %v", back, err)
	}
	for _, bad := range []string{"file x 1", "file a@b:c x", "cite a", "alias a b c", "what"} {
		if err := parseTable(strings.NewReader(bad), &tableData{files: map[key]int{}, cites: map[string]string{}, aliases: map[[2]string]key{}}); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}

// TestHashLines: the hash covers exactly the cited lines.
func TestHashLines(t *testing.T) {
	content := []byte("a\nb\nc\n")
	h1, n := hashLines(content, 2, 3)
	h2, _ := hashLines([]byte("x\nb\nc\n"), 2, 3)
	h3, _ := hashLines([]byte("a\nb\nC\n"), 2, 3)
	if n != 3 || h1 == "" || h1 != h2 || h1 == h3 {
		t.Errorf("hashes %q %q %q, lines %d", h1, h2, h3, n)
	}
	if h, _ := hashLines(content, 3, 4); h != "" {
		t.Error("a range past the end hashed")
	}
}

// TestTreeCitations is the guard: every citation of a
// pinned source in the tracked tree has its row in citations.txt, within
// its file's length, with a version where one is owed. It needs git, not
// the sources.
func TestTreeCitations(t *testing.T) {
	t.Chdir(filepath.Join("..", ".."))
	if _, err := os.Stat(".git"); err != nil {
		t.Skipf("not a git work tree: %v", err)
	}
	tb, err := readTable(table)
	if err != nil {
		t.Fatal(err)
	}
	cites, err := scan()
	if err != nil {
		t.Fatal(err)
	}
	if len(tb.cites) < 300 {
		t.Fatalf("the table holds %d ranges: it is not the committed one", len(tb.cites))
	}
	if len(cites) < 300 {
		t.Fatalf("found %d citations: the scan is wrong", len(cites))
	}
	problems, err := check(tb, cites)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range problems {
		t.Error(p)
	}
}
