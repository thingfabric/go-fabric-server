// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0. Portions derived from python-matter-server, Copyright 2022 Stefan Agner, Apache-2.0.

package controllerapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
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

// wantStagingEmpty waits until the uploads' staging directory is empty:
// every upload, answered or cut off, removes its staged file (release).
func (e *env) wantStagingEmpty(what string) {
	e.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		entries, err := os.ReadDir(e.uploadDir)
		if err != nil {
			e.t.Fatal(err)
		}
		if len(entries) == 0 {
			return
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("%s: staging holds %v", what, entries)
		}
		time.Sleep(20 * time.Millisecond)
	}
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
	e.wantStagingEmpty("413 by Content-Length")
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
	// Answered or cut off (the server closes while the client writes):
	// the slot is free and nothing is staged.
	e.wantStagingEmpty("413 as it streams")

	// A client that goes away mid-body: its slot and file go too.
	tk = e.initiateUpload()
	pr, pw := io.Pipe()
	ctx, cancel := context.WithCancel(e.ctx)
	req, _ = http.NewRequestWithContext(ctx, http.MethodPost, e.httpURL+"/ota-upload/"+tk.UploadID, pr)
	req.ContentLength = -1
	done := make(chan struct{})
	go func() {
		defer close(done)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_ = resp.Body.Close()
		}
	}()
	_, _ = pw.Write(bytes.Repeat([]byte{2}, 4096))
	cancel()
	_ = pw.Close()
	<-done
	e.wantStagingEmpty("a client gone")

	// A body that is no image: 400 with OtaUploadError, its slot freed.
	tk = e.initiateUpload()
	if status, body := e.post(http.MethodPost, "/ota-upload/"+tk.UploadID, []byte("not an image"), nil); status != http.StatusBadRequest ||
		body["error_code"] != float64(protocol.OtaUploadError) || !strings.HasPrefix(body["message"].(string), "Failed to store OTA image: ") ||
		strings.Contains(body["message"].(string), "/") {
		t.Errorf("no image: %d %v", status, body)
	}
	e.wantStagingEmpty("a refused image")

	// The slots: two issued, the third refused until one is spent.
	a, _ := e.initiateUpload(), e.initiateUpload()
	wantCode(t, e.client.Call(e.ctx, "initiate_ota_upload", nil, nil), protocol.OtaUploadError, "Too many OTA uploads in flight (limit 2)")
	if status, _ := e.post(http.MethodPost, "/ota-upload/"+a.UploadID, otaImage(t, 3), nil); status != http.StatusOK {
		t.Fatalf("upload: %d", status)
	}
	e.wantStagingEmpty("a stored image")
	// A slot again; and the id is the client's it was issued to
	// (loopback here).
	b := e.initiateUpload()
	rec := httptest.NewRecorder()
	other := httptest.NewRequest(http.MethodPost, "/ota-upload/"+b.UploadID, bytes.NewReader(otaImage(t, 4)))
	other.RemoteAddr = "192.0.2.1:4242"
	e.api.OTAUploadHandler().ServeHTTP(rec, other)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "issued to a different client") {
		t.Errorf("another client: %d %s", rec.Code, rec.Body)
	}
}

// slowBody sends chunks of data with a pause before each, then, with
// stall, pauses before the last one.
func slowBody(data []byte, chunk int, pause, stall time.Duration) io.Reader {
	pr, pw := io.Pipe()
	go func() {
		for len(data) > 0 {
			n := min(chunk, len(data))
			if n == len(data) && stall > 0 {
				time.Sleep(stall)
			} else {
				time.Sleep(pause)
			}
			if _, err := pw.Write(data[:n]); err != nil {
				return
			}
			data = data[n:]
		}
		_ = pw.Close()
	}()
	return pr
}

// TestOTAUploadSlowLink: under the daemon's server timeouts (shortened,
// as internal/daemon's TestServerTimeouts does) an upload that keeps
// moving outlasts ReadTimeout and stores; one that stalls past the idle
// bound is answered 408; Shutdown ends a pending read with 503.
func TestOTAUploadSlowLink(t *testing.T) {
	e := newEnv(t, envOptions{
		ota:       true,
		otaConfig: func(o *controllerapi.OTA) { o.UploadIdleTimeout = 400 * time.Millisecond },
		httpServer: func(s *http.Server) {
			s.ReadHeaderTimeout, s.ReadTimeout, s.IdleTimeout = time.Second, 200*time.Millisecond, 300*time.Millisecond
		},
	})
	upload := func(body io.Reader) (int, map[string]any, error) {
		tk := e.initiateUpload()
		req, _ := http.NewRequestWithContext(e.ctx, http.MethodPost, e.httpURL+"/ota-upload/"+tk.UploadID, body)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, nil, err
		}
		defer func() { _ = resp.Body.Close() }()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out, nil
	}
	img := otaImage(t, 2)
	if status, body, err := upload(slowBody(img, len(img)/8+1, 100*time.Millisecond, 0)); err != nil || status != http.StatusOK {
		t.Errorf("a slow, moving upload: %d %v %v", status, body, err)
	}
	if status, body, err := upload(slowBody(img, len(img)/2+1, 10*time.Millisecond, 1500*time.Millisecond)); err != nil ||
		status != http.StatusRequestTimeout || !strings.Contains(body["error"].(string), "stalled") {
		t.Errorf("a stalled upload: %d %v %v", status, body, err)
	}
	e.wantStagingEmpty("a stalled upload")

	type result struct {
		status int
		body   map[string]any
		err    error
	}
	got := make(chan result, 1)
	go func() {
		status, body, err := upload(slowBody(img, len(img)/2+1, 10*time.Millisecond, 10*time.Second))
		got <- result{status, body, err}
	}()
	time.Sleep(150 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := time.Now()
	e.api.Shutdown(ctx)
	select {
	case r := <-got:
		if r.err != nil || r.status != http.StatusServiceUnavailable {
			t.Errorf("an upload Shutdown cut: %d %v %v", r.status, r.body, r.err)
		}
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("the pending read ended after %v", d)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Shutdown did not end the pending read")
	}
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

// TestOTACommandArguments: update_node's software_version and the
// unknown node.
func TestOTACommandArguments(t *testing.T) {
	e := newEnv(t, envOptions{ota: true})
	for _, v := range []any{nil, "", "1.2.3", "v2", "-1", 0, -1, 1.5, int64(1 << 33), "99999999999", true} {
		wantCode(t, e.client.Call(e.ctx, "update_node", map[string]any{"node_id": 1, "software_version": v}, nil), protocol.InvalidArguments, "software_version")
	}
	wantCode(t, e.client.Call(e.ctx, "update_node", map[string]any{"node_id": 4242, "software_version": 2}, nil), protocol.NodeNotExists, "4242")
	wantCode(t, e.client.Call(e.ctx, "check_node_update", map[string]any{"node_id": 4242}, nil), protocol.NodeNotExists, "4242")
	wantCode(t, e.client.Call(e.ctx, "check_node_update", nil, nil), protocol.InvalidArguments, "node_id is required")
}
