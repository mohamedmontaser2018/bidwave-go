package handlers

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/mohamedmontaser2018/bidwave-go/internal/bidding"
	"github.com/mohamedmontaser2018/bidwave-go/internal/ws"
)

type placeBidRequest struct {
	Amount float64 `json:"amount"`
}

// PlaceBid places a bid via the atomic bidding.Service and, on success,
// broadcasts a bidPlaced WebSocket message to everyone watching the
// auction.
func (s *Server) PlaceBid(w http.ResponseWriter, r *http.Request) {
	uid, ok := userIDOrUnauthorized(w, r)
	if !ok {
		return
	}
	auctionID, err := auctionIDFromPath(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid auction id")
		return
	}
	var req placeBidRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if req.Amount <= 0 {
		writeError(w, http.StatusBadRequest, "amount must be positive")
		return
	}

	result, err := s.Bidding.PlaceBid(r.Context(), auctionID, uid, req.Amount)
	if err != nil {
		var tooLow *bidding.BidTooLowError
		var notFound *bidding.AuctionNotFoundError
		var ended *bidding.AuctionEndedError
		switch {
		case errors.As(err, &tooLow):
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":          "bid_too_low",
				"message":        tooLow.Error(),
				"currentHighest": tooLow.CurrentHighest,
			})
		case errors.As(err, &notFound):
			writeError(w, http.StatusNotFound, notFound.Error())
		case errors.As(err, &ended):
			writeError(w, http.StatusConflict, ended.Error())
		default:
			writeError(w, http.StatusInternalServerError, "could not place bid")
		}
		return
	}

	bidderName := ""
	if u, err := s.Store.GetUserByID(r.Context(), uid); err == nil {
		bidderName = u.Name
	}

	s.Hub.Broadcast(auctionID, ws.BidPlacedMessage{
		Type:       "bidPlaced",
		AuctionID:  auctionID,
		Amount:     result.Bid.Amount,
		BidderID:   uid,
		BidderName: bidderName,
		EndTime:    result.Auction.EndTime,
		Extended:   result.Extended,
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"auction":  result.Auction,
		"bid":      result.Bid,
		"extended": result.Extended,
	})
}

func (s *Server) ListMyBids(w http.ResponseWriter, r *http.Request) {
	uid, ok := userIDOrUnauthorized(w, r)
	if !ok {
		return
	}
	bids, err := s.Store.ListBidsByUser(r.Context(), uid)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not list bids")
		return
	}
	writeJSON(w, http.StatusOK, bids)
}
