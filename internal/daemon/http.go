// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

// Package daemon is the composition root of fabric-server: the flags, the
// controller and the controller half of the API, the node and the bridge
// half, the HTTP listener and its routes. cmd/fabric-server is a thin
// main around [Run].
package daemon

import (
	"encoding/json"
	"expvar"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"

	"thingfabric.dev/go-fabric-ui/fabricui"

	"thingfabric.dev/go-fabric-server/bridgeapi"
	"thingfabric.dev/go-fabric-server/controllerapi"
	"thingfabric.dev/go-fabric-server/protocol"
	"thingfabric.dev/go-fabric-server/protocol/schema"
)

// Mux is a test seam: the API listener's handler as Run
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
	h, err := apiHandler(Config{Token: token}, protocol.Listen{Network: "tcp", Address: "127.0.0.1:0"}, newAPISurface(api, routes), nil)
	if err != nil {
		panic(err) // the loopback list without --listen-allowed-hosts parses
	}
	return h
}

// apiSurface is what the API's routes answer from: the controller half, which
// may come up while the daemon serves, the bridge halves and the state of the
// parts.
type apiSurface struct {
	// controller: the controller half was asked for, so its routes exist;
	// api is nil until it is up.
	controller bool
	// bridge: so was the bridge half; its routes exist though it may have no
	// node (a setting that refuses it).
	bridge  bool
	api     atomic.Pointer[controllerapi.Server]
	bridges *bridgeRoutes
	parts   *partLedger
	// stopping: the daemon's stop began.
	stopping atomic.Bool
}

// newAPISurface is the surface of the halves given; a nil api serves no
// controller half.
func newAPISurface(api *controllerapi.Server, bridges *bridgeRoutes) *apiSurface {
	s := &apiSurface{controller: api != nil, bridge: len(bridges.all()) > 0, bridges: bridges}
	if api != nil {
		s.api.Store(api)
	}
	return s
}

// muxRoutes is the server's HTTP surface: the routes of [apiRoutes],
// every one behind the token when one is set.
func muxRoutes(s *apiSurface, token, version string, log *slog.Logger) http.Handler {
	mux := http.NewServeMux()
	for _, r := range apiRoutes(s, version) {
		mux.Handle(r.pattern, r.handler)
	}
	return protocol.RequireToken(token, mux, log)
}

// route is one pattern of the API surface and its handler.
type route struct {
	pattern string
	handler http.Handler
}

// notServing answers a route of a half that is not up: 503, with the way to
// the reason (GET /health names the part).
func notServing(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "5")
	http.Error(w, "this half does not serve: GET /health names the reason", http.StatusServiceUnavailable)
}

// ofController serves pick of the controller half, looked up per request.
func (s *apiSurface) ofController(pick func(*controllerapi.Server) http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api := s.api.Load()
		if api == nil {
			notServing(w)
			return
		}
		pick(api).ServeHTTP(w, r)
	})
}

// ofBridge serves the bridge half of the request's node key ("" is the default
// node's), looked up per request: 404 for no such node, 503 for one that is not
// up.
func (s *apiSurface) ofBridge(w http.ResponseWriter, r *http.Request, key string) {
	switch srv, known := s.bridges.find(key); {
	case srv != nil:
		srv.ServeHTTP(w, r)
	case known || key == "":
		notServing(w)
	default:
		http.NotFound(w, r)
	}
}

// apiRoutes are the server's HTTP routes: /ws (the controller half),
// /bridge (the default node's bridge half, the first of bridges) and
// /bridge/<key> (each node's, the default's too, looked up per request:
// a registry node's appears when it is created and is gone, 404, once it
// is deleted), /ota-upload/<upload_id> (the controller half's OTA upload),
// GET /health, GET /metrics (the daemon's expvar variables,
// metricsHandler), GET /schema (the
// generated JSON Schema of the values), GET /schema/declaration (the
// bridge half's declaration). muxRoutes puts every one behind the
// token, and TestEveryRouteBehindTheToken asks each without it. A half
// that was not asked for has no route; one that is not up answers 503.
func apiRoutes(s *apiSurface, version string) []route {
	var routes []route
	if s.controller {
		// The OTA upload: POST /ota-upload/<upload_id>; the
		// handler answers a bare /ota-upload 404 and every other method
		// 405, and is not served (404) with --disable-ota.
		upload := s.ofController((*controllerapi.Server).OTAUploadHandler)
		routes = append(routes, route{"/ws", s.ofController(func(api *controllerapi.Server) http.Handler { return api })},
			route{"/ota-upload", upload}, route{"/ota-upload/", upload})
	}
	if s.bridge {
		routes = append(routes, route{"/bridge", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			s.ofBridge(w, r, "")
		})}, route{"/bridge/{key}", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := r.PathValue("key")
			if key == "" {
				http.NotFound(w, r)
				return
			}
			s.ofBridge(w, r, key)
		})})
	}
	return append(routes,
		route{"GET /health", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			body := s.health()
			body.Version = version
			w.Header().Set("Content-Type", "application/json")
			if !body.Healthy {
				w.WriteHeader(http.StatusServiceUnavailable)
			}
			_ = json.NewEncoder(w).Encode(body)
		})},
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

// The values of health's Status.
const (
	healthOK = "ok"
	// healthDegraded: something serves, and a part that should does not.
	healthDegraded = "degraded"
	// healthUnavailable: no half serves.
	healthUnavailable = "unavailable"
	healthStopping    = "stopping"
)

// health is GET /health's answer: 200 while a half serves, whatever else does
// not (Missing names it): a restart, which is what a supervisor does on a 503,
// would take down the half that works.
type health struct {
	Version     string `json:"version"`
	Healthy     bool   `json:"healthy"`
	Status      string `json:"status"`
	NodeCount   int    `json:"node_count"`
	DeviceCount *int   `json:"device_count,omitempty"`
	Missing     []part `json:"missing,omitempty"`
}

func (s *apiSurface) health() health {
	h := health{Status: healthUnavailable, Missing: s.parts.missing()}
	if api := s.api.Load(); api != nil {
		h.Healthy, h.NodeCount = api.Health()
	}
	if s.bridge {
		devices := 0
		for _, srv := range s.bridges.servers() {
			ok, n := srv.Health()
			h.Healthy = h.Healthy || ok
			devices += n
		}
		h.DeviceCount = &devices
	}
	switch {
	case s.stopping.Load():
		h.Healthy, h.Status = false, healthStopping
	case h.Healthy && len(h.Missing) > 0:
		h.Status = healthDegraded
	case h.Healthy:
		h.Status = healthOK
	}
	return h
}

// metricsPrefix is the prefix of the daemon's own expvar variables (the
// controller's, each bridge half's, /ws's).
const metricsPrefix = "fabricserver."

// metricsHandler is GET /metrics: one JSON object in expvar's shape with
// the variables under metricsPrefix and memstats, nothing else.
// expvar.Handler would also publish cmdline — the daemon's arguments, so
// --bridge-passcode and --token when they are given as flags.
func metricsHandler(w http.ResponseWriter, _ *http.Request) {
	vars := map[string]json.RawMessage{}
	expvar.Do(func(v expvar.KeyValue) {
		if v.Key == "memstats" || strings.HasPrefix(v.Key, metricsPrefix) {
			vars[v.Key] = json.RawMessage(v.Value.String())
		}
	})
	body, err := json.Marshal(vars)
	if err != nil {
		http.Error(w, "a metric is not JSON", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write(body)
}
