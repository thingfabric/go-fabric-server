// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0. Portions derived from python-matter-server, Copyright 2022 Stefan Agner, Apache-2.0.

package protocol

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
)

// Schema numbers of the controller half (/ws): the matterjs-server
// contract, packages/ws-controller/src/server/WebSocketControllerHandler.ts:115
// (SCHEMA_VERSION = 15) and :120 (MIN_SUPPORTED_SCHEMA_VERSION = 11).
const (
	SchemaVersion             = 15
	MinSupportedSchemaVersion = 11
)

// ErrorCode is the error_code of a failure — matterjs-server's
// ServerErrorCode
// (packages/ws-controller/src/types/WebSocketMessageTypes.ts:78-117), which
// has the numbers and names 0-11 of python-matter-server's exceptions
// (matter_server/common/errors.py) and adds its own from 100.
type ErrorCode int

// The error codes, with matterjs-server's names.
const (
	UnknownError             ErrorCode = 0
	NodeCommissionFailed     ErrorCode = 1
	NodeInterviewFailed      ErrorCode = 2
	NodeNotReady             ErrorCode = 3
	NodeNotResolving         ErrorCode = 4
	NodeNotExists            ErrorCode = 5
	VersionMismatch          ErrorCode = 6
	SDKStackError            ErrorCode = 7
	InvalidArguments         ErrorCode = 8
	InvalidCommand           ErrorCode = 9
	UpdateCheckError         ErrorCode = 10
	UpdateError              ErrorCode = 11
	IcdMultiAdmin            ErrorCode = 100
	OtaUploadError           ErrorCode = 101
	CameraStreamIncompatible ErrorCode = 102
	CameraResourceExhausted  ErrorCode = 103
	CameraStreamInUse        ErrorCode = 104
	CameraNotSupported       ErrorCode = 105
	CameraPrivacyMode        ErrorCode = 106
)

// The codes of the bridge half (/bridge) beyond matterjs-server's: our own
// protocol, numbered from 200 so they never meet a controller-half code.
const (
	// BridgeClientConnected refuses a second bridge client: the daemon's
	// node has one author.
	BridgeClientConnected ErrorCode = 200
)

// Commissioning failure reasons — the reason field of a
// NodeCommissionFailed error (docs/websockets_api.md:66-74 of
// matterjs-server; CommissionFailureReason,
// packages/ws-client/src/models/model.ts:1795).
const (
	ReasonNotDiscovered       = "not-discovered"
	ReasonPasscodeMismatch    = "passcode-mismatch" //nolint:gosec // a reason name, not a credential
	ReasonInvalidPayload      = "invalid-payload"
	ReasonAttestationRejected = "attestation-rejected"
	ReasonTimeout             = "timeout"
	ReasonOther               = "other"
	// ReasonTermsRequired is this server's own: the device requires an
	// acknowledgement of its terms and conditions, which [Error.Terms]
	// describes.
	ReasonTermsRequired = "terms-required"
)

// What a node holds after a failed update_operational_certificate — the
// certificate member of its error, our extension.
const (
	// CertificateNotTouched: the node was not reached, or not asked: nothing
	// was sent that could change it.
	CertificateNotTouched = "not-touched"
	// CertificatePreviousKept: the update ended before the node had the new
	// certificate.
	CertificatePreviousKept = "previous-kept"
	// CertificateReverted: the node had the new certificate and went back to
	// the previous one.
	CertificateReverted = "reverted"
	// CertificateNewInPlace: the new certificate is valid although the update
	// ended with an error.
	CertificateNewInPlace = "new-in-place"
	// CertificateUnknown: the server could not read which one the node holds.
	CertificateUnknown = "unknown"
)

// Terms is what a device that requires an acknowledgement of its terms and
// conditions says about it — our extension, on the error of a commissioning
// refused with [ReasonTermsRequired].
type Terms struct {
	// Version is the lowest version of the terms an acknowledgement has to
	// name (tc_version).
	Version uint16 `json:"version"`
	// Deadline is the device's TCUpdateDeadline in seconds since
	// 2000-01-01T00:00:00Z, null when it states none.
	Deadline *uint32 `json:"deadline"`
}

