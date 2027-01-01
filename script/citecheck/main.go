// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

// Command citecheck guards the citations of pinned sources in the tracked
// tree: a `file:line` or `file:a-b` in a Go comment, a document or a
// manifest that names a file of matterjs-server, go-fabric, go-fabric-ui,
// Home Assistant core, matter.js, connectedhomeip or coder/websocket at a
// pin. Each such citation must have its row in the committed table
// citations.txt beside this file:
//
//	file <source>@<pin>:<path> <lines>
//	cite <source>@<pin>:<path>:<a>-<b> <hash of the cited lines>
//	alias <tree file> <shorthand> <source>@<pin>:<path>
//
// The check (no arguments; CI) needs no clone of any source: it refuses a
// citation without a row, a range past the recorded length of its file,
// a go-fabric or go-fabric-ui line citation that states no version (they
// move with every lift), and a citation whose file the table names in
// more than one place. A citation of this repository's own files is not
// checked. A new or moved citation is added by
//
//	go run ./script/citecheck -update
//
// which reads every cited range at its pin — go-fabric and go-fabric-ui
// from the module cache (or the clones ../go-fabric and ../go-fabric-ui),
// matterjs-server from ../matterjs-server (the files of python_client/ cited
// here are the same at the pin and at 1.6.1, the source of the client Home
// Assistant pins; its cluster definitions are not), core from ../core, matter.js
// from ../matter.js, connectedhomeip from ../connectedhomeip,
// coder/websocket from the module cache — and rewrites the table. The hash is what a reader checked: -verify recomputes every
// row at its pin and fails on one that changed.
//
// The pin of a citation is the version its paragraph states next to it
// (the nearest version token: v1.2.3 for the Go modules and matter.js, a
// commit for matter.js and connectedhomeip, a core tag 2026.11.0), else the source's default:
// core 2026.11.0, coder/websocket the go.mod pin.
// matterjs-server is always 8e5c5ea4, v1.6.2. go-fabric and
// go-fabric-ui have no default. A paragraph is a run of lines up to a
// blank one; in a Go file, a run of comment lines (a code line, or a
// comment line that is "//" alone, ends it).
//
// Not read: the released sections of changelog.md (historical records), held/, licenses/ (upstream texts as they are),
// generated files, test data, and this tool (its tests' examples).
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// table is the committed table, relative to the repository root.
const table = "script/citecheck/citations.txt"

// source is a pinned source a citation may name.
type source struct {
	name string
	// hints are the words that name the source in a paragraph.
	hints []string
	// version matches the source's pin tokens; def is the pin when the
	// paragraph states none ("" is none: the citation must state one).
	version *regexp.Regexp
	def     string
	// home is the directory a file named by a path that is ambiguous in
	// the source is taken from, when one of the candidates is there.
	home string
}

var (
	semver   = regexp.MustCompile(`\bv\d+\.\d+\.\d+\b`)
	coreTag  = regexp.MustCompile(`\b20\d\d\.\d{1,2}\.\d+\b`)
	semOrHex = regexp.MustCompile(`\bv\d+\.\d+\.\d+\b|\b[0-9a-f]{8,40}\b`)
	never    = regexp.MustCompile(`[^\s\S]`) // matches nothing
)

// sources in the order a tie of hints is broken.
var sources = []source{
	// matterjs-server has one pin: a citation at another commit would be
	// stale by definition.
	{name: "matterjs-server", hints: []string{"matterjs-server", "python client", "python_client", "matter-python-client"}, version: never, def: "8e5c5ea4"},
	{name: "go-fabric-ui", hints: []string{"go-fabric-ui", "fabricui"}, version: semOrHex},
	{name: "go-fabric", hints: []string{"go-fabric"}, version: semOrHex},
	// Home Assistant core's files are the Matter integration's, named by
	// their base name (config_flow.py, api.py) as its code reads them.
	{name: "core", hints: []string{"Home Assistant", "core", "homeassistant/"}, version: coreTag, def: "2026.11.0", home: "homeassistant/components/matter/"},
	{name: "matter.js", hints: []string{"matter.js"}, version: semOrHex},
	{name: "connectedhomeip", hints: []string{"connectedhomeip", "chip-tool"}, version: semOrHex},
	{name: "coder-websocket", hints: []string{"coder/websocket"}, version: semver, def: "v1.8.15"},
}

