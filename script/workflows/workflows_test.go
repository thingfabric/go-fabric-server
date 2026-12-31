// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

// Package workflows holds rules of .github/workflows that the workflow
// linters (make workflow-lint) cannot know.
package workflows

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// read is a file of the repository, by its path from the root.
func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(path)))
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(b), "\r\n", "\n")
}

var (
	mergeStep = regexp.MustCompile(`(?m)^        if: >-\n((?:          .*\n)+)        run: gh pr merge --auto --squash "\$PR_URL"$`)
	listed    = regexp.MustCompile(`^contains\(fromJSON\('(\[[^']*\])'\), steps\.meta\.outputs\.(package-ecosystem|update-type)\)$`)
	excluded  = regexp.MustCompile(`^!contains\(steps\.meta\.outputs\.dependency-names, '([^']+)'\)$`)
)

// autoMerge is the condition of the step that queues a pull request: every
// clause has to hold.
type autoMerge struct {
	lists    map[string][]string // the values an output of fetch-metadata may have
	excluded []string            // no dependency's name contains one of these
}

func readAutoMerge(t *testing.T) autoMerge {
	t.Helper()
	src := read(t, ".github/workflows/dependabot-auto-merge.yml")
	if n := strings.Count(src, "gh pr merge"); n != 1 {
		t.Fatalf("%d merge commands, want the one with the condition", n)
	}
	m := mergeStep.FindStringSubmatch(src)
	if m == nil {
		t.Fatal("the merge step has no condition this test reads")
	}
	rule := autoMerge{lists: map[string][]string{}}
	for clause := range strings.SplitSeq(strings.Join(strings.Fields(m[1]), " "), " && ") {
		if l := listed.FindStringSubmatch(clause); len(l) == 3 && rule.lists[l[2]] == nil {
			var values []string
			if err := json.Unmarshal([]byte(l[1]), &values); err != nil {
				t.Fatalf("%s: %v", clause, err)
			}
			rule.lists[l[2]] = values
			continue
		}
		if x := excluded.FindStringSubmatch(clause); len(x) == 2 {
			rule.excluded = append(rule.excluded, x[1])
			continue
		}
		t.Fatalf("a clause this test does not read: %s", clause)
	}
	return rule
}

func (r autoMerge) queues(ecosystem, update, names string) bool {
	return slices.Contains(r.lists["package-ecosystem"], ecosystem) &&
		slices.Contains(r.lists["update-type"], update) &&
		!slices.ContainsFunc(r.excluded, func(x string) bool { return strings.Contains(names, x) })
}

// TestAutoMergeRule: a minor or patch update of Go modules is queued, an
// action's or a base image's never, the family's never, and
// neither is one whose update type or ecosystem is unknown.
func TestAutoMergeRule(t *testing.T) {
	rule := readAutoMerge(t)
	for _, c := range []struct {
		ecosystem, update, names string
		want                     bool
	}{
		{"go_modules", "minor", "example.org/m", true},
		{"go_modules", "patch", "example.org/m", true},
		{"github_actions", "minor", "actions/checkout", false},
		{"github_actions", "patch", "actions/checkout", false},
		{"docker", "minor", "golang", false},
		{"docker", "patch", "golang", false},
		{"go_modules", "major", "example.org/m", false},
		{"docker", "major", "golang", false},
		{"go_modules", "", "example.org/m", false},
		{"docker", "", "golang", false},
		{"github_actions", "", "actions/checkout", false},
		{"", "patch", "example.org/m", false},
		{"go_modules", "patch", "thingfabric.dev/go-fabric-ui", false},
		{"go_modules", "minor", "example.org/m, thingfabric.dev/go-fabric", false},
	} {
		update := c.update
		if update != "" {
			update = "version-update:semver-" + update
		}
		if got := rule.queues(c.ecosystem, update, c.names); got != c.want {
			t.Errorf("%s, update type %q, of %q: queued %t, want %t", c.ecosystem, update, c.names, got, c.want)
		}
	}
}
