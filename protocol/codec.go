// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package protocol

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
)

// Encode is the one encoder of the server: encoding/json without HTML
// escaping (JSON.stringify escapes no HTML character either), no trailing
// newline. uint64 values come out as plain decimal digits at full width, the
// form matterjs-server's toBigIntAwareJson writes
// (packages/ws-client/src/json-utils.ts:28-45).
func Encode(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

// MustEncode is [Encode] for values that always encode (the server's own
// types); it panics otherwise.
func MustEncode(v any) []byte {
	b, err := Encode(v)
	if err != nil {
		panic(err)
	}
	return b
}

// DecodeRequest is the one request decoder. A frame that is not a JSON
// object, or whose message_id or command has the wrong type, fails with
// InvalidArguments; an absent or null args becomes {}, and an args that is
// not an object fails with InvalidArguments naming the command
// (docs/websockets_api.md:34-38). The failure carries the message id when
// the frame stated one.
func DecodeRequest(frame []byte) (Request, *Error) {
	var raw struct {
		MessageID json.RawMessage `json:"message_id"`
		Command   json.RawMessage `json:"command"`
		Args      json.RawMessage `json:"args"`
	}
	dec := json.NewDecoder(bytes.NewReader(frame))
	dec.UseNumber()
	if err := dec.Decode(&raw); err != nil {
		return Request{}, Errorf(InvalidArguments, "the message is not a JSON object: %v", err)
	}
	if End(dec) != nil {
		return Request{}, Errorf(InvalidArguments, "the message has data after its JSON object")
	}
	var req Request
	// A numeric id is answered as the same number (MessageID).
	if err := req.MessageID.UnmarshalJSON(compact(raw.MessageID)); err != nil {
		return req, Errorf(InvalidArguments, "message_id: %v", err)
	}
	if err := json.Unmarshal(raw.Command, &req.Command); err != nil || req.Command == "" {
		e := Errorf(InvalidArguments, "the message names no command")
		e.MessageID = req.MessageID
		return req, e
	}
	args := bytes.TrimSpace(raw.Args)
	switch {
	case len(args) == 0 || string(args) == "null":
		req.Args = json.RawMessage("{}")
	case args[0] == '{':
		req.Args = json.RawMessage(args)
	default:
		e := Errorf(InvalidArguments, "%s: args must be a JSON object", req.Command)
		e.MessageID = req.MessageID
		return req, e
	}
	return req, nil
}

// End reports whether dec holds nothing but white space after the value
// it decoded; otherwise an error. Decoder.More is no such check: it
// reports false before a stray "}" or "]".
func End(dec *json.Decoder) error {
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("data after the value")
	}
	return nil
}

// compact is b without insignificant white space (b when it is not JSON).
func compact(b []byte) []byte {
	var out bytes.Buffer
	if json.Compact(&out, b) != nil {
		return b
	}
	return out.Bytes()
}

func isNumberLiteral(b []byte) bool {
	var n json.Number
	return json.Unmarshal(b, &n) == nil
}

// DecodeArgs decodes a request's args into dst with numbers kept exact
// (json.Number for an interface field). Unknown keys are ignored, as
// python-matter-server ignores them (parse_arguments with strict=False,
// docs/websockets_api.md:2629-2633). A failure is InvalidArguments naming
// the command, the argument where the decoder knows it, and the JSON type it
// had: never the value, which can be a passcode or a key.
func DecodeArgs(command string, args json.RawMessage, dst any) *Error {
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.UseNumber()
	if err := dec.Decode(dst); err != nil {
		var te *json.UnmarshalTypeError
		if errors.As(err, &te) && te.Field != "" {
			// Value is the JSON type, a number's followed by its literal.
			kind, _, _ := strings.Cut(te.Value, " ")
			return Errorf(InvalidArguments, "%s: argument %s: %s is not a valid %s", command, te.Field, kind, te.Type)
		}
		var le literalError
		if errors.As(err, &le) {
			return Errorf(InvalidArguments, "%s: %v", command, le)
		}
		return Errorf(InvalidArguments, "%s: an argument does not have its type", command)
	}
	return nil
}

// literalError refuses a JSON value that is not the integer literal asked
// for. It says what the value was, not the value.
type literalError string

func (e literalError) Error() string { return string(e) }

// kindOf names the JSON type of the literal b.
func kindOf(b []byte) string {
	if len(b) == 0 {
		return "nothing"
	}
	switch b[0] {
	case '"':
		return "a string"
	case '{':
		return "an object"
	case '[':
		return "an array"
	case 't', 'f':
		return "a boolean"
	case 'n':
		return "null"
	case '-':
		return "a negative number"
	}
	return "this number"
}

// Uint64 is an unsigned 64-bit id argument (node_id, fabric ids): a JSON
// integer literal of up to 20 digits, parsed from its text so it never
// passes through a float. A negative, fractional or exponent form, a
// string and an out-of-range number are refused. matterjs-server states the
// rule for the node_id of its camera commands, where a number above 2^53 that
// is no integer literal is error 8 (docs/websockets_api.md:1936-1970).
type Uint64 uint64

// UnmarshalJSON implements json.Unmarshaler.
func (u *Uint64) UnmarshalJSON(b []byte) error {
	v, err := ParseUint64(b)
	if err != nil {
		return err
	}
	*u = Uint64(v)
	return nil
}

// ParseUint64 parses a JSON integer literal as an unsigned 64-bit number. The
// error does not quote b.
func ParseUint64(b []byte) (uint64, error) {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || b[0] < '0' || b[0] > '9' {
		return 0, literalError(kindOf(b) + " is not an unsigned integer literal")
	}
	v, err := strconv.ParseUint(string(b), 10, 64)
	if err != nil {
		return 0, literalError(kindOf(b) + " is not an unsigned 64-bit integer literal")
	}
	return v, nil
}
