// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package protocol

// ElementBytes is what one element of a JSON text is counted as beside its
// bytes, once it is decoded: the header of a slice's or a map's entry and what
// the allocator adds. A list of single digits decoded into
// []json.RawMessage holds 34 bytes an element; entries of a map hold more. The
// number is this server's judgement.
const ElementBytes = 64

// Elements is the number of values in raw, a JSON text, beside the first: every
// object and array, and every member or entry after its first. It takes linear
// time and decodes nothing. A text that is no JSON gives a number without
// meaning.
func Elements(raw []byte) int {
	n, inString := 0, false
	for i := 0; i < len(raw); i++ {
		switch b := raw[i]; {
		case b == '"':
			inString = !inString
		case inString && b == '\\':
			i++
		case !inString && (b == ',' || b == '{' || b == '['):
			n++
		}
	}
	return n
}

// DecodedBytes is what raw, a JSON text, is counted as while it is held
// decoded.
func DecodedBytes(raw []byte) int { return len(raw) + ElementBytes*Elements(raw) }
