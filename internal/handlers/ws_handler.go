package handlers

import (
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
)

// ServeAuctionWS upgrades the connection and subscribes it to live
// bidPlaced broadcasts for the given auction.
func (s *Server) ServeAuctionWS(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid auction id")
		return
	}
	s.Hub.ServeWS(w, r, id)
}