func sourceByName(name string) *source {
	for i := range sources {
		if sources[i].name == name {
			return &sources[i]
		}
	}
	return nil
}

// citation is one `file:range` found in the tree.
type citation struct {
	where string // tree file:line
	file  string // tree file
	token string // the path as written
	a, b  int
	para  string // the paragraph, for the source and pin hints
	pos   int    // the citation's offset in para
}

// key is a citation's resolved identity in the table.
type key struct {
	src, pin, path string
}

func (k key) String() string { return k.src + "@" + k.pin + ":" + k.path }

type tableData struct {
	files   map[key]int       // the file's line count
	cites   map[string]string // "<key>:<a>-<b>" → hash
	aliases map[[2]string]key // tree file, shorthand → file
}

func main() {
	update := flag.Bool("update", false, "read every citation at its pin and rewrite the table")
	verify := flag.Bool("verify", false, "recompute every row of the table at its pin")
	flag.Parse()
	t, err := readTable(table)
	if err != nil {
		fail(err)
	}
	cites, err := scan()
	if err != nil {
		fail(err)
	}
	switch {
	case *verify:
		err = verifyTable(t)
	case *update:
		err = updateTable(t, cites)
	default:
		var problems []string
		problems, err = check(t, cites)
		for _, p := range problems {
			fmt.Println(p)
		}
		if err == nil && len(problems) > 0 {
			err = fmt.Errorf("%d citations refused; a new or moved citation: go run ./script/citecheck -update with the pinned sources", len(problems))
		}
		if err == nil {
			fmt.Printf("citecheck: %d citations read, every one of a pinned source in the table (%d ranges)\n", len(cites), len(t.cites))
		}
	}
	if err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "citecheck:", err)
	os.Exit(1)
}

// --- the tree ---

// citeToken is a cited path and range; contToken a continuation (":56",
// ", :72-76", also at the start of a wrapped comment line) that cites the
// same file as the citation before it.
var (
	citeToken = regexp.MustCompile(`(?:^|[^A-Za-z0-9_./@-])((?:[A-Za-z0-9_@.-]+/)*[A-Za-z0-9_.-]*[A-Za-z0-9_-]\.(?:ts|go|py|md|js|json|yaml|yml|c|h|cpp|txt)):(\d{1,5})(?:-(\d{1,5}))?\b`)
	contToken = regexp.MustCompile("(?:^|[(`]|, |; | and |[,;(]\n[\t ]*(?://|#)?[\t ]*)`?:(\\d{1,5})(?:-(\\d{1,5}))?\\b")
)

// skipped reports whether a tracked file is not read.
func skipped(name string) bool {
	switch {
	case strings.HasPrefix(name, "held/"),
		strings.HasPrefix(name, "script/citecheck/"), strings.HasSuffix(name, "_gen.go"), strings.HasSuffix(name, "schema.json"),
		strings.HasSuffix(name, ".sum"), strings.HasPrefix(name, "licenses/"):
		return true
	case strings.Contains(name, "/testdata/"):
		return path.Base(name) != "README.md"
	}
	switch path.Ext(name) {
	case ".go", ".md", ".yaml", ".yml", ".sh", ".py", ".txt", ".json", "":
		return false
	}
	return true
}

func tracked() ([]string, error) {
	out, err := exec.CommandContext(context.Background(), "git", "ls-files").Output()
	if err != nil {
		return nil, fmt.Errorf("git ls-files: %w", err)
	}
	return strings.Fields(string(out)), nil
}

