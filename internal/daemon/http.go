// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

// Package daemon is the composition root of fabric-server: the flags, the
// controller and the controller half of the API, the node and the bridge
// half, the HTTP listener and its routes. cmd/fabric-server is a thin
// main around [Run].
package daemon

import (
	"bytes"
	"encoding/json"
	"expvar"
	"net/http"
	"strings"

	"thingfabric.dev/go-fabric-ui/fabricui"

	"thingfabric.dev/go-fabric-server/bridgeapi"
	"thingfabric.dev/go-fabric-server/controllerapi"
	"thingfabric.dev/go-fabric-server/protocol"
	"thingfabric.dev/go-fabric-server/protocol/schema"
)

// Mux is a test seam (SR-P3-api-11): the API listener's handler as Run
// composes it ([apiHandler] on a loopback TCP listener, so the Host check
// runs on a tokenless one), with the controller half api and the default
// node's bridge half br (nil serves none). It is exported because the
// halves' integration tests are external test packages
// (controllerapi_test, bridgeapi_test) that drive the daemon's surface,
// and a Go test cannot reach another package's unexported names; an
// internal helper package would still need this package to export the
// composition. No production code calls it (internal/arch's testLayers
// admit the upward test import).
func Mux(api *controllerapi.Server, br *bridgeapi.Server, token string) http.Handler {
	routes := newBridgeRoutes()
	if br != nil {
		routes = newBridgeRoutes(routeHalf{Key: fabricui.DefaultNodeKey, Server: br})
	}
	h, err := apiHandler(Config{Token: token}, protocol.Listen{Network: "tcp", Address: "127.0.0.1:0"}, api, routes, nil)
	if err != nil {
		panic(err) // the loopback list without --listen-allowed-hosts parses
	}
	return h
}

// muxRoutes is the server's HTTP surface: the routes of [apiRoutes],
// every one behind the token when one is set.
func muxRoutes(api *controllerapi.Server, bridges *bridgeRoutes, backup *hotBackup, token, version string) http.Handler {
	mux := http.NewServeMux()
	for _, r := range apiRoutes(api, bridges, backup, version) {
		mux.Handle(r.pattern, r.handler)
	}
	return protocol.RequireToken(token, mux)
}

// route is one pattern of the API surface and its handler.
type route struct {
	pattern string
	handler http.Handler
}

// apiRoutes are the server's HTTP routes: /ws (the controller half),
// /bridge (the default node's bridge half, the first of bridges) and
// /bridge/<key> (each node's, the default's too, looked up per request:
// a registry node's appears when it is created and is gone, 404, once it
// is deleted), /ota-upload/<upload_id> (the controller half's OTA upload),
// GET /health, GET /metrics (the daemon's expvar variables,
// metricsHandler), GET /schema (the
// generated JSON Schema of the values), GET /schema/declaration (the
// bridge half's declaration), POST and DELETE /backup/snapshot (the
// hot backup's snapshots, hotBackup; not served without one). muxRoutes
// puts every one behind the
// token, and TestEveryRouteBehindTheToken asks each without it. A nil
// api is not served, nor /bridge without a default half; /health is
// healthy when every half served is, and its device_count sums the
// nodes'.
func apiRoutes(api *controllerapi.Server, bridges *bridgeRoutes, backup *hotBackup, version string) []route {
	var routes []route
	if backup != nil {
		routes = append(routes, route{"/backup/snapshot", backup.handler()})
	}
	if api != nil {
		// The OTA upload (decision 76): POST /ota-upload/<upload_id>; the
		// handler answers a bare /ota-upload 404 and every other method
		// 405, and is not served (404) with --disable-ota.
		upload := api.OTAUploadHandler()
		routes = append(routes, route{"/ws", api}, route{"/ota-upload", upload}, route{"/ota-upload/", upload})
	}
	if bridges.get("") != nil {
		routes = append(routes, route{"/bridge", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			bridges.get("").ServeHTTP(w, r)
		})}, route{"/bridge/{key}", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := r.PathValue("key")
			if key == "" {
				http.NotFound(w, r)
				return
			}
			srv := bridges.get(key)
			if srv == nil {
				http.NotFound(w, r)
				return
			}
			srv.ServeHTTP(w, r)
		})})
	}
	health := func(w http.ResponseWriter, _ *http.Request) {
		halves := bridges.all()
		healthy, nodes := api != nil || len(halves) > 0, 0
		body := map[string]any{"version": version}
		if api != nil {
			var ok bool
			ok, nodes = api.Health()
			healthy = healthy && ok
		}
		body["node_count"] = nodes
		if len(halves) > 0 {
			devices := 0
			for _, b := range halves {
				ok, n := b.Server.Health()
				healthy = healthy && ok
				devices += n
			}
			body["device_count"] = devices
		}
		body["healthy"] = healthy
		w.Header().Set("Content-Type", "application/json")
		if !healthy {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		_ = json.NewEncoder(w).Encode(body)
	}
	return append(routes,
		route{"GET /health", http.HandlerFunc(health)},
		route{"GET /metrics", http.HandlerFunc(metricsHandler)},
		route{"GET /schema", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/schema+json")
			w.Header().Set("X-Go-Fabric-Version", schema.GoFabricVersion)
			_, _ = w.Write(schema.JSONSchema())
		})},
		route{"GET /schema/declaration", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/schema+json")
			w.Header().Set("X-Go-Fabric-Version", schema.GoFabricVersion)
			_, _ = w.Write(schema.DeclarationSchema())
		})},
	)
}

// metricsPrefix is the prefix of the daemon's own expvar variables (the
// controller's, each bridge half's, /ws's).
const metricsPrefix = "fabricserver."

// metricsHandler is GET /metrics: one JSON object in expvar's shape with
// the variables under metricsPrefix and memstats, nothing else.
// expvar.Handler would also publish cmdline — the daemon's arguments, so
// --bridge-passcode and --token when they are given as flags.
func metricsHandler(w http.ResponseWriter, _ *http.Request) {
	var b bytes.Buffer
	b.WriteString("{\n")
	first := true
	expvar.Do(func(kv expvar.KeyValue) {
		if kv.Key != "memstats" && !strings.HasPrefix(kv.Key, metricsPrefix) {
			return
		}
		key, err := json.Marshal(kv.Key)
		if err != nil {
			return
		}
		if !first {
			b.WriteString(",\n")
		}
		first = false
		b.Write(key)
		b.WriteString(": ")
		b.WriteString(kv.Value.String())
	})
	b.WriteString("\n}\n")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write(b.Bytes())
}
