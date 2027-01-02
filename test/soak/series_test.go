// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package soak

import (
	"bytes"
	"cmp"
	"fmt"
	"math"
	"os"
	"runtime"
	"runtime/pprof"
	"slices"
	"strings"
	"testing"
	"time"
)

// points is how many measuring points a cycle has after its warm-up. rises
// compares them in pairs, so the number is a multiple of two, three pairs at
// least.
const points = 6

// point is the process at one moment, everything idle.
type point struct {
	cycles     int // done so far
	goroutines int // all of them, go-fabric's included
	files      int // open files
	heapKiB    float64
	rows       int // of every table of both databases
	dbKiB      int // both database files
	walKiB     int // both -wal files
}

func (p point) String() string {
	return fmt.Sprintf("%7d cycles  %4d goroutines  %3d files  heap %9.1f KiB  %5d rows  db %5d KiB  wal %5d KiB",
		p.cycles, p.goroutines, p.files, p.heapKiB, p.rows, p.dbKiB, p.walKiB)
}

// limits are what a cycle may keep.
type limits struct {
	// heapPerCycleKiB is growth that is known and has its reason at the
	// cycle; 0 is none.
	heapPerCycleKiB float64
	// heapNoiseKiB replaces the constant of that name where it is not 0.
	heapNoiseKiB int
	// heapUnsettled: the warm-up ended before the cycle's bounded stores had
	// filled, so the heap and the database file are still on their way up and
	// are not judged.
	heapUnsettled bool
}

// The limits below are from runs of both forms: on Linux with four processors
// and intervals of three minutes, and on a Mac with 14 and intervals of five
// seconds.
const (
	// heapNoiseKiB is what the heap of a cycle that keeps nothing may seem to
	// grow by over the series. In the long form it was 25 KiB at most; in the
	// short form, where the whole process is young and its pools still fill,
	// 145 KiB.
	heapNoiseKiB = 256
	// maxWALKiB is twice what SQLite lets the -wal grow to before it copies it
	// into the database and starts anew: 4124 KiB at most. Beyond it
	// something keeps SQLite from doing so.
	maxWALKiB = 8192
)

// judge names what series shows to grow. One high point is no finding:
// goroutines, files, rows and the database must rise from pair to pair of
// points, the heap by the median of the slopes, and the -wal must be past its
// size at both of the last two.
func judge(series []point, l limits) []string {
	var found []string
	count := func(what string, of func(point) int) {
		v := make([]int, len(series))
		for i, p := range series {
			v[i] = of(p)
		}
		if rises(v) {
			found = append(found, fmt.Sprintf("%s: %v", what, v))
		}
	}
	count("goroutines", func(p point) int { return p.goroutines })
	count("open files", func(p point) int { return p.files })
	count("database rows", func(p point) int { return p.rows })
	if !l.heapUnsettled {
		count("database KiB", func(p point) int { return p.dbKiB })
		cycles := float64(series[len(series)-1].cycles - series[0].cycles)
		slope := heapSlope(series)
		noise := cmp.Or(l.heapNoiseKiB, heapNoiseKiB)
		if slope*cycles > l.heapPerCycleKiB*cycles+float64(noise) {
			found = append(found, fmt.Sprintf("heap: %.3f KiB a cycle over %.0f cycles, %.3f allowed and %d KiB of noise",
				slope, cycles, l.heapPerCycleKiB, noise))
		}
		// An allowance that outlives its reason hides the next leak.
		if l.heapPerCycleKiB > 0 && slope < l.heapPerCycleKiB/2 {
			found = append(found, fmt.Sprintf("heap: %.3f KiB a cycle, %.3f allowed: what the allowance was for is gone, lower it",
				slope, l.heapPerCycleKiB))
		}
	}
	if last := series[len(series)-2:]; min(last[0].walKiB, last[1].walKiB) > maxWALKiB {
		found = append(found, fmt.Sprintf("-wal: %d and %d KiB, %d at most", last[0].walKiB, last[1].walKiB, maxWALKiB))
	}
	return found
}