// scan finds the citations of the tracked files.
func scan() ([]citation, error) {
	files, err := tracked()
	if err != nil {
		return nil, err
	}
	var out []citation
	for _, name := range files {
		if skipped(name) {
			continue
		}
		b, err := os.ReadFile(name) //nolint:gosec // a tracked file
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue // deleted in the work tree
			}
			return nil, err
		}
		if name == "changelog.md" {
			b = unreleased(b)
		}
		out = append(out, scanText(name, string(b))...)
	}
	return out, nil
}

// unreleased is changelog.md up to its first released section.
func unreleased(b []byte) []byte {
	lines := bytes.Split(b, []byte("\n"))
	for i, l := range lines {
		if bytes.HasPrefix(l, []byte("## [")) && !bytes.HasPrefix(l, []byte("## [Unreleased]")) {
			return bytes.Join(lines[:i], []byte("\n"))
		}
	}
	return b
}

// scanText finds the citations of one file, paragraph by paragraph: lines
// up to a blank one; in a Go file only the comments, a run of comment
// lines up to a code line or a "//" alone, and a code line's trailing
// comment on its own.
func scanText(name, text string) []citation {
	var out []citation
	lines := strings.Split(text, "\n")
	goFile := strings.HasSuffix(name, ".go")
	start := 0
	flush := func(end int) {
		if end > start {
			out = append(out, scanPara(name, start+1, strings.Join(lines[start:end], "\n"))...)
		}
		start = end + 1
	}
	for i, l := range lines {
		t := strings.TrimSpace(l)
		switch {
		case t == "" || t == "//":
			flush(i)
		case goFile && !strings.HasPrefix(t, "//"):
			flush(i)
			if j := strings.Index(l, "// "); j >= 0 {
				out = append(out, scanPara(name, i+1, l[j:])...)
			}
		}
	}
	flush(len(lines))
	return out
}

func scanPara(name string, firstLine int, para string) []citation {
	var out []citation
	lineOf := func(off int) int { return firstLine + strings.Count(para[:off], "\n") }
	type hit struct {
		start, end int
		c          citation
	}
	hits := make([]hit, 0, 8)
	for _, m := range citeToken.FindAllStringSubmatchIndex(para, -1) {
		tok := para[m[2]:m[3]]
		a, _ := strconv.Atoi(para[m[4]:m[5]])
		b := a
		if m[6] >= 0 {
			b, _ = strconv.Atoi(para[m[6]:m[7]])
		}
		hits = append(hits, hit{m[2], m[1], citation{file: name, token: tok, a: a, b: b, para: para, pos: m[2]}})
	}
	for i, h := range hits {
		c := h.c
		c.where = name + ":" + strconv.Itoa(lineOf(h.start))
		out = append(out, c)
		// Continuations up to the next citation, within three lines.
		end := len(para)
		if i+1 < len(hits) {
			end = hits[i+1].start
		}
		rest := para[h.end:end]
		if nl := nthIndex(rest, '\n', 3); nl >= 0 {
			rest = rest[:nl]
		}
		for _, m := range contToken.FindAllStringSubmatchIndex(rest, -1) {
			a, _ := strconv.Atoi(rest[m[2]:m[3]])
			b := a
			if m[4] >= 0 {
				b, _ = strconv.Atoi(rest[m[4]:m[5]])
			}
			cc := h.c
			cc.a, cc.b = a, b
			cc.where = name + ":" + strconv.Itoa(lineOf(h.end+m[2]))
			out = append(out, cc)
		}
	}
	return out
}

func nthIndex(s string, c byte, n int) int {
	for i := range len(s) {
		if s[i] == c {
			n--
			if n == 0 {
				return i
			}
		}
	}
	return -1
}

// --- resolution ---

// lister names the files of a source at a pin.
type lister func(src, pin string) ([]string, error)

// resolution is where a citation points: its file, or why it is not
// checked (self) or cannot be resolved (err).
type resolution struct {
	k    key
	self bool
	err  error
}

