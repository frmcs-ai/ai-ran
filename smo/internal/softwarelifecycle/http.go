// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package softwarelifecycle

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

type ReleaseExecutor interface {
	Dispatch(DispatchRequest) (ExecutorStatus, error)
	Status(string) (ExecutorStatus, error)
	Control(string, string) (ExecutorStatus, error)
	Inventory() ([]SoftwareInventoryItem, error)
}

type Handler struct {
	Executor     ReleaseExecutor
	BearerToken  string
	MaxBodyBytes int64
}

func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if h.Executor == nil || h.MaxBodyBytes <= 0 || h.BearerToken == "" {
		http.Error(w, "release executor is not configured", http.StatusServiceUnavailable)
		return
	}
	if !validBearer(r.Header.Get("Authorization"), h.BearerToken) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="software-release-executor"`)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	prefix := "/api/v1/software-releases/"
	if !strings.HasPrefix(r.URL.Path, prefix) {
		http.NotFound(w, r)
		return
	}
	suffix := strings.Trim(strings.TrimPrefix(r.URL.Path, prefix), "/")
	if suffix == "inventory" {
		if r.Method != http.MethodGet {
			methodNotAllowed(w, http.MethodGet)
			return
		}
		items, err := h.Executor.Inventory()
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, InventoryDocument{SchemaVersion: InventorySchema, Items: items})
		return
	}
	parts := strings.Split(suffix, "/")
	if len(parts) == 1 && parts[0] == "executions" {
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		if contentType := strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]); contentType != "application/json" {
			http.Error(w, "Content-Type must be application/json", http.StatusUnsupportedMediaType)
			return
		}
		request, err := decodeDispatch(w, r, h.MaxBodyBytes)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if r.Header.Get("Idempotency-Key") != request.ExecutionID {
			http.Error(w, "Idempotency-Key must equal executionId", http.StatusBadRequest)
			return
		}
		status, err := h.Executor.Dispatch(request)
		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		writeJSON(w, http.StatusAccepted, status)
		return
	}
	if len(parts) >= 2 && len(parts) <= 3 && parts[0] == "executions" && idPattern.MatchString(parts[1]) {
		if len(parts) == 2 {
			if r.Method != http.MethodGet {
				methodNotAllowed(w, http.MethodGet)
				return
			}
			status, err := h.Executor.Status(parts[1])
			if err != nil {
				http.Error(w, err.Error(), http.StatusNotFound)
				return
			}
			writeJSON(w, http.StatusOK, status)
			return
		}
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, h.MaxBodyBytes)
		var empty struct{}
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&empty); err != nil {
			http.Error(w, "control body must be an empty JSON object", http.StatusBadRequest)
			return
		}
		if err := requireJSONEOF(decoder); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		status, err := h.Executor.Control(parts[1], parts[2])
		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		writeJSON(w, http.StatusOK, status)
		return
	}
	http.NotFound(w, r)
}

func decodeDispatch(w http.ResponseWriter, r *http.Request, maxBytes int64) (DispatchRequest, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var request DispatchRequest
	if err := decoder.Decode(&request); err != nil {
		return request, err
	}
	if err := requireJSONEOF(decoder); err != nil {
		return request, err
	}
	return request, nil
}
func requireJSONEOF(decoder *json.Decoder) error {
	var extra any
	err := decoder.Decode(&extra)
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err == nil {
		return errors.New("multiple JSON values are not allowed")
	}
	return err
}
func validBearer(header, token string) bool {
	if !strings.HasPrefix(header, "Bearer ") {
		return false
	}
	presented := strings.TrimPrefix(header, "Bearer ")
	return len(presented) == len(token) && subtle.ConstantTimeCompare([]byte(presented), []byte(token)) == 1
}
func methodNotAllowed(w http.ResponseWriter, method string) {
	w.Header().Set("Allow", method)
	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
}
func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func strictDecode(raw []byte, destination any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return err
	}
	return requireJSONEOF(decoder)
}
