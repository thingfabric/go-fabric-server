// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package controllerapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/bdx/otaimage"

	"thingfabric.dev/go-fabric-server/controllerapi"
	"thingfabric.dev/go-fabric-server/protocol"
)

// otaImage is an image of the site device's product (fabrictest:
// 0xFFF1/0x8001) at version.
func otaImage(t *testing.T, version uint32) []byte {
	t.Helper()
	img, err := otaimage.Create(otaimage.CreateOptions{
		VendorID: 0xFFF1, ProductID: 0x8001, SoftwareVersion: version, SoftwareVersionString: "v" + strconv.FormatUint(uint64(version), 10) + ".0",
		Payload: bytes.Repeat([]byte{0x5A, 0xA5}, 8*1024),
	})
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// ticket is initiate_ota_upload's answer.
type ticket struct {
	UploadID  string `json:"upload_id"`
	ExpiresIn int    `json:"expires_in"`
	MaxSize   int64  `json:"max_size"`
}

// softwareVersion is MatterSoftwareVersion as a client reads it.
type softwareVersion struct {
	VID                          uint16  `json:"vid"`
	PID                          uint16  `json:"pid"`
	SoftwareVersion              uint32  `json:"software_version"`
	SoftwareVersionString        string  `json:"software_version_string"`
	MinApplicableSoftwareVersion uint32  `json:"min_applicable_software_version"`
	MaxApplicableSoftwareVersion uint32  `json:"max_applicable_software_version"`
	ReleaseNotesURL              *string `json:"release_notes_url"`
	UpdateSource                 string  `json:"update_source"`
}

func (e *env) initiateUpload() ticket {
	e.t.Helper()
	var tk ticket
	if err := e.client.Call(e.ctx, "initiate_ota_upload", nil, &tk); err != nil {
		e.t.Fatalf("initiate_ota_upload: %v", err)
	}
	return tk
}

// post sends body to the upload route of id and returns the status and
// the decoded JSON answer.
func (e *env) post(method, path string, body []byte, header map[string]string) (status int, out map[string]any) {
	e.t.Helper()
	req, err := http.NewRequestWithContext(e.ctx, method, e.httpURL+path, bytes.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	_ = json.Unmarshal(raw, &out)
	return resp.StatusCode, out
}

// TestOTAUploadRoute: the route's answers — method, id, client, size,
// image — and the reservations' bounds.
func TestOTAUploadRoute(t *testing.T) {
	e := newEnv(t, envOptions{ota: true, otaConfig: func(o *controllerapi.OTA) {
		o.MaxUploadsInFlight = 2
		o.MaxUploadSize = 64 << 10
	}})
	if status, _ := e.post(http.MethodGet, "/ota-upload/0123456789abcdef0123456789abcdef", nil, nil); status != http.StatusMethodNotAllowed {
		t.Errorf("GET: %d, want 405", status)
	}
	for _, p := range []string{"/ota-upload", "/ota-upload/", "/ota-upload/XYZ", "/ota-upload/0123456789ABCDEF0123456789abcdef"} {
		if status, body := e.post(http.MethodPost, p, nil, nil); status != http.StatusNotFound || !strings.Contains(body["error"].(string), "initiate_ota_upload") {
			t.Errorf("POST %s: %d %v, want 404", p, status, body)
		}
	}
	if status, body := e.post(http.MethodPost, "/ota-upload/0123456789abcdef0123456789abcdef", nil, nil); status != http.StatusBadRequest ||
		body["error_code"] != float64(protocol.OtaUploadError) || body["message"] != "Unknown OTA upload id" {
		t.Errorf("an unknown id: %d %v", status, body)
	}

	// Too large by Content-Length, and as it streams (chunked).
	tk := e.initiateUpload()
	if tk.MaxSize != 64<<10 {
		t.Fatalf("max_size %d", tk.MaxSize)
	}
	big := bytes.Repeat([]byte{1}, 65<<10)
	if status, body := e.post(http.MethodPost, "/ota-upload/"+tk.UploadID, big, nil); status != http.StatusRequestEntityTooLarge || !strings.Contains(body["error"].(string), "limit") {
		t.Errorf("too large: %d %v", status, body)
	}
	tk = e.initiateUpload()
	req, _ := http.NewRequestWithContext(e.ctx, http.MethodPost, e.httpURL+"/ota-upload/"+tk.UploadID, io.MultiReader(bytes.NewReader(big)))
	req.ContentLength = -1
	resp, err := http.DefaultClient.Do(req)
	if err == nil {
		if resp.StatusCode != http.StatusRequestEntityTooLarge {
			t.Errorf("too large, streamed: %d", resp.StatusCode)
		}
		_ = resp.Body.Close()
	}

	// A body that is no image: 400 with OtaUploadError, its slot freed.
	tk = e.initiateUpload()
	if status, body := e.post(http.MethodPost, "/ota-upload/"+tk.UploadID, []byte("not an image"), nil); status != http.StatusBadRequest ||
		body["error_code"] != float64(protocol.OtaUploadError) || !strings.HasPrefix(body["message"].(string), "Failed to store OTA image: ") ||
		strings.Contains(body["message"].(string), "/") {
		t.Errorf("no image: %d %v", status, body)
	}

	// The slots: two issued, the third refused until one is spent.
	a, _ := e.initiateUpload(), e.initiateUpload()
	wantCode(t, e.client.Call(e.ctx, "initiate_ota_upload", nil, nil), protocol.OtaUploadError, "Too many OTA uploads in flight (limit 2)")
	if status, _ := e.post(http.MethodPost, "/ota-upload/"+a.UploadID, otaImage(t, 3), nil); status != http.StatusOK {
		t.Fatalf("upload: %d", status)
	}
	_ = e.initiateUpload()
}

// TestOTAUploadWhileShuttingDown: once Shutdown began the route answers
// 503, and an OTA push turned off is no route: 404.
func TestOTAUploadWhileShuttingDown(t *testing.T) {
	e := newEnv(t, envOptions{ota: true})
	tk := e.initiateUpload()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	e.api.Shutdown(ctx)
	if status, body := e.post(http.MethodPost, "/ota-upload/"+tk.UploadID, otaImage(t, 2), nil); status != http.StatusServiceUnavailable || body["error"] != "Server is shutting down" {
		t.Errorf("after Shutdown: %d %v", status, body)
	}
	off := newEnv(t, envOptions{})
	if status, _ := off.post(http.MethodPost, "/ota-upload/"+tk.UploadID, nil, nil); status != http.StatusNotFound {
		t.Errorf("without OTA: %d, want 404", status)
	}
}

// TestOTACommandArguments: update_node's software_version (decision D1)
// and the unknown node (decision D2).
func TestOTACommandArguments(t *testing.T) {
	e := newEnv(t, envOptions{ota: true})
	for _, v := range []any{nil, "", "1.2.3", "v2", "-1", 0, -1, 1.5, int64(1 << 33), "99999999999", true} {
		wantCode(t, e.client.Call(e.ctx, "update_node", map[string]any{"node_id": 1, "software_version": v}, nil), protocol.InvalidArguments, "software_version")
	}
	wantCode(t, e.client.Call(e.ctx, "update_node", map[string]any{"node_id": 4242, "software_version": 2}, nil), protocol.NodeNotExists, "4242")
	wantCode(t, e.client.Call(e.ctx, "check_node_update", map[string]any{"node_id": 4242}, nil), protocol.NodeNotExists, "4242")
	wantCode(t, e.client.Call(e.ctx, "check_node_update", nil, nil), protocol.InvalidArguments, "node_id is required")
}