// resolve finds a citation's source file: an alias of its tree file, else
// the files of every source that end in its path, narrowed by the
// paragraph's hints; a path of this repository with no pinned match, or
// with one only where no hint names the source, is this repository's.
func resolve(c citation, aliases map[[2]string]key, files lister, own map[string]bool) resolution {
	if k, ok := aliases[[2]string{c.file, c.token}]; ok {
		return resolution{k: k}
	}
	ownMatch := matchesOwn(c.token, own)
	if own[strings.TrimPrefix(c.token, "./")] {
		return resolution{self: true}
	}
	type cand struct {
		src  *source
		path string
	}
	var cands []cand
	for i := range sources {
		s := &sources[i]
		pin := pinOf(c, s)
		if pin == "" {
			pin = "*"
		}
		// The files at the stated pin; when none matches there, at any
		// pin the lister knows, so a citation at a pin not yet read is
		// still recognised (and then refused for its missing row).
		for _, at := range []string{pin, "*"} {
			list, err := files(s.name, at)
			if err != nil {
				return resolution{err: err}
			}
			n := len(cands)
			for _, p := range list {
				if p == c.token || strings.HasSuffix(p, "/"+c.token) {
					cands = append(cands, cand{s, p})
				}
			}
			if len(cands) > n || at == "*" {
				break
			}
		}
	}
	srcs := map[string]bool{}
	for _, x := range cands {
		srcs[x.src.name] = true
	}
	if len(srcs) > 1 || ownMatch && len(srcs) == 1 {
		// Several sources, or this repository and one source: the
		// paragraph's nearest hint decides.
		hinted := nearestHint(c, srcs, ownMatch)
		if hinted == "" {
			if ownMatch {
				return resolution{self: true}
			}
			// No hint: the first source in the order of sources, which
			// puts matterjs-server, the wire contract, first.
			for _, s := range sources {
				if srcs[s.name] {
					hinted = s.name
					break
				}
			}
		}
		if hinted == "self" {
			return resolution{self: true}
		}
		cands = slices.DeleteFunc(cands, func(x cand) bool { return x.src.name != hinted })
	}
	if len(cands) == 0 {
		if ownMatch || !looksPinned(c) {
			return resolution{self: true}
		}
		return resolution{err: fmt.Errorf("%s is no file of a pinned source the table or the pins know", c.token)}
	}
	if home := cands[0].src.home; home != "" && len(cands) > 1 {
		var at []cand
		for _, x := range cands {
			if strings.HasPrefix(x.path, home) && !strings.Contains(strings.TrimPrefix(x.path, home), "/") {
				at = append(at, x)
			}
		}
		if len(at) == 1 {
			cands = at
		}
	}
	paths := map[string]bool{}
	for _, x := range cands {
		paths[x.path] = true
	}
	if len(paths) > 1 {
		names := keys(paths)
		if len(names) > 4 {
			names = append(names[:4], "…")
		}
		return resolution{err: fmt.Errorf("%s is ambiguous in %s (%d files: %v): name its directory", c.token, cands[0].src.name, len(paths), names)}
	}
	s := cands[0].src
	pin := pinOf(c, s)
	if pin == "" {
		return resolution{err: fmt.Errorf("%s:%d cites %s without a version: state it next to the citation (\"at v1.2.3\")", c.token, c.a, s.name)}
	}
	return resolution{k: key{s.name, pin, cands[0].path}}
}

// looksPinned reports whether an unresolved citation's paragraph names a
// pinned source at all; one that does not is taken for a citation of
// something this guard does not pin (the Supervisor, s6, a local file).
func looksPinned(c citation) bool {
	switch path.Ext(c.token) {
	case ".ts", ".js":
		return true
	}
	for _, s := range sources {
		for _, h := range s.hints {
			if strings.Contains(c.para, h) {
				return true
			}
		}
	}
	return false
}

func matchesOwn(token string, own map[string]bool) bool {
	token = strings.TrimPrefix(token, "./")
	for p := range own {
		if p == token || strings.HasSuffix(p, "/"+token) {
			return true
		}
	}
	return false
}

