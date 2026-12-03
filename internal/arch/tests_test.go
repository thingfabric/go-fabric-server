// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package arch

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Guards on the tests themselves: classes of test defect the reviews
// found once and that no test of the code would catch coming back.

// sleepGuarded are the packages whose tests TestNoSleepAfterClose reads:
// the two halves and the daemon, whose tests close a client and go on.
var sleepGuarded = []string{"controllerapi", "bridgeapi", "internal/daemon"}

// TestNoSleepAfterClose (SR-P3-test-08): no test sleeps a fixed time
// right after a Close and then relies on what the close did. A half drops
// a closed client asynchronously (its read loop ends after the client's
// Close returns), so a fixed sleep is a race a slower runner loses
// (b48114f fixed two such sites). The test waits for a condition instead:
// a retried dial (redialBridge) or a poll with a deadline (waitUntil).
func TestNoSleepAfterClose(t *testing.T) {
	root := filepath.Join("..", "..")
	read := 0
	for _, dir := range sleepGuarded {
		files, err := filepath.Glob(filepath.Join(root, dir, "*_test.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range files {
			read++
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, name, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			for _, pos := range sleepsAfterClose(f) {
				t.Errorf("%s: time.Sleep right after a Close: wait for a condition instead (redialBridge, waitUntil)", fset.Position(pos))
			}
		}
	}
	if read == 0 {
		t.Fatal("read no test file: the root is wrong")
	}
}

// TestSleepAfterCloseFound holds the guard itself: the shapes it must
// find, it finds, and a sleep elsewhere is no finding.
func TestSleepAfterCloseFound(t *testing.T) {
	for src, want := range map[string]int{
		`e.host.Close(); time.Sleep(50 * time.Millisecond)`:               1,
		`_ = e.host.Close(); time.Sleep(time.Second)`:                     1,
		`if x { c.Close(); time.Sleep(1) }`:                               1,
		`switch { case x: c.Close(); time.Sleep(1) }`:                     1,
		`c.Close(); waitUntil(t, time.Second, f, "gone")`:                 0,
		`time.Sleep(1); c.Close()`:                                        0,
		`for !cond() { time.Sleep(5 * time.Millisecond) }; c.Close()`:     0,
		`c.Close(); x := 1; time.Sleep(1)`:                                0,
		`c.CloseNow(); time.Sleep(1)`:                                     0,
		`func() { c.Close(); time.Sleep(1) }()`:                           1,
		`select { case <-done: c.Close(); time.Sleep(1); default: }`:      1,
		`go func() { defer c.Close(); time.Sleep(1) }()`:                  0,
		`err := c.Close(); time.Sleep(1)`:                                 1,
		`if err := c.Close(); err != nil { t.Fatal(err) }; time.Sleep(1)`: 0,
	} {
		f, err := parser.ParseFile(token.NewFileSet(), "x_test.go", "package x\nfunc f() {\n"+src+"\n}\n", 0)
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		if got := len(sleepsAfterClose(f)); got != want {
			t.Errorf("%s: %d findings, want %d", src, got, want)
		}
	}
}

// sleepsAfterClose are the time.Sleep statements of f that directly
// follow a statement calling a Close method (x.Close() or _ = x.Close(),
// or err := x.Close()), in any statement list.
func sleepsAfterClose(f *ast.File) []token.Pos {
	var out []token.Pos
	ast.Inspect(f, func(n ast.Node) bool {
		var list []ast.Stmt
		switch b := n.(type) {
		case *ast.BlockStmt:
			list = b.List
		case *ast.CaseClause:
			list = b.Body
		case *ast.CommClause:
			list = b.Body
		default:
			return true
		}
		for i := 1; i < len(list); i++ {
			if callsClose(list[i-1]) && isCall(stmtCall(list[i]), "time", "Sleep") {
				out = append(out, list[i].Pos())
			}
		}
		return true
	})
	return out
}

// callsClose reports whether s is a call of a method named Close, as an
// expression statement or the right side of an assignment.
func callsClose(s ast.Stmt) bool {
	call := stmtCall(s)
	if call == nil {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "Close"
}

// stmtCall is the call s makes as an expression statement or as the one
// right side of an assignment; nil otherwise.
func stmtCall(s ast.Stmt) *ast.CallExpr {
	var e ast.Expr
	switch s := s.(type) {
	case *ast.ExprStmt:
		e = s.X
	case *ast.AssignStmt:
		if len(s.Rhs) != 1 {
			return nil
		}
		e = s.Rhs[0]
	default:
		return nil
	}
	call, _ := e.(*ast.CallExpr)
	return call
}

// isCall reports whether call is pkg.name(…).
func isCall(call *ast.CallExpr, pkg, name string) bool {
	if call == nil {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != name {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == pkg
}

// fuzzLine is one target of the Makefile's fuzz-smoke recipe:
// -fuzz '^FuzzName$$' … ./dir/.
var fuzzLine = regexp.MustCompile(`-fuzz '\^(Fuzz\w+)\$\$' .* \./([\w/]+)/\s*$`)

// TestFuzzSmokeListsEveryTarget (SR-P3-test-12; decision 14: every fuzz
// target joins make fuzz-smoke): the Makefile's fuzz-smoke recipe runs
// exactly the Fuzz functions of the tree, each in its package. A new
// target not added to the list would run only its seeds.
func TestFuzzSmokeListsEveryTarget(t *testing.T) {
	root := filepath.Join("..", "..")
	var tree []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); name == "testdata" || strings.HasPrefix(name, ".") && path != root {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, filepath.Dir(path))
		for _, decl := range f.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && strings.HasPrefix(fn.Name.Name, "Fuzz") {
				tree = append(tree, filepath.ToSlash(rel)+" "+fn.Name.Name)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	mk, err := os.ReadFile(filepath.Join(root, "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	listed := fuzzSmokeTargets(string(mk))
	slices.Sort(tree)
	slices.Sort(listed)
	if len(tree) == 0 || len(listed) == 0 {
		t.Fatalf("%d targets in the tree, %d in the Makefile: the reader is wrong", len(tree), len(listed))
	}
	for _, x := range tree {
		if !slices.Contains(listed, x) {
			t.Errorf("fuzz target %s is not in make fuzz-smoke", x)
		}
	}
	for _, x := range listed {
		if !slices.Contains(tree, x) {
			t.Errorf("make fuzz-smoke runs %s, which the tree does not have", x)
		}
	}
}

// fuzzSmokeTargets are the "dir Name" targets of the fuzz-smoke recipe in
// the Makefile mk.
func fuzzSmokeTargets(mk string) []string {
	var out []string
	in := false
	for _, line := range strings.Split(mk, "\n") {
		switch {
		case strings.HasPrefix(line, "fuzz-smoke:"):
			in = true
			continue
		case in && !strings.HasPrefix(line, "\t"):
			in = false
		}
		if m := fuzzLine.FindStringSubmatch(line); in && m != nil {
			out = append(out, m[2]+" "+m[1])
		}
	}
	return out
}
