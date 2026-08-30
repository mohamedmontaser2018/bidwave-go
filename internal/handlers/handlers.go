// Package handlers wires BidWave's HTTP + WebSocket API to the bidding
// service and store.
package handlers

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/mohamedmontaser2018/bidwave-go/internal/auth"
	"github.com/mohamedmontaser2018/bidwave-go/internal/bidding"
	"github.com/mohamedmontaser2018/bidwave-go/internal/store"
	"github.com/mohamedmontaser2018/bidwave-go/internal/ws"
)

// Server bundles everything HTTP handlers need.
type Server struct {
	Store       *store.Store
	Bidding     *bidding.Service
	Hub         *ws.Hub
	JWTSecret   []byte
	JWTTTL      time.Duration
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func userIDOrUnauthorized(w http.ResponseWriter, r *http.Request) (int64, bool) {
	uid, ok := auth.UserIDFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return 0, false
	}
	return uid, true
}