// nearestHint is the source among srcs (or "self", when self is allowed:
// a path of this repository named as such) whose hint stands nearest to
// the citation in its paragraph; "" when none is named.
func nearestHint(c citation, srcs map[string]bool, self bool) string {
	best, bestDist := "", -1
	consider := func(name string, words []string) {
		for _, w := range words {
			for off := 0; ; {
				i := strings.Index(c.para[off:], w)
				if i < 0 {
					break
				}
				i += off
				off = i + len(w)
				// "go-fabric" inside "go-fabric-ui" or "go-fabric-server"
				// is not go-fabric.
				if name == "go-fabric" && off < len(c.para) && c.para[off] == '-' {
					continue
				}
				d := abs(i - c.pos)
				if bestDist < 0 || d < bestDist {
					best, bestDist = name, d
				}
			}
		}
	}
	for _, s := range sources {
		if srcs[s.name] {
			consider(s.name, s.hints)
		}
	}
	if self {
		consider("self", []string{"go-fabric-server", "this repository", "internal/", "controllerapi/", "bridgeapi/", "protocol/"})
	}
	return best
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// listSeparator is what may stand between two citations of one list: the
// rest of the first one's range list, commas, "and", backticks, comment
// marks and white space.
var listSeparator = regexp.MustCompile("^(?:[\\s,`/]|and|:\\d+(?:-\\d+)?)*$")

// afterReach is how far after a citation its "at <pin>" is looked for.
const afterReach = 120

// pinOf is the pin the citation's paragraph states for s: the first
// version token after the citation within afterReach bytes (the tree's
// form "file:line at v0.32.0"), else the nearest one before it, else the
// nearest after; else s's default. Nothing after the next citation of
// the paragraph is read: its "at <pin>" is its own, so a citation that
// lost its version does not borrow the next one's —
// unless the two are a list ("a.go:1-2, b.go:3 at v0.32.0", only commas,
// "and", backticks and comment marks between them), whose version is the
// list's.
func pinOf(c citation, s *source) string {
	end := len(c.para)
	for from := c.pos; ; {
		m := citeToken.FindStringSubmatchIndex(c.para[from:])
		if m == nil {
			break
		}
		start := from + m[2] // the next citation's path
		if from == c.pos {   // the citation itself
			from += m[1]
			continue
		}
		if !listSeparator.MatchString(c.para[from:start]) {
			end = start
			break
		}
		from += m[1]
	}
	after, before, far := "", "", ""
	beforeDist, farDist := -1, -1
	for _, m := range s.version.FindAllStringIndex(c.para[:end], -1) {
		v := c.para[m[0]:m[1]]
		if !strings.HasPrefix(v, "v") && !strings.ContainsAny(v, "abcdef.") {
			continue // a number, not a commit
		}
		if s.name != "matterjs-server" && strings.HasPrefix(v, "8e5c5ea4") {
			continue // matterjs-server's pin, not this source's
		}
		switch d := m[0] - c.pos; {
		case d > 0 && d <= afterReach && after == "":
			after = v
		case d < 0 && (beforeDist < 0 || -d < beforeDist):
			before, beforeDist = v, -d
		case d > 0 && (farDist < 0 || d < farDist):
			far, farDist = v, d
		}
	}
	for _, v := range []string{after, before, far} {
		if v != "" {
			return v
		}
	}
	return s.def
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// --- check ---

// indexLister lists the files the table records, at any pin when pin is
// "*" (no version stated: the source is still recognised, and the
// citation refused for its missing version).
func indexLister(t *tableData) lister {
	return func(src, pin string) ([]string, error) {
		var out []string
		for k := range t.files {
			if k.src == src && (pin == "*" || k.pin == pin) {
				out = append(out, k.path)
			}
		}
		return out, nil
	}
}

func ownFiles() (map[string]bool, error) {
	files, err := tracked()
	if err != nil {
		return nil, err
	}
	own := make(map[string]bool, len(files))
	for _, f := range files {
		own[f] = true
	}
	return own, nil
}

// check holds the citations against the table; it returns the refusals.
func check(t *tableData, cites []citation) ([]string, error) {
	own, err := ownFiles()
	if err != nil {
		return nil, err
	}
	return checkWith(t, cites, own), nil
}

func checkWith(t *tableData, cites []citation, own map[string]bool) []string {
	var problems []string
	list := indexLister(t)
	for _, c := range cites {
		r := resolve(c, t.aliases, list, own)
		switch {
		case r.self:
			continue
		case r.err != nil:
			problems = append(problems, fmt.Sprintf("%s: %v", c.where, r.err))
			continue
		}
		n, ok := t.files[r.k]
		if !ok {
			problems = append(problems, fmt.Sprintf("%s: %s:%s is not in the table", c.where, r.k, rng(c)))
			continue
		}
		if c.a < 1 || c.b < c.a || c.b > n {
			problems = append(problems, fmt.Sprintf("%s: %s:%s is past the file's %d lines", c.where, r.k, rng(c), n))
			continue
		}
		if _, ok := t.cites[r.k.String()+":"+rng(c)]; !ok {
			problems = append(problems, fmt.Sprintf("%s: %s:%s is not in the table", c.where, r.k, rng(c)))
		}
	}
	return problems
}

func rng(c citation) string { return strconv.Itoa(c.a) + "-" + strconv.Itoa(c.b) }

// --- the pins ---

// pinned reads the sources at their pins, from the module cache and the
// clones beside the repository.
type pinned struct {
	gomodcache string
	// latest is each source's pin for recognising its files when no
	// version is stated: go-fabric's and go-fabric-ui's from the build
	// list (`go list -m`), the clones' heads.
	latest map[string]string
	lists  map[string][]string
}

// goModules are the modules whose pins come from the build list, by
// source name.
var goModules = map[string]string{"go-fabric": "thingfabric.dev/go-fabric", "go-fabric-ui": "thingfabric.dev/go-fabric-ui"}

func newPinned() (*pinned, error) {
	out, err := exec.CommandContext(context.Background(), "go", "env", "GOMODCACHE").Output()
	if err != nil {
		return nil, fmt.Errorf("go env GOMODCACHE: %w", err)
	}
	latest, err := modulePins()
	if err != nil {
		return nil, err
	}
	return &pinned{gomodcache: strings.TrimSpace(string(out)), latest: latest, lists: map[string][]string{}}, nil
}

// modulePins reads go-fabric's and go-fabric-ui's versions from the build
// list, so a family lift moves them with go.mod: a constant here would stay
// at the old pin, and an unversioned citation of a file new at the lift be
// refused for the wrong reason.
func modulePins() (map[string]string, error) {
	latest := map[string]string{"matter.js": "HEAD", "connectedhomeip": "HEAD"}
	for src, mod := range goModules {
		out, err := exec.CommandContext(context.Background(), "go", "list", "-m", "-f", "{{.Version}}", mod).Output() //nolint:gosec // a fixed module path
		if err != nil {
			return nil, fmt.Errorf("go list -m %s: %w", mod, err)
		}
		v := strings.TrimSpace(string(out))
		if v == "" {
			return nil, fmt.Errorf("go list -m %s: no version", mod)
		}
		latest[src] = v
	}
	return latest, nil
}

func (p *pinned) clone(src string) string {
	switch src {
	case "matterjs-server":
		return "../matterjs-server"
	case "core":
		return "../core"
	case "matter.js":
		return "../matter.js"
	case "connectedhomeip":
		return "../connectedhomeip"
	case "go-fabric":
		return "../go-fabric"
	case "go-fabric-ui":
		return "../go-fabric-ui"
	}
	return ""
}

func (p *pinned) module(src, pin string) string {
	switch src {
	case "go-fabric":
		return filepath.Join(p.gomodcache, "thingfabric.dev", "go-fabric@"+pin)
	case "go-fabric-ui":
		return filepath.Join(p.gomodcache, "thingfabric.dev", "go-fabric-ui@"+pin)
	case "coder-websocket":
		return filepath.Join(p.gomodcache, "github.com", "coder", "websocket@"+pin)
	}
	return ""
}

func (p *pinned) files(src, pin string) ([]string, error) {
	if pin == "*" {
		pin = p.latest[src]
		if pin == "" {
			pin = sourceByName(src).def
		}
	}
	id := src + "@" + pin
	if l, ok := p.lists[id]; ok {
		return l, nil
	}
	var list []string
	if dir := p.module(src, pin); dir != "" && isDir(dir) {
		err := filepath.WalkDir(dir, func(f string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, _ := filepath.Rel(dir, f)
			list = append(list, filepath.ToSlash(rel))
			return nil
		})
		if err != nil {
			return nil, err
		}
	} else if repo := p.clone(src); repo != "" && isDir(repo) {
		out, err := exec.CommandContext(context.Background(), "git", "-C", repo, "ls-tree", "-r", "--name-only", pin).Output() //nolint:gosec // a clone and a pin of the sources
		if err != nil {
			list = nil // the pin is not in the clone: no files there
		} else {
			list = strings.Fields(string(out))
		}
	}
	p.lists[id] = list
	return list, nil
}

func (p *pinned) read(k key) ([]byte, error) {
	if dir := p.module(k.src, k.pin); dir != "" && isDir(dir) {
		return os.ReadFile(filepath.Join(dir, filepath.FromSlash(k.path))) //nolint:gosec // a pinned source's file
	}
	repo := p.clone(k.src)
	if repo == "" || !isDir(repo) {
		return nil, fmt.Errorf("%s: no module cache and no clone of %s", k, k.src)
	}
	out, err := exec.CommandContext(context.Background(), "git", "-C", repo, "show", k.pin+":"+k.path).Output() //nolint:gosec // a pinned source's file
	if err != nil {
		return nil, fmt.Errorf("git -C %s show %s:%s: %w", repo, k.pin, k.path, err)
	}
	return out, nil
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// hashLines hashes lines a..b of content (1-based), and returns the
// content's line count.
func hashLines(content []byte, a, b int) (hash string, n int) {
	lines := strings.Split(strings.TrimSuffix(string(content), "\n"), "\n")
	if b > len(lines) || a < 1 {
		return "", len(lines)
	}
	h := sha256.Sum256([]byte(strings.Join(lines[a-1:b], "\n")))
	return hex.EncodeToString(h[:8]), len(lines)
}

// --- update and verify ---

func updateTable(t *tableData, cites []citation) error {
	p, err := newPinned()
	if err != nil {
		return err
	}
	own, err := ownFiles()
	if err != nil {
		return err
	}
	next := &tableData{files: map[key]int{}, cites: map[string]string{}, aliases: t.aliases}
	contents := map[key][]byte{}
	var problems []string
	for _, c := range cites {
		r := resolve(c, t.aliases, p.files, own)
		switch {
		case r.self:
			continue
		case r.err != nil:
			problems = append(problems, fmt.Sprintf("%s: %v", c.where, r.err))
			continue
		}
		content, ok := contents[r.k]
		if !ok {
			if content, err = p.read(r.k); err != nil {
				problems = append(problems, fmt.Sprintf("%s: %v", c.where, err))
				continue
			}
			contents[r.k] = content
		}
		h, n := hashLines(content, c.a, c.b)
		next.files[r.k] = n
		if h == "" {
			problems = append(problems, fmt.Sprintf("%s: %s:%s is past the file's %d lines", c.where, r.k, rng(c), n))
			continue
		}
		next.cites[r.k.String()+":"+rng(c)] = h
	}
	for _, a := range t.aliases {
		if _, ok := next.files[a]; !ok {
			if content, err := p.read(a); err == nil {
				_, next.files[a] = hashLines(content, 1, 1)
			}
		}
	}
	for _, pr := range problems {
		fmt.Println(pr)
	}
	if err := writeTable(table, next); err != nil {
		return err
	}
	fmt.Printf("citecheck: %d files, %d ranges written; %d citations not resolved\n", len(next.files), len(next.cites), len(problems))
	if len(problems) > 0 {
		return fmt.Errorf("%d citations not resolved", len(problems))
	}
	return nil
}

func verifyTable(t *tableData) error {
	p, err := newPinned()
	if err != nil {
		return err
	}
	bad := 0
	for row, want := range t.cites {
		i := strings.LastIndexByte(row, ':')
		at := strings.IndexByte(row, '@')
		colon := at + strings.IndexByte(row[at:], ':')
		k := key{row[:at], row[at+1 : colon], row[colon+1 : i]}
		a, b, _ := strings.Cut(row[i+1:], "-")
		ai, _ := strconv.Atoi(a)
		bi, _ := strconv.Atoi(b)
		content, err := p.read(k)
		if err != nil {
			return err
		}
		if got, _ := hashLines(content, ai, bi); got != want {
			fmt.Printf("%s: the cited lines changed (%s, recorded %s)\n", row, got, want)
			bad++
		}
	}
	if bad > 0 {
		return fmt.Errorf("%d rows changed at their pins", bad)
	}
	fmt.Printf("citecheck: %d rows hold at their pins\n", len(t.cites))
	return nil
}

// --- the table ---

func readTable(name string) (*tableData, error) {
	t := &tableData{files: map[key]int{}, cites: map[string]string{}, aliases: map[[2]string]key{}}
	f, err := os.Open(name) //nolint:gosec // the committed table
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return t, nil
		}
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return t, parseTable(f, t)
}

func parseKey(s string) (key, bool) {
	at := strings.IndexByte(s, '@')
	if at < 0 {
		return key{}, false
	}
	colon := strings.IndexByte(s[at:], ':')
	if colon < 0 {
		return key{}, false
	}
	return key{s[:at], s[at+1 : at+colon], s[at+colon+1:]}, true
}

func parseTable(r io.Reader, t *tableData) error {
	sc := bufio.NewScanner(r)
	n := 0
	for sc.Scan() {
		n++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Fields(line)
		bad := fmt.Errorf("%s:%d: %q", table, n, line)
		switch {
		case f[0] == "file" && len(f) == 3:
			k, ok := parseKey(f[1])
			lines, err := strconv.Atoi(f[2])
			if !ok || err != nil {
				return bad
			}
			t.files[k] = lines
		case f[0] == "cite" && len(f) == 3:
			t.cites[f[1]] = f[2]
		case f[0] == "alias" && len(f) == 4:
			k, ok := parseKey(f[3])
			if !ok {
				return bad
			}
			t.aliases[[2]string{f[1], f[2]}] = k
		default:
			return bad
		}
	}
	return sc.Err()
}

func writeTable(name string, t *tableData) error {
	var b strings.Builder
	b.WriteString(`# The citations of pinned sources in the tracked tree (script/citecheck):
# "file <source>@<pin>:<path> <lines>", "cite <source>@<pin>:<path>:<a>-<b>
# <hash of the cited lines>" and "alias <tree file> <shorthand>
# <source>@<pin>:<path>" (a legend the tree file defines). Written by
# go run ./script/citecheck -update; aliases are kept as written.
`)
	aliases := make([]string, 0, len(t.aliases))
	for k, v := range t.aliases {
		aliases = append(aliases, "alias "+k[0]+" "+k[1]+" "+v.String())
	}
	sort.Strings(aliases)
	for _, a := range aliases {
		b.WriteString(a + "\n")
	}
	files := make([]string, 0, len(t.files))
	for k, n := range t.files {
		files = append(files, "file "+k.String()+" "+strconv.Itoa(n))
	}
	sort.Strings(files)
	for _, f := range files {
		b.WriteString(f + "\n")
	}
	cites := make([]string, 0, len(t.cites))
	for k, h := range t.cites {
		cites = append(cites, "cite "+k+" "+h)
	}
	sort.Strings(cites)
	for _, c := range cites {
		b.WriteString(c + "\n")
	}
	return os.WriteFile(name, []byte(b.String()), 0o644) //nolint:gosec // the committed table
}
