// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

// Package soak holds the test that looks for what the server keeps: memory,
// goroutines, open files and database rows that a cycle leaves behind and that
// a user would meet after months. `make soak` runs it, nightly.yml every night;
// without FABRIC_SERVER_SOAK it is skipped.
package soak

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/controllerapi"
)

const (
	// intervalEnv is how long a cycle repeats between two measuring points.
	intervalEnv = "FABRIC_SERVER_SOAK"
	// processEnv marks the process that runs one cycle.
	processEnv = "FABRIC_SERVER_SOAK_PROCESS"
)

// keysPerCycle is how many devices bridge-new-keys declares and forgets.
const keysPerCycle = 5

// cycle is something that happens again and again in an installation and
// leaves the server as it was.
type cycle struct {
	// warm is how often it runs before the first measuring point.
	warm   int
	allow  float64 // limits.heapPerCycleKiB
	noise  int     // limits.heapNoiseKiB
	server controllerapi.Options
	// setup prepares e and returns one cycle, the i-th.
	setup func(e *env) func(i int)
}

var cycles = map[string]cycle{
	// A host that restarts and declares what it declared before.
	"bridge-reconnect": {warm: 250, setup: func(e *env) func(int) {
		declaration := lights("light", 100, "a light")
		return func(int) {
			b := e.bridgeClient()
			e.declare(b, declaration)
			_ = b.Close()
		}
	}},
	// Devices that change, so that each is built anew under its key.
	"bridge-replace": {warm: 120, setup: func(e *env) func(int) {
		b := e.bridgeClient()
		return func(i int) { e.declare(b, lights("light", 50, fmt.Sprintf("name %d", i%7))) }
	}},
	// Devices that go and come back under their keys.
	"bridge-remove": {warm: 120, setup: func(e *env) func(int) {
		b := e.bridgeClient()
		declaration := lights("light", 20, "a light")
		return func(int) {
			e.declare(b, declaration)
			for k := range 20 {
				e.must(b.Remove(e.ctx, fmt.Sprintf("light-%d", k)))
			}
		}
	}},
	// Devices that go for good while others come under new keys. go-fabric keeps
	// the state of each attribute it persists for the life of the process, also
	// when the key was forgotten (node/nonvolatile.go:309-323 at v0.52.0): 0.48
	// to 0.57 KiB a key in the runs, so 0.6 are allowed. They go with the state.
	"bridge-new-keys": {warm: 120, allow: keysPerCycle * 0.6, setup: func(e *env) func(int) {
		b := e.bridgeClient()
		return func(i int) {
			prefix := fmt.Sprintf("light-%07d", i)
			e.declare(b, lights(prefix, keysPerCycle, "a light"))
			for k := range keysPerCycle {
				e.must(b.Forget(e.ctx, fmt.Sprintf("%s-%d", prefix, k)))
			}
		}
	}},
	// A client that connects anew.
	"ws-connect": {warm: 250, setup: func(e *env) func(int) {
		first := e.controllerClient(nil)
		node := e.commission(first)
		_ = first.Close()
		return func(int) {
			c := e.controllerClient(nil)
			_, err := c.GetNode(e.ctx, node)
			e.must(err)
			_ = c.Close()
		}
	}},
	"ws-subscribe": {warm: 250, server: controllerapi.Options{DisableAutoSubscription: true}, setup: func(e *env) func(int) {
		c := e.controllerClient(nil)
		node := e.commission(c)
		return func(int) {
			var sub fsclient.Report
			// The device answers Busy while it still ends the subscriptions of
			// the cycles before; one that stays busy has kept something.
			e.eventually("a subscription", func() bool {
				var err error
				sub, err = c.Subscribe(e.ctx, node, []string{"0/40/*"}, 0, 5)
				if err != nil && !strings.Contains(err.Error(), "status Busy") {
					e.t.Fatal(err)
				}
				return err == nil
			})
			e.must(c.Unsubscribe(e.ctx, node, sub.SubscriptionID))
		}
	}},
	"ws-test-nodes": {warm: 60, setup: func(e *env) func(int) {
		c := e.controllerClient(nil)
		dump := testNodes(50, 300)
		return func(int) {
			e.must(c.Call(e.ctx, "import_test_node", map[string]any{"dump": dump}, nil))
			nodes, err := c.GetNodes(e.ctx, false)
			e.must(err)
			if len(nodes) != 50 {
				e.t.Fatalf("%d test nodes, want 50", len(nodes))
			}
			for _, n := range nodes {
				e.must(c.RemoveNode(e.ctx, n.NodeID))
			}
		}
	}},
	// A node that is paired and removed. The heap levels only when the last
	// twenty reports, the DNS-SD cache and the table of missed sessions are
	// full, after some 900 rounds, and moves with them from then on, between 12
	// and 16 MiB: it seemed to grow by 2.1 MiB at most over a series, and twice
	// that is let pass.
	"commission": {warm: 1000, noise: 4096, setup: func(e *env) func(int) {
		c := e.controllerClient(nil)
		return func(int) {
			e.must(c.RemoveNode(e.ctx, e.commission(c)))
			e.eventually("the device's window is open again", func() bool {
				return e.node.Window().Open || e.node.OpenOwnWindow(e.ctx, 0) == nil && e.node.Window().Open
			})
		}
	}},
	// Values that change at the devices and reach a listening client.
	"value-changes": {warm: 50, setup: func(e *env) func(int) {
		const devices = 20
		b := e.bridgeClient()
		e.declare(b, lights("light", devices, "a light"))
		var seen atomic.Int64
		c := e.controllerClient(func(ev fsclient.Event) {
			if ev.Event == "attribute_updated" && strings.Contains(string(ev.Data), `/6/0"`) {
				seen.Add(1)
			}
		})
		e.commission(c)
		on := false
		change := func() {
			on = !on
			for k := range devices {
				e.must(b.Set(e.ctx, fmt.Sprintf("light-%d", k), "OnOff", map[string]any{"onOff": on}))
			}
		}
		// A change the server sees before its subscription is up is no
		// attribute_updated.
		for deadline := time.Now().Add(30 * time.Second); seen.Load() == 0; time.Sleep(500 * time.Millisecond) {
			if time.Now().After(deadline) {
				e.t.Fatal("no change reached the client within 30 s")
			}
			change()
		}
		return func(int) {
			before := seen.Load()
			change()
			e.eventually("the changes reached the client", func() bool { return seen.Load() >= before+devices })
		}
	}},
}

