// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package controllerapi

import (
	"encoding/json"
	"math"
	"testing"
	"time"
)

// TestInteractionTimeoutBound pins interaction_timeout_ms against the
// time.Duration conversion (SR-P1-bound-43): every value the JSON bound
// 2^53-1 admits gives a positive wait at least as long as the one asked
// for, or the longest a time.Duration holds; none wraps.
func TestInteractionTimeoutBound(t *testing.T) {
	for _, v := range []string{"9007199254740991", "9223372036855", "10000000000000", "9223372036854", "1", "0"} {
		d, perr := interactionTimeout("device_command", (*json.Number)(&v))
		if perr != nil {
			t.Fatalf("%s: %v", v, perr)
		}
		n, _ := json.Number(v).Int64()
		switch {
		case n == 0 && d != 0:
			t.Errorf("%s -> %v, want 0", v, d)
		case n > 0 && d <= 0:
			t.Errorf("%s -> %v, wrapped", v, d)
		case n > 0 && n <= math.MaxInt64/int64(time.Millisecond) && d != time.Duration(n)*time.Millisecond:
			t.Errorf("%s -> %v, want %v", v, d, time.Duration(n)*time.Millisecond)
		case n > math.MaxInt64/int64(time.Millisecond) && d != time.Duration(math.MaxInt64):
			t.Errorf("%s -> %v, want the longest time.Duration", v, d)
		}
	}
	for _, v := range []string{"9007199254740992", "-1", "1.5"} {
		if _, perr := interactionTimeout("device_command", (*json.Number)(&v)); perr == nil {
			t.Errorf("%s accepted", v)
		}
	}
}
