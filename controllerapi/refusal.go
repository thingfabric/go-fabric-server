// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi

import (
	"fmt"
	"regexp"

	"thingfabric.dev/go-fabric/controller/client"
)

// The JSON encoder's error quotes the value it refused, and a value can be a
// PIN or a key — whichever command it came with, and whatever JSON type a
// client gave it. So no text of the encoder's reaches an answer or the log as
// it is: what goes out is where the value stood and which of the encoder's
// wordings it was, in this server's words, and a wording not listed here is
// refusedValue. Nothing below looks at which command or attribute it was.

// encoderPrefix opens a refusal of go-fabric's JSON codec: the prefix, the
// place, the reason (cluster/spec/json.go:70-79 at v0.51.0). The place is
// field names of the model, list positions and bitmap member names.
var encoderPrefix = regexp.MustCompile(`(?s)spec: JSON value does not fit its type: ([A-Za-z0-9_.\[\]]+): (.*)$`)

// encoderReasons are the codec's wordings (cluster/spec/json.go:146-470 at
// v0.51.0). Each pattern stands for the whole reason, and what it takes over
// is a word of the codec's, a name of the model's or a member's name, never a
// value.
var encoderReasons = []struct {
	reason *regexp.Regexp
	text   string
}{
	{regexp.MustCompile(`(?s)^want an octet string [ (].*`), "want bytes as base64"},
	{regexp.MustCompile(`(?s)^(want (?:a boolean|a signed number|a number|a string|an unsigned number|an array|an object)), got .*`), "$1"},
	{regexp.MustCompile(`(?s)^.* is not (an int\d+|a uint\d+|a float\d+|signed|unsigned|a float|a double|a number)$`), "not $1"},
	{regexp.MustCompile(`(?s)^(?:illegal base64 data at |encoding/hex: ).*`), "not base64, or not hex digits after \"hex:\""},
	{regexp.MustCompile(`^(null for a value that is not nullable|not UTF-8)$`), "$1"},
	{regexp.MustCompile(`^(Unexpected field name: "\w{1,64}")$`), "$1"},
	{regexp.MustCompile(`^(no \w+; its key is "\w+")$`), "$1"},
	{regexp.MustCompile(`^(not a member of \w+)$`), "$1"},
}

// valueRefusal is err, an encoder's, as the client and the log get it; it
// matches client.ErrJSONValue.
func valueRefusal(err error) error {
	m := encoderPrefix.FindStringSubmatch(err.Error())
	if m == nil {
		return client.ErrJSONValue
	}
	place, reason := m[1], m[2]
	for _, r := range encoderReasons {
		if r.reason.MatchString(reason) {
			return fmt.Errorf("%w: %s: %s", client.ErrJSONValue, place, r.reason.ReplaceAllString(reason, r.text))
		}
	}
	return fmt.Errorf("%w: %s", client.ErrJSONValue, place)
}