// rises reports whether every pair of values lies above the pair before it.
// A single step, as a row written once an hour, leaves two pairs level.
func rises(v []int) bool {
	for i := 2; i+1 < len(v); i += 2 {
		if min(v[i], v[i+1]) <= max(v[i-2], v[i-1]) {
			return false
		}
	}
	return true
}

// heapSlope is the median of the slopes between any two points, in KiB a
// cycle: a point that lies apart does not move it, as a line through the first
// and the last would.
func heapSlope(series []point) float64 {
	var s []float64
	for i, a := range series {
		for _, b := range series[i+1:] {
			s = append(s, (b.heapKiB-a.heapKiB)/float64(b.cycles-a.cycles))
		}
	}
	slices.Sort(s)
	return (s[(len(s)-1)/2] + s[len(s)/2]) / 2
}

// measure waits until the process is idle and takes a point. idle is the
// number of goroutines at the first point, 0 before it.
func (e *env) measure(cycles, idle int) point {
	e.t.Helper()
	// What a cycle left running ends by itself: the count has to stand still
	// for three seconds, and a count above the first point's gets 20.
	n, since := runtime.NumGoroutine(), time.Now()
	for start := since; time.Since(start) < 20*time.Second && (time.Since(since) < 3*time.Second || idle > 0 && n > idle); {
		time.Sleep(50 * time.Millisecond)
		if now := runtime.NumGoroutine(); now != n {
			n, since = now, time.Now()
		}
	}
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	files, err := os.ReadDir("/dev/fd")
	if err != nil {
		e.t.Fatalf("the open files are not measurable on %s: %v", runtime.GOOS, err)
	}
	p := point{cycles: cycles, goroutines: n, files: len(files), heapKiB: float64(m.HeapAlloc) / 1024}
	for _, db := range e.dbs {
		var seq int
		var name, file string
		e.must(db.QueryRow(`PRAGMA database_list`).Scan(&seq, &name, &file))
		for _, table := range e.tables(db) {
			var rows int
			e.must(db.QueryRow(`SELECT count(*) FROM "` + table + `"`).Scan(&rows))
			p.rows += rows
		}
		p.dbKiB += sizeKiB(e.t, file)
		p.walKiB += sizeKiB(e.t, file+"-wal")
	}
	return p
}