// TestSoak runs every cycle in a process of its own, all at the same time: the
// numbers are the process's, so two cycles in one would count each other's.
func TestSoak(t *testing.T) {
	setting := os.Getenv(intervalEnv)
	if setting == "" {
		t.Skipf("%s is not set: make soak", intervalEnv)
	}
	interval, err := time.ParseDuration(setting)
	if err != nil || interval <= 0 {
		t.Fatalf("%s=%q is no duration", intervalEnv, setting)
	}
	for name, c := range cycles {
		t.Run(name, func(t *testing.T) {
			if os.Getenv(processEnv) != "" {
				c.run(t, interval)
				return
			}
			t.Parallel()
			args := []string{"-test.v", "-test.run=^TestSoak$/^" + name + "$"}
			if deadline, ok := t.Deadline(); ok { // the cycle's own dump, before this process's deadline kills it
				args = append(args, "-test.timeout="+(time.Until(deadline)-15*time.Second).String())
			}
			cmd := exec.CommandContext(t.Context(), os.Args[0], args...)
			cmd.Env = append(os.Environ(), processEnv+"=1")
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Errorf("%v\n%s", err, out)
				return
			}
			t.Logf("\n%s", out)
		})
	}
}

func (c cycle) run(t *testing.T, interval time.Duration) {
	t.Helper()
	runtime.MemProfileRate = profileRate
	e := newEnv(t, c.server)
	step := c.setup(e)
	n := 0
	// The warm-up ends after two intervals, the short form's too.
	for start := time.Now(); n < c.warm && time.Since(start) < 2*interval; n++ {
		step(n)
	}
	l := limits{heapPerCycleKiB: c.allow, heapNoiseKiB: c.noise, heapUnsettled: n < c.warm}
	if l.heapUnsettled {
		t.Logf("heap and database size not judged: %d cycles of warm-up, they level after %d", n, c.warm)
	}
	e.measure(n, 0) // opens what measuring itself keeps open
	before := heapByStack()
	series := make([]point, 0, points)
	for len(series) < points {
		idle := 0
		if len(series) > 0 {
			idle = series[0].goroutines
			for start := time.Now(); time.Since(start) < interval; n++ {
				step(n)
			}
		}
		p := e.measure(n, idle)
		t.Log(p)
		series = append(series, p)
	}
	t.Logf("heap %+.4f KiB a cycle", heapSlope(series))
	for _, found := range judge(series, l) {
		t.Errorf("grows with every cycle: %s", found)
	}
	if t.Failed() {
		t.Logf("live heap that grew most:\n%s\ngoroutines:\n%s", heapGrowth(before), goroutines())
	}
}

// lights is a declaration of n lights, prefix-0 and so on.
func lights(prefix string, n int, name string) json.RawMessage {
	devices := make([]string, n)
	for i := range devices {
		devices[i] = fmt.Sprintf(`{"key":"%s-%d","type":"OnOffLight","name":%q,"clusters":{"OnOff":{"handle_commands":["On"],"initial":{"onOff":false}}}}`, prefix, i, name)
	}
	return json.RawMessage(`{"devices":[` + strings.Join(devices, ",") + `]}`)
}

// testNodes is a dump for import_test_node.
func testNodes(nodes, attributes int) string {
	var b strings.Builder
	for i := range nodes {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`{"node_id":1,"available":true,"attributes":{`)
		for a := range attributes {
			if a > 0 {
				b.WriteByte(',')
			}
			fmt.Fprintf(&b, `"%d/%d/%d":"a value of some length"`, a%4, 30+a%13, a)
		}
		b.WriteString(`}}`)
	}
	return `{"data":{"nodes":[` + b.String() + `]}}`
}