// MessageID is a request's message_id as the client sent it: a JSON
// string, or a JSON number, which is answered as the same number literal
// — matterjs-server echoes the parsed value (WebSocketControllerHandler.ts
// :934, :1140, :1152 at 8ceddf9a), so a client comparing ids by type and value
// matches its answer. The zero value is the empty string, the id of a frame
// that stated none (matterjs-server's `messageId ?? ""`).
type MessageID struct {
	text   string
	number bool
}

// StringID is the message id s, a JSON string.
func StringID(s string) MessageID { return MessageID{text: s} }

// String is the id's text: the string, or the number's literal.
func (id MessageID) String() string { return id.text }

// IsNumber reports whether the client sent the id as a JSON number.
func (id MessageID) IsNumber() bool { return id.number }

// MarshalJSON writes a string id as a JSON string without HTML escaping
// (the form of [Encode]), a numeric one as its literal.
func (id MessageID) MarshalJSON() ([]byte, error) {
	if id.number {
		return []byte(id.text), nil
	}
	return Encode(id.text)
}

// UnmarshalJSON reads a string, a number (kept as its literal) or null
// (the empty id); anything else is an error.
func (id *MessageID) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	switch {
	case len(b) == 0 || string(b) == "null":
		*id = MessageID{}
	case b[0] == '"':
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*id = MessageID{text: s}
	case isNumberLiteral(b):
		*id = MessageID{text: string(b), number: true}
	default:
		return errors.New("message_id must be a string or a number")
	}
	return nil
}

// Request is a client's command. Args is never nil after [DecodeRequest]:
// an absent or null args is the empty object (docs/websockets_api.md:34-38).
type Request struct {
	MessageID MessageID       `json:"message_id"`
	Command   string          `json:"command"`
	Args      json.RawMessage `json:"args,omitempty"`
}

// Result is a success response. A nil Result encodes as "result": null,
// the answer of a command without a result (interview_node, remove_node).
type Result struct {
	MessageID MessageID `json:"message_id"`
	Result    any       `json:"result"`
}

// Error is a failure response; it is also the error a handler returns.
// Status and ClusterStatus carry a Matter status the device answered with,
// Reason why commissioning failed (docs/websockets_api.md:57-74).
// ReportID, our extension, names the diagnostic report go-fabric kept of
// the failed operation (a commissioning's pairing report), which
// get_diagnostic_report serves; absent when none was kept. Terms, our
// extension too, goes with ReasonTermsRequired, and Certificate with the error
// of update_operational_certificate. A client that does not know a key ignores
// it: matter-python-client parses an error frame non-strictly, as
// matterjs-server's ws-client does.
type Error struct {
	MessageID     MessageID `json:"message_id"`
	ErrorCode     ErrorCode `json:"error_code"`
	Details       string    `json:"details"`
	Status        *int      `json:"status,omitempty"`
	ClusterStatus *int      `json:"cluster_status,omitempty"`
	Reason        *string   `json:"reason,omitempty"`
	ReportID      string    `json:"report_id,omitempty"`
	Terms         *Terms    `json:"terms,omitempty"`
	Certificate   string    `json:"certificate,omitempty"`
}

func (e *Error) Error() string {
	return fmt.Sprintf("error %d: %s", e.ErrorCode, e.Details)
}

// Errorf returns an *Error of code with a formatted Details.
func Errorf(code ErrorCode, format string, args ...any) *Error {
	return &Error{ErrorCode: code, Details: fmt.Sprintf(format, args...)}
}

// WithReason returns e with Reason set.
func (e *Error) WithReason(reason string) *Error {
	e.Reason = &reason
	return e
}

// WithReportID returns e with ReportID set.
func (e *Error) WithReportID(id string) *Error {
	e.ReportID = id
	return e
}

// WithTerms returns e with Terms set.
func (e *Error) WithTerms(t Terms) *Error {
	e.Terms = &t
	return e
}

// WithCertificate returns e with Certificate set.
func (e *Error) WithCertificate(state string) *Error {
	e.Certificate = state
	return e
}

// WithStatus returns e with the Matter status (and the cluster status,
// when not nil) set.
func (e *Error) WithStatus(status int, cluster *int) *Error {
	e.Status, e.ClusterStatus = &status, cluster
	return e
}

// Event is a server push: {event, data} (docs/websockets_api.md:2102-2112).
type Event struct {
	Event string `json:"event"`
	Data  any    `json:"data"`
}