func sizeKiB(t *testing.T, file string) int {
	t.Helper()
	fi, err := os.Stat(file)
	if os.IsNotExist(err) { // a database without a -wal
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return int(fi.Size() / 1024)
}

// profileRate is the heap profile's while a cycle runs: fine enough to show
// what grew by some ten KiB.
const profileRate = 4096

// heapByStack is the live heap in bytes by the stack that allocated it, the
// profile's samples scaled to what they stand for.
func heapByStack() map[[32]uintptr]float64 {
	var records []runtime.MemProfileRecord
	for n, ok := runtime.MemProfile(nil, false); !ok; {
		records = make([]runtime.MemProfileRecord, n+50)
		n, ok = runtime.MemProfile(records, false)
		records = records[:min(n, len(records))]
	}
	out := make(map[[32]uintptr]float64, len(records))
	for i := range records {
		r := &records[i]
		if live := r.InUseObjects(); live > 0 {
			size := float64(r.InUseBytes()) / float64(live)
			out[r.Stack0] += float64(r.InUseBytes()) / (1 - math.Exp(-size/profileRate))
		}
	}
	return out
}

// heapGrowth names the five stacks whose live heap grew most since before.
func heapGrowth(before map[[32]uintptr]float64) string {
	type growth struct {
		stack [32]uintptr
		bytes float64
	}
	now := heapByStack()
	all := make([]growth, 0, len(now))
	for stack, b := range now {
		all = append(all, growth{stack, b - before[stack]})
	}
	slices.SortFunc(all, func(a, b growth) int { return cmp.Compare(b.bytes, a.bytes) })
	var out strings.Builder
	for i := range min(5, len(all)) {
		g := &all[i]
		fmt.Fprintf(&out, "%+.0f KiB\n", g.bytes/1024)
		frames := runtime.CallersFrames(slices.DeleteFunc(g.stack[:], func(pc uintptr) bool { return pc == 0 }))
		for more := true; more; {
			var f runtime.Frame
			f, more = frames.Next()
			fmt.Fprintf(&out, "\t%s %s:%d\n", f.Function, f.File, f.Line)
		}
	}
	return out.String()
}

// goroutines are the process's goroutines, equal ones counted together.
func goroutines() string {
	var b bytes.Buffer
	_ = pprof.Lookup("goroutine").WriteTo(&b, 1)
	return b.String()
}

// TestJudge: what a leak looks like is found, what an idle process shows is
// not.
func TestJudge(t *testing.T) {
	flat := func() []point {
		s := make([]point, points)
		for i := range s {
			s[i] = point{cycles: 50 + 1000*i, goroutines: 30, files: 15, heapKiB: 5000, rows: 100, dbKiB: 400, walKiB: 4067}
		}
		return s
	}
	for name, c := range map[string]struct {
		edit   func(i int, p *point)
		limits limits
		want   string
	}{
		"flat":                         {edit: func(int, *point) {}},
		"a goroutine in some cycles":   {edit: func(i int, p *point) { p.goroutines += i }, want: "goroutines"},
		"a file in some cycles":        {edit: func(i int, p *point) { p.files += i }, want: "open files"},
		"rows that stay":               {edit: func(i int, p *point) { p.rows += i }, want: "database rows"},
		"a database that grows":        {edit: func(i int, p *point) { p.dbKiB += 4 * i }, want: "database KiB"},
		"a goroutine late at one":      {edit: func(i int, p *point) { p.goroutines += i / 5 }},
		"a row written once":           {edit: func(i int, p *point) { p.rows += min(1, i/3) }},
		"heap that stays":              {edit: func(i int, p *point) { p.heapKiB += 100 * float64(i) }, want: "heap"},
		"a heap sample apart":          {edit: func(i int, p *point) { p.heapKiB += 5000 * float64(i/5) }},
		"a heap that falls once":       {edit: func(i int, p *point) { p.heapKiB -= 500 * float64(min(1, i/4)) }},
		"heap not settled":             {edit: func(i int, p *point) { p.heapKiB += 900 * float64(i); p.dbKiB += i }, limits: limits{heapUnsettled: true}},
		"goroutines, heap not settled": {edit: func(i int, p *point) { p.goroutines += i }, limits: limits{heapUnsettled: true}, want: "goroutines"},
		"heap within the allowance":    {edit: func(i int, p *point) { p.heapKiB += 1000 * float64(i) }, limits: limits{heapPerCycleKiB: 1.1}},
		"heap beyond the allowance":    {edit: func(i int, p *point) { p.heapKiB += 1500 * float64(i) }, limits: limits{heapPerCycleKiB: 1.1}, want: "heap"},
		"an allowance without need":    {edit: func(int, *point) {}, limits: limits{heapPerCycleKiB: 1.1}, want: "lower it"},
		"one large -wal":               {edit: func(i int, p *point) { p.walKiB += 9000 * (i / 5) }},
		"a -wal without a checkpoint":  {edit: func(i int, p *point) { p.walKiB += 3000 * i }, want: "-wal"},
	} {
		t.Run(name, func(t *testing.T) {
			s := flat()
			for i := range s {
				c.edit(i, &s[i])
			}
			got := judge(s, c.limits)
			if c.want == "" && len(got) != 0 || c.want != "" && (len(got) != 1 || !strings.Contains(got[0], c.want)) {
				t.Errorf("found %q, want %q", got, c.want)
			}
		})
	}
}
