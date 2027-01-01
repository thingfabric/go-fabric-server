// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package client_test

import (
	"context"
	"log"
	"math/rand/v2"
	"time"

	"thingfabric.dev/go-fabric-server/client"
)

// A host that stays connected: it dials again after every end, with a pause that
// doubles from a second to a minute, and takes the state from the new
// connection.
func Example() {
	ctx := context.Background()
	const shortest, longest = time.Second, time.Minute
	pause := shortest
	for ctx.Err() == nil {
		c, err := client.Dial(ctx, "ws://localhost:5580/ws", client.Options{})
		if err == nil {
			pause = shortest
			err = follow(ctx, c)
			_ = c.Close()
		}
		log.Printf("not connected: %v", err)
		// The jitter keeps the hosts of one server from coming back at once.
		select {
		case <-time.After(pause/2 + rand.N(pause/2)):
		case <-ctx.Done():
		}
		pause = min(2*pause, longest)
	}
}

// follow keeps a picture of the nodes until the connection ends.
func follow(ctx context.Context, c *client.Client) error {
	defer context.AfterFunc(ctx, func() { _ = c.Close() })()
	show(c.Nodes())
	var dropped uint64
	for ev := range c.Events() {
		log.Printf("%s %s", ev.Event, ev.Data)
		if n := c.Dropped(); n != dropped {
			// Events are missing: what this host knows is out of date.
			dropped = n
			rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			nodes, err := c.GetNodes(rctx, false)
			cancel()
			if err != nil {
				return err
			}
			show(nodes)
		}
	}
	return c.Err()
}

func show(nodes []client.Node) {
	for _, n := range nodes {
		log.Printf("node %d, available %v", n.NodeID, n.Available)
	}
}
