// Package server provides the ConfigVault HTTP server with WebSocket support.
package server

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/mux"
	"github.com/gorilla/websocket"

	"github.com/itsPremkumar/configvault/crdt"
	"github.com/itsPremkumar/configvault/store"
)

// Server is the ConfigVault HTTP server.
type Server struct {
	router     *mux.Router
	store      *store.Store
	upgrader   websocket.Upgrader
	clients    map[*websocket.Conn]bool
	clientsMu  sync.RWMutex
	replicator *crdt.Replicator
	longPoll   *LongPoller
}

// NewServer creates a new ConfigVault server.
func NewServer(s *store.Store, replicator *crdt.Replicator) *Server {
	srv := &Server{
		router:     mux.NewRouter(),
		store:      s,
		upgrader:   websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }},
		clients:    make(map[*websocket.Conn]bool),
		replicator: replicator,
		longPoll:   NewLongPoller(),
	}
	srv.routes()
	go srv.broadcastLoop()
	return srv
}

// Router returns the server's mux router.
func (s *Server) Router() *mux.Router {
	return s.router
}

func (s *Server) routes() {
	// Config CRUD
	s.router.HandleFunc("/api/v1/configs", s.handleCreateConfig).Methods("POST")
	s.router.HandleFunc("/api/v1/configs", s.handleListConfigs).Methods("GET")
	s.router.HandleFunc("/api/v1/configs/{path:.*}", s.handleGetConfig).Methods("GET")
	s.router.HandleFunc("/api/v1/configs/{path:.*}", s.handleUpdateConfig).Methods("PUT")
	s.router.HandleFunc("/api/v1/configs/{path:.*}", s.handleDeleteConfig).Methods("DELETE")

	// Versioning
	s.router.HandleFunc("/api/v1/configs/{path:.*}/versions", s.handleGetVersions).Methods("GET")
	s.router.HandleFunc("/api/v1/configs/{path:.*}/rollback", s.handleRollback).Methods("POST")
	s.router.HandleFunc("/api/v1/configs/{path:.*}/diff", s.handleDiff).Methods("GET")

	// Real-time
	s.router.HandleFunc("/ws", s.handleWebSocket)
	s.router.HandleFunc("/api/v1/poll", s.handleLongPoll).Methods("GET", "POST")

	// Replication
	s.router.HandleFunc("/api/v1/replication/events", s.handleReplicationEvents).Methods("GET")
	s.router.HandleFunc("/api/v1/replication/push", s.handleReplicationPush).Methods("POST")
	s.router.HandleFunc("/api/v1/replication/regions", s.handleListRegions).Methods("GET")

	// Audit
	s.router.HandleFunc("/api/v1/audit", s.handleAuditLog).Methods("GET")

	// Health
	s.router.HandleFunc("/health", s.handleHealth).Methods("GET")
	s.router.HandleFunc("/ready", s.handleReadiness).Methods("GET")
}

// --- Config CRUD ---

func (s *Server) handleCreateConfig(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path     string `json:"path"`
		Value    string `json:"value"`
		IsSecret bool   `json:"is_secret"`
		User     string `json:"user"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.User == "" {
		req.User = "system"
	}

	cfg, err := s.store.Create(req.Path, req.Value, req.IsSecret, req.User)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}

	s.broadcast("create", cfg.Path, cfg)
	s.replicator.LocalUpdate(cfg.Path, cfg.Value, "create")
	writeJSON(w, http.StatusCreated, cfg)
}

func (s *Server) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	path := muxVars(r)["path"]
	decrypt := r.URL.Query().Get("decrypt") == "true"

	cfg, err := s.store.Get(path, decrypt)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) handleUpdateConfig(w http.ResponseWriter, r *http.Request) {
	path := muxVars(r)["path"]
	var req struct {
		Value string `json:"value"`
		User  string `json:"user"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.User == "" {
		req.User = "system"
	}

	cfg, err := s.store.Update(path, req.Value, req.User)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}

	s.broadcast("update", cfg.Path, cfg)
	s.replicator.LocalUpdate(cfg.Path, cfg.Value, "update")
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) handleDeleteConfig(w http.ResponseWriter, r *http.Request) {
	path := muxVars(r)["path"]
	user := r.URL.Query().Get("user")
	if user == "" {
		user = "system"
	}

	if err := s.store.Delete(path, user); err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}

	s.broadcast("delete", path, nil)
	s.replicator.LocalUpdate(path, "", "delete")
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted", "path": path})
}

func (s *Server) handleListConfigs(w http.ResponseWriter, r *http.Request) {
	prefix := r.URL.Query().Get("prefix")
	configs := s.store.List(prefix)
	writeJSON(w, http.StatusOK, configs)
}

// --- Versioning ---

func (s *Server) handleGetVersions(w http.ResponseWriter, r *http.Request) {
	path := muxVars(r)["path"]
	versions := s.store.GetVersions(path)
	writeJSON(w, http.StatusOK, versions)
}

