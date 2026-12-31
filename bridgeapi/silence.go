// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi

import "time"

// silentAfter is how many devices' events in a row a client may leave
// unanswered before it counts as silent altogether: one may be that device's
// trouble, a second without any result between them is the client's. It is
// this module's judgement.
const silentAfter = 2

// silence remembers what a client left unanswered. A hook waits inside
// go-fabric's handling of one message, and go-fabric handles the messages of
// one session one after the other: were every event given its whole deadline,
// the commands behind an unanswered one would reach the client long after
// their controller gave up on them. So for a pause after a missed deadline the
// device's further events are answered at once, and those of every device once
// silentAfter devices in a row went unanswered; the first event after the pause
// asks the client again.
//
// The server's lock guards it.
type silence struct {
	// devices are the ends of the pauses, by device.
	devices map[string]time.Time
	// row are the devices missed since the last result, until the end of the
	// client's own pause.
	row   map[string]struct{}
	until time.Time
}

// holds reports whether an event of device is answered without asking.
func (q *silence) holds(device string, now time.Time) bool {
	return now.Before(q.until) || now.Before(q.devices[device])
}

// missed records a deadline that passed for device.
func (q *silence) missed(device string, now time.Time, pause time.Duration) {
	if q.devices == nil {
		q.devices, q.row = map[string]time.Time{}, map[string]struct{}{}
	}
	for key, end := range q.devices {
		if !now.Before(end) {
			delete(q.devices, key)
		}
	}
	q.devices[device] = now.Add(pause)
	if len(q.row) < silentAfter {
		q.row[device] = struct{}{}
	}
	if len(q.row) >= silentAfter {
		q.until = now.Add(pause)
	}
}

// spoke records a result of the client, whatever it answered.
func (q *silence) spoke() {
	clear(q.row)
	q.until = time.Time{}
}

// answered records the result of an event of device.
func (q *silence) answered(device string) {
	q.spoke()
	delete(q.devices, device)
}
