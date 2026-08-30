// Package models defines the core domain entities for BidWave.
package models

import "time"

// User is a registered bidder/account.
type User struct {
	ID           int64     `json:"id"`
	Email        string    `json:"email"`
	PasswordHash string    `json:"-"`
	Name         string    `json:"name"`
	CreatedAt    time.Time `json:"createdAt"`
}

// AuctionStatus is the lifecycle state of an auction.
type AuctionStatus string

const (
	AuctionActive AuctionStatus = "active"
	AuctionEnded  AuctionStatus = "ended"
)

// Auction is a single item up for bid.
type Auction struct {
	ID               int64         `json:"id"`
	ItemName         string        `json:"itemName"`
	Description      string        `json:"description"`
	StartingPrice    float64       `json:"startingPrice"`
	CurrentBid       float64       `json:"currentBid"`
	CurrentBidderID  *int64        `json:"currentBidderId,omitempty"`
	CurrentBidderNm  *string       `json:"currentBidderName,omitempty"`
	EndTime          time.Time     `json:"endTime"`
	Status           AuctionStatus `json:"status"`
	ExtensionCount   int           `json:"extensionCount"`
	CreatedByID      *int64        `json:"createdById,omitempty"`
	CreatedAt        time.Time     `json:"createdAt"`
}

// Bid is a single placed bid on an auction.
type Bid struct {
	ID        int64     `json:"id"`
	AuctionID int64     `json:"auctionId"`
	BidderID  int64     `json:"bidderId"`
	Amount    float64   `json:"amount"`
	PlacedAt  time.Time `json:"placedAt"`
}
