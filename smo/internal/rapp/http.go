// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rapp

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// installRoutes mounts the R1 HTTP/JSON adapter onto `mux`. Routes
// mirror the O-RAN.WG2.R1-GAP service categories at a high level:
//
//	POST /rapps                       register
//	DELETE /rapps/{id}                unregister
//	GET    /rapps                     list
//	GET    /rapps/{id}/events         SSE stream
//	POST   /rapps/publish             test/debug — push an event
func (h *Hub) installRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/rapps", h.dispatchRApps)
	mux.HandleFunc("/rapps/", h.dispatchRAppByID)
	mux.HandleFunc("/rapps/publish", h.handlePublish)
}

func (h *Hub) dispatchRApps(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		h.handleRegister(w, r)
	case http.MethodGet:
		h.handleList(w, r)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (h *Hub) dispatchRAppByID(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/rapps/")
	if rest == "" || rest == "publish" {
		http.NotFound(w, r)
		return
	}
	id, sep := splitFirst(rest, "/")
	idNum, err := strconv.ParseUint(id, 10, 64)
	if err != nil {
		http.Error(w, "bad rapp id", http.StatusBadRequest)
		return
	}
	rid := RAppID(idNum)
	switch sep {
	case "":
		if r.Method == http.MethodDelete {
			h.Unregister(rid)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	case "events":
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		h.handleEvents(w, r, rid)
	default:
		http.NotFound(w, r)
	}
}

func (h *Hub) handleRegister(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name      string   `json:"name"`
		Services  []string `json:"services"`
		InboxSize int      `json:"inbox_size"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "bad body: "+err.Error(), http.StatusBadRequest)
		return
	}
	id, _ := h.Register(body.Name, body.Services, body.InboxSize)
	writeJSON(w, http.StatusCreated, map[string]any{"id": id})
}

func (h *Hub) handleList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.List())
}

func (h *Hub) handleEvents(w http.ResponseWriter, r *http.Request, id RAppID) {
	h.mu.RLock()
	rapp, ok := h.rapps[id]
	h.mu.RUnlock()
	if !ok {
		http.Error(w, "unknown rapp id", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	flusher, _ := w.(http.Flusher)

	enc := json.NewEncoder(w)
	for {
		select {
		case ev, ok := <-rapp.inbox:
			if !ok {
				return
			}
			_, _ = fmt.Fprint(w, "data: ")
			if err := enc.Encode(ev); err != nil {
				return
			}
			_, _ = fmt.Fprint(w, "\n")
			if flusher != nil {
				flusher.Flush()
			}
		case <-r.Context().Done():
			return
		}
	}
}

func (h *Hub) handlePublish(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, h.cfg.MaxRequestBodyBytes))
	if err != nil {
		http.Error(w, "read: "+err.Error(), http.StatusBadRequest)
		return
	}
	var ev struct {
		Service string          `json:"service"`
		Type    string          `json:"type"`
		Body    json.RawMessage `json:"body"`
	}
	if err := json.Unmarshal(body, &ev); err != nil {
		http.Error(w, "bad body: "+err.Error(), http.StatusBadRequest)
		return
	}
	h.Publish(Event{Service: ev.Service, Type: ev.Type, Body: ev.Body})
	w.WriteHeader(http.StatusAccepted)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func splitFirst(s, sep string) (string, string) {
	for i := 0; i+len(sep) <= len(s); i++ {
		if s[i:i+len(sep)] == sep {
			return s[:i], s[i+len(sep):]
		}
	}
	return s, ""
}
