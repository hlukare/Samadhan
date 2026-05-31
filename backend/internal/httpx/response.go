// Package httpx is the HTTP plumbing shared by every Go service:
// canonical error response shape, JSON helpers, and middleware.
package httpx

import (
	"encoding/json"
	"net/http"
)

// errorBody is the canonical error response shape (mirrors the
// `Error` schema in contracts/openapi/ai-service.v1.yaml).
type errorBody struct {
	ErrorCode string `json:"error_code"`
	Message   string `json:"message,omitempty"`
	TraceID   string `json:"trace_id,omitempty"`
}

// WriteError writes a structured JSON error. `message` MUST NOT contain PII;
// log internal detail separately and surface only a generic message + trace_id.
func WriteError(w http.ResponseWriter, status int, code, msg string) {
	WriteErrorWithTrace(w, status, code, msg, "")
}

// WriteErrorWithTrace is the explicit form when the caller already has trace_id.
// Most callers use WriteError; the AccessLog middleware echoes X-Request-Id
// independently.
func WriteErrorWithTrace(w http.ResponseWriter, status int, code, msg, traceID string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(errorBody{
		ErrorCode: code,
		Message:   msg,
		TraceID:   traceID,
	})
}

// WriteJSON writes any value as a JSON response.
func WriteJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
