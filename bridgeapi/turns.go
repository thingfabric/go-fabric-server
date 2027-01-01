// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi

import (
	"encoding/json"
	"sync"

	"thingfabric.dev/go-fabric-server/protocol"
)

// turns orders the commands of one connection that state something: each
// waits for the ones before it that concern the same device, and declare, which
// concerns every device, for all of them. What states nothing takes no turn.
// A turn is taken on the connection's reader, so turns are in arrival order,
// and waited for on the call's own goroutine.
type turns struct {
	mu sync.Mutex
	// node is the last declare's turn, device the last one of each device
	// since; a turn is closed when its command ended.
	node   chan struct{}
	device map[string]chan struct{}
}

// turn is one command's place: wait returns when it has come, done lets the
// next ones go. The zero turn waits for nothing.
type turn struct {
	before []<-chan struct{}
	done   func()
}

func (t turn) wait() {
	for _, c := range t.before {
		<-c
	}
}

func (t turn) end() {
	if t.done != nil {
		t.done()
	}
}

// take is req's turn. One whose args do not name a device is refused by its
// command and needs none.
func (q *turns) take(req *protocol.Request) turn {
	switch req.Command {
	case "declare":
		return q.takeNode()
	case "set", "host", "remove", "forget":
		var a struct {
			Device string `json:"device"`
		}
		if json.Unmarshal(req.Args, &a) != nil || a.Device == "" {
			return turn{}
		}
		return q.takeDevice(a.Device)
	}
	return turn{}
}

func (q *turns) takeNode() turn {
	q.mu.Lock()
	defer q.mu.Unlock()
	t := turn{}
	if q.node != nil {
		t.before = append(t.before, q.node)
	}
	for _, c := range q.device {
		t.before = append(t.before, c)
	}
	mine := make(chan struct{})
	q.node, q.device = mine, nil
	t.done = func() { close(mine) }
	return t
}

func (q *turns) takeDevice(key string) turn {
	q.mu.Lock()
	defer q.mu.Unlock()
	t := turn{}
	if c := q.device[key]; c != nil {
		t.before = append(t.before, c)
	} else if q.node != nil {
		t.before = append(t.before, q.node)
	}
	if q.device == nil {
		q.device = map[string]chan struct{}{}
	}
	mine := make(chan struct{})
	q.device[key] = mine
	t.done = func() {
		close(mine)
		q.mu.Lock()
		defer q.mu.Unlock()
		if q.device[key] == mine {
			delete(q.device, key)
		}
	}
	return t
}
