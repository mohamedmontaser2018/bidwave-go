package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/mohamedmontaser2018/bidwave-go/internal/store"
)

func auctionIDFromPath(r *http.Request) (int64, error) {
	return strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
}

func (s *Server) ListAuctions(w http.ResponseWriter, r *http.Request) {
	auctions, err := s.Store.ListAuctions(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not list auctions")
		return
	}
	writeJSON(w, http.StatusOK, auctions)
}

func (s *Server) GetAuction(w http.ResponseWriter, r *http.Request) {
	id, err := auctionIDFromPath(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid auction id")
		return
	}
	a, err := s.Store.GetAuction(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "auction not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not fetch auction")
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *Server) ListAuctionBids(w http.ResponseWriter, r *http.Request) {
	id, err := auctionIDFromPath(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid auction id")
		return
	}
	bids, err := s.Store.ListBidsByAuction(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not list bids")
		return
	}
	writeJSON(w, http.StatusOK, bids)
}

type createAuctionRequest struct {
	ItemName      string  `json:"itemName"`
	Description   string  `json:"description"`
	StartingPrice float64 `json:"startingPrice"`
	DurationSecs  int     `json:"durationSeconds"`
}

func (s *Server) CreateAuction(w http.ResponseWriter, r *http.Request) {
	uid, ok := userIDOrUnauthorized(w, r)
	if !ok {
		return
	}
	var req createAuctionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if req.ItemName == "" || req.StartingPrice <= 0 || req.DurationSecs <= 0 {
		writeError(w, http.StatusBadRequest, "itemName, positive startingPrice, and positive durationSeconds are required")
		return
	}

	endTime := time.Now().Add(time.Duration(req.DurationSecs) * time.Second)
	a, err := s.Store.CreateAuction(r.Context(), uid, req.ItemName, req.Description, req.StartingPrice, endTime)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not create auction")
		return
	}
	writeJSON(w, http.StatusCreated, a)
}
