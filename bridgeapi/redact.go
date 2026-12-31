// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi

import (
	"errors"
	"strings"
)

// redacted is what the log shows in place of a text that may quote a value,
// as the controller half's log does.
const redacted = "[redacted]"

// valueError is a refusal of a value by go-fabric's codec or a cluster
// server. Its text may quote the value, which can be a PIN or a key: the
// client, which sent it, gets the text; the log does not (loggedDetails).
type valueError struct{ text string }

func (e *valueError) Error() string { return e.text }

// loggedDetails is an error's details as fabricserver.bridge.error logs them:
// with cause's valueError cut out, so the command and the path of the member
// stay. Unlike the controller half, which asks the model whether the target
// holds a secret, it cuts every value: a declaration names many clusters, and
// its host has the whole text.
func loggedDetails(details string, cause error) string {
	var v *valueError
	if !errors.As(cause, &v) {
		return details
	}
	if v.text == "" || !strings.Contains(details, v.text) {
		return redacted
	}
	return strings.ReplaceAll(details, v.text, redacted)
}