func (s *Server) handleRollback(w http.ResponseWriter, r *http.Request) {
	path := muxVars(r)["path"]
	var req struct {
		Version int    `json:"version"`
		User    string `json:"user"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.User == "" {
		req.User = "system"
	}

	cfg, err := s.store.Rollback(path, req.Version, req.User)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	s.broadcast("rollback", cfg.Path, cfg)
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) handleDiff(w http.ResponseWriter, r *http.Request) {
	path := muxVars(r)["path"]
	from := 0
	to := 0
	fmt.Sscanf(r.URL.Query().Get("from"), "%d", &from)
	fmt.Sscanf(r.URL.Query().Get("to"), "%d", &to)

	diff, err := s.store.Diff(path, from, to)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, diff)
}

// --- Real-time: WebSocket ---

func (s *Server) handleWebSocket(w http.ResponseWriter, r *http.Request) {
	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("websocket upgrade failed: %v", err)
		return
	}

	s.clientsMu.Lock()
	s.clients[conn] = true
	s.clientsMu.Unlock()

	defer func() {
		s.clientsMu.Lock()
		delete(s.clients, conn)
		s.clientsMu.Unlock()
		conn.Close()
	}()

	// Subscribe to config changes
	for {
		var msg struct {
			Action string `json:"action"` // subscribe, unsubscribe
			Path   string `json:"path"`
		}
		if err := conn.ReadJSON(&msg); err != nil {
			return
		}
		// In production: track per-connection subscriptions
	}
}

// --- Long Polling ---

func (s *Server) handleLongPoll(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Paths    []string `json:"paths"`
		Version  int      `json:"version"`
		Timeout  int      `json:"timeout"`
	}
	if r.Method == "POST" {
		json.NewDecoder(r.Body).Decode(&req)
	}

	if req.Timeout == 0 {
		req.Timeout = 30
	}

	changes := s.longPoll.WaitForChanges(req.Paths, req.Version, time.Duration(req.Timeout)*time.Second)
	writeJSON(w, http.StatusOK, changes)
}

// --- Replication ---

func (s *Server) handleReplicationEvents(w http.ResponseWriter, r *http.Request) {
	events := s.replicator.GetEvents()
	writeJSON(w, http.StatusOK, events)
}

func (s *Server) handleReplicationPush(w http.ResponseWriter, r *http.Request) {
	var evt crdt.ReplicationEvent
	if err := json.NewDecoder(r.Body).Decode(&evt); err != nil {
		writeError(w, http.StatusBadRequest, "invalid event")
		return
	}
	s.replicator.ApplyRemoteUpdate(&evt)
	writeJSON(w, http.StatusOK, map[string]string{"status": "applied"})
}

func (s *Server) handleListRegions(w http.ResponseWriter, r *http.Request) {
	regions := s.replicator.GetRegions()
	writeJSON(w, http.StatusOK, regions)
}

// --- Audit ---

func (s *Server) handleAuditLog(w http.ResponseWriter, r *http.Request) {
	entries := s.store.GetAuditLog()
	writeJSON(w, http.StatusOK, entries)
}

// --- Health ---

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "healthy"})
}

func (s *Server) handleReadiness(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"status":    "ready",
		"replicas":  len(s.replicator.GetRegions()),
		"healthy":   s.replicator.IsHealthy(),
		"timestamp": time.Now().UTC(),
	})
}

// --- Helpers ---

type broadcastMsg struct {
	Action string      `json:"action"`
	Path   string      `json:"path"`
	Data   interface{} `json:"data"`
}

func (s *Server) broadcast(action, path string, data interface{}) {
	s.clientsMu.RLock()
	defer s.clientsMu.RUnlock()

	msg := broadcastMsg{Action: action, Path: path, Data: data}
	for conn := range s.clients {
		if err := conn.WriteJSON(msg); err != nil {
			// Client disconnected; cleanup on next iteration
		}
	}
}

func (s *Server) broadcastLoop() {
	// Production: consume from replicator channel and broadcast
}

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func muxVars(r *http.Request) map[string]string {
	vars := mux.Vars(r)
	if path, ok := vars["path"]; ok {
		// gorilla/mux strips leading slash, reconstruct full path
		vars["path"] = strings.TrimLeft(path, "/")
	}
	return vars
}

// LongPoller implements long-polling for config changes.
type LongPoller struct {
	mu       sync.Mutex
	waiters  []chan []store.Config
	version  int
	changes  []store.Config
}

// NewLongPoller creates a new long poller.
func NewLongPoller() *LongPoller {
	return &LongPoller{
		waiters: make([]chan []store.Config, 0),
		changes: make([]store.Config, 0),
	}
}

// WaitForChanges blocks until changes are available or timeout.
func (lp *LongPoller) WaitForChanges(paths []string, sinceVersion int, timeout time.Duration) []store.Config {
	lp.mu.Lock()
	
	// Check if there are already new changes
	if sinceVersion < lp.version {
		result := filterByPaths(lp.changes, paths)
		lp.mu.Unlock()
		return result
	}

	// Wait for changes
	ch := make(chan []store.Config, 1)
	lp.waiters = append(lp.waiters, ch)
	lp.mu.Unlock()

	select {
	case changes := <-ch:
		return filterByPaths(changes, paths)
	case <-time.After(timeout):
		return []store.Config{}
	}
}

func filterByPaths(changes []store.Config, paths []string) []store.Config {
	if len(paths) == 0 {
		return changes
	}
	result := make([]store.Config, 0)
	for _, c := range changes {
		for _, p := range paths {
			if strings.HasPrefix(c.Path, p) {
				result = append(result, c)
				break
			}
		}
	}
	return result
}
