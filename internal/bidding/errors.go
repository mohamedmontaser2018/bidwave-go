package bidding

import "fmt"

// BidTooLowError is returned when a bid is not strictly greater than the
// auction's current highest bid AT THE MOMENT the guarded UPDATE committed.
// It always carries the actual current highest bid so the caller can show
// the bidder what they need to beat.
type BidTooLowError struct {
	AuctionID      int64
	CurrentHighest float64
	Attempted      float64
}

func (e *BidTooLowError) Error() string {
	return fmt.Sprintf("bid %.2f is not higher than current highest bid %.2f on auction %d",
		e.Attempted, e.CurrentHighest, e.AuctionID)
}

// AuctionNotFoundError is returned when the auction does not exist.
type AuctionNotFoundError struct {
	AuctionID int64
}

func (e *AuctionNotFoundError) Error() string {
	return fmt.Sprintf("auction %d not found", e.AuctionID)
}

// AuctionEndedError is returned when the auction has already closed
// (status != active, or end_time has passed).
type AuctionEndedError struct {
	AuctionID int64
}

func (e *AuctionEndedError) Error() string {
	return fmt.Sprintf("auction %d has already ended", e.AuctionID)
}
