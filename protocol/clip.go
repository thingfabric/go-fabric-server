// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package protocol

import (
	"strconv"
	"unicode/utf8"
)

// LoggedInputBytes bounds a client's input quoted in a log line of either
// half: a command name, a message id, the details of a refusal. A request
// may be 16 MiB, and a log line that quotes it whole (control characters
// escape to six bytes each) is up to eight times that, once per refused
// request.
const LoggedInputBytes = 256

// Clip returns s cut to at most n bytes at a rune boundary, the cut marked
// with the original length; s itself when it fits. It bounds a client's
// input quoted in a log line or an error text.
func Clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := max(n, 0)
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…(" + strconv.Itoa(len(s)) + " bytes)"
}
