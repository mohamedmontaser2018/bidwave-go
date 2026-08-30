package bidding_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mohamedmontaser2018/bidwave-go/internal/bidding"
	"github.com/mohamedmontaser2018/bidwave-go/internal/testutil"
)

func TestPlaceBid_ValidHigherBid_Succeeds(t *testing.T) {
	pool := testutil.NewTestPool(t)
	testutil.Truncate(t, pool)

	bidder := testutil.CreateUser(t, pool, "higher@bidwave.test", "Higher Bidder")
	auc := testutil.CreateAuction(t, pool, 100, time.Hour)

	svc := bidding.NewService(pool, 30*time.Second, 30*time.Second)
	result, err := svc.PlaceBid(context.Background(), auc.ID, bidder, 150)
	if err != nil {
		t.Fatalf("expected success, got error: %v", err)
	}
	if result.Auction.CurrentBid != 150 {
		t.Errorf("expected current_bid=150, got %v", result.Auction.CurrentBid)
	}
	if result.Auction.CurrentBidderID == nil || *result.Auction.CurrentBidderID != bidder {
		t.Errorf("expected current_bidder_id=%d, got %v", bidder, result.Auction.CurrentBidderID)
	}
	if result.Bid.Amount != 150 {
		t.Errorf("expected bid amount 150, got %v", result.Bid.Amount)
	}

	// Confirm it's actually persisted.
	fresh := mustGetAuction(t, pool, auc.ID)
	if fresh.CurrentBid != 150 {
		t.Errorf("persisted current_bid=%v, want 150", fresh.CurrentBid)
	}
}

func TestPlaceBid_EqualOrLower_Rejected(t *testing.T) {
	pool := testutil.NewTestPool(t)
	testutil.Truncate(t, pool)

	bidder1 := testutil.CreateUser(t, pool, "first@bidwave.test", "First Bidder")
	bidder2 := testutil.CreateUser(t, pool, "second@bidwave.test", "Second Bidder")
	auc := testutil.CreateAuction(t, pool, 100, time.Hour)

	svc := bidding.NewService(pool, 30*time.Second, 30*time.Second)
	if _, err := svc.PlaceBid(context.Background(), auc.ID, bidder1, 200); err != nil {
		t.Fatalf("setup bid failed: %v", err)
	}

	// Equal bid.
	_, err := svc.PlaceBid(context.Background(), auc.ID, bidder2, 200)
	var tooLow *bidding.BidTooLowError
	if !errors.As(err, &tooLow) {
		t.Fatalf("expected BidTooLowError for equal bid, got %v", err)
	}
	if tooLow.CurrentHighest != 200 {
		t.Errorf("expected reported current highest 200, got %v", tooLow.CurrentHighest)
	}

	// Lower bid.
	_, err = svc.PlaceBid(context.Background(), auc.ID, bidder2, 150)
	if !errors.As(err, &tooLow) {
		t.Fatalf("expected BidTooLowError for lower bid, got %v", err)
	}

	// Auction state must be unchanged (still bidder1 @ 200).
	fresh := mustGetAuction(t, pool, auc.ID)
	if fresh.CurrentBid != 200 {
		t.Errorf("auction state changed after rejected bids: current_bid=%v, want 200", fresh.CurrentBid)
	}
	if fresh.CurrentBidderID == nil || *fresh.CurrentBidderID != bidder1 {
		t.Errorf("auction bidder changed after rejected bids: got %v, want %d", fresh.CurrentBidderID, bidder1)
	}
}

// TestPlaceBid_ConcurrentSameAmount_ExactlyOneWins is the key concurrency
// test: two goroutines fire the *same* winning bid amount at the same
// auction simultaneously. Exactly one must be accepted; the other must get
// the typed BidTooLowError; and the final persisted state must reflect
// exactly one consistent winner -- never both, never neither, never a
// corrupted mix.
func TestPlaceBid_ConcurrentSameAmount_ExactlyOneWins(t *testing.T) {
	pool := testutil.NewTestPool(t)
	testutil.Truncate(t, pool)

	bidderA := testutil.CreateUser(t, pool, "racer-a@bidwave.test", "Racer A")
	bidderB := testutil.CreateUser(t, pool, "racer-b@bidwave.test", "Racer B")
	auc := testutil.CreateAuction(t, pool, 100, time.Hour)

	svc := bidding.NewService(pool, 30*time.Second, 30*time.Second)

	const amount = 500.0
	var wg sync.WaitGroup
	var successes int32
	var rejections int32
	results := make(chan struct {
		bidder int64
		err    error
	}, 2)

	wg.Add(2)
	start := make(chan struct{})
	for _, bidder := range []int64{bidderA, bidderB} {
		bidder := bidder
		go func() {
			defer wg.Done()
			<-start // maximize the chance both goroutines race the DB at the same instant
			_, err := svc.PlaceBid(context.Background(), auc.ID, bidder, amount)
			results <- struct {
				bidder int64
				err    error
			}{bidder, err}
		}()
	}
	close(start)
	wg.Wait()
	close(results)

	var winner int64 = -1
	for res := range results {
		if res.err == nil {
			atomic.AddInt32(&successes, 1)
			winner = res.bidder
		} else {
			var tooLow *bidding.BidTooLowError
			if !errors.As(res.err, &tooLow) {
				t.Errorf("loser got unexpected error type: %v", res.err)
			}
			atomic.AddInt32(&rejections, 1)
		}
	}

	if successes != 1 {
		t.Fatalf("expected exactly 1 success, got %d (rejections=%d)", successes, rejections)
	}
	if rejections != 1 {
		t.Fatalf("expected exactly 1 rejection, got %d", rejections)
	}

	fresh := mustGetAuction(t, pool, auc.ID)
	if fresh.CurrentBid != amount {
		t.Errorf("final current_bid=%v, want %v", fresh.CurrentBid, amount)
	}
	if fresh.CurrentBidderID == nil || *fresh.CurrentBidderID != winner {
		t.Errorf("final current_bidder_id=%v, want the recorded winner %d", fresh.CurrentBidderID, winner)
	}

	// Exactly one bid row should have been inserted for this amount (the
	// loser's transaction must have rolled back its INSERT too).
	var bidCount int
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM bids WHERE auction_id = $1 AND amount = $2`, auc.ID, amount,
	).Scan(&bidCount); err != nil {
		t.Fatalf("count bids: %v", err)
	}
	if bidCount != 1 {
		t.Errorf("expected exactly 1 persisted bid row at amount %v, got %d", amount, bidCount)
	}
}

func TestAntiSnipe_ExtendsWithinWindow(t *testing.T) {
	pool := testutil.NewTestPool(t)
	testutil.Truncate(t, pool)

	bidder := testutil.CreateUser(t, pool, "snipe@bidwave.test", "Sniper")
	// Auction ends in 10s; window is 30s, so this bid is inside the window.
	auc := testutil.CreateAuction(t, pool, 100, 10*time.Second)
	originalEnd := auc.EndTime

	const extend = 30 * time.Second
	svc := bidding.NewService(pool, 30*time.Second, extend)

	// Bracket the call with the DATABASE's own clock (not Go's time.Now())
	// so the assertion doesn't depend on wall-clock agreement between the
	// machine running `go test` and the Postgres server.
	before := testutil.DBNow(t, pool)
	result, err := svc.PlaceBid(context.Background(), auc.ID, bidder, 150)
	after := testutil.DBNow(t, pool)
	if err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	if !result.Extended {
		t.Fatalf("expected Extended=true for a bid inside the anti-snipe window")
	}

	const tolerance = 500 * time.Millisecond
	wantMin := before.Add(extend - tolerance)
	wantMax := after.Add(extend + tolerance)
	if result.Auction.EndTime.Before(wantMin) || result.Auction.EndTime.After(wantMax) {
		t.Errorf("end_time %v outside expected extension window [%v, %v]", result.Auction.EndTime, wantMin, wantMax)
	}
	if !result.Auction.EndTime.After(originalEnd) {
		t.Errorf("end_time %v was not pushed past original end %v", result.Auction.EndTime, originalEnd)
	}
	if result.Auction.ExtensionCount != 1 {
		t.Errorf("expected extension_count=1, got %d", result.Auction.ExtensionCount)
	}
}

func TestAntiSnipe_NoExtendOutsideWindow(t *testing.T) {
	pool := testutil.NewTestPool(t)
	testutil.Truncate(t, pool)

	bidder := testutil.CreateUser(t, pool, "early@bidwave.test", "Early Bidder")
	// Auction ends in 10 minutes; window is 30s, so this bid is well outside it.
	auc := testutil.CreateAuction(t, pool, 100, 10*time.Minute)
	originalEnd := auc.EndTime

	svc := bidding.NewService(pool, 30*time.Second, 30*time.Second)
	result, err := svc.PlaceBid(context.Background(), auc.ID, bidder, 150)
	if err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	if result.Extended {
		t.Fatalf("expected Extended=false for a bid outside the anti-snipe window")
	}
	if !result.Auction.EndTime.Equal(originalEnd) {
		t.Errorf("end_time changed even though bid was outside the window: got %v, want %v", result.Auction.EndTime, originalEnd)
	}
	if result.Auction.ExtensionCount != 0 {
		t.Errorf("expected extension_count=0, got %d", result.Auction.ExtensionCount)
	}
}

// TestAntiSnipe_ConcurrentBidsWithinWindow_NoDoubleExtension fires two
// valid, increasing bids concurrently, both landing inside the anti-snipe
// window. Semantics (documented in the README): each qualifying bid resets
// end_time to "extend seconds after THAT bid's commit time" rather than
// adding to the previous end_time. So the final end_time must be
// ~extend-seconds after whichever of the two bids committed last -- never
// double the extension, and never less than one full extension.
func TestAntiSnipe_ConcurrentBidsWithinWindow_NoDoubleExtension(t *testing.T) {
	pool := testutil.NewTestPool(t)
	testutil.Truncate(t, pool)

	bidderA := testutil.CreateUser(t, pool, "snipe-a@bidwave.test", "Snipe A")
	bidderB := testutil.CreateUser(t, pool, "snipe-b@bidwave.test", "Snipe B")
	auc := testutil.CreateAuction(t, pool, 100, 10*time.Second)

	const extend = 30 * time.Second
	svc := bidding.NewService(pool, 30*time.Second, extend)

	var wg sync.WaitGroup
	wg.Add(2)
	start := make(chan struct{})
	// Bracket with the DATABASE's own clock (see TestAntiSnipe_ExtendsWithinWindow)
	// so this doesn't depend on wall-clock agreement with the test runner.
	beforeBids := testutil.DBNow(t, pool)

	// Two increasing, non-conflicting-amount bids (300 then 400) so both
	// can legitimately succeed -- the race we care about here is the
	// anti-snipe extension logic, not the highest-bid guard (that's
	// covered by TestPlaceBid_ConcurrentSameAmount_ExactlyOneWins).
	go func() {
		defer wg.Done()
		<-start
		if _, err := svc.PlaceBid(context.Background(), auc.ID, bidderA, 300); err != nil {
			t.Errorf("bid A failed: %v", err)
		}
	}()
	go func() {
		defer wg.Done()
		<-start
		time.Sleep(20 * time.Millisecond) // let A's tx start first, still well within the window
		if _, err := svc.PlaceBid(context.Background(), auc.ID, bidderB, 400); err != nil {
			t.Errorf("bid B failed: %v", err)
		}
	}()
	close(start)
	wg.Wait()
	afterBids := testutil.DBNow(t, pool)

	fresh := mustGetAuction(t, pool, auc.ID)
	if fresh.ExtensionCount != 2 {
		t.Errorf("expected extension_count=2 (both bids qualified), got %d", fresh.ExtensionCount)
	}

	// The final end_time must be extend-seconds after some point between
	// when the bids started and finished -- i.e. one clean extension
	// relative to the last qualifying bid, not two stacked extensions
	// (which would land far beyond afterBids+extend).
	const tolerance = 500 * time.Millisecond
	minExpected := beforeBids.Add(extend - tolerance)
	maxExpected := afterBids.Add(extend + tolerance)
	if fresh.EndTime.Before(minExpected) {
		t.Errorf("end_time %v earlier than the minimum single extension %v", fresh.EndTime, minExpected)
	}
	if fresh.EndTime.After(maxExpected) {
		t.Errorf("end_time %v suggests a double-extension (max expected %v)", fresh.EndTime, maxExpected)
	}
}

func mustGetAuction(t *testing.T, pool *pgxpool.Pool, id int64) *auctionSnapshot {
	t.Helper()
	var a auctionSnapshot
	err := pool.QueryRow(context.Background(),
		`SELECT current_bid, current_bidder_id, end_time, extension_count FROM auctions WHERE id = $1`, id,
	).Scan(&a.CurrentBid, &a.CurrentBidderID, &a.EndTime, &a.ExtensionCount)
	if err != nil {
		t.Fatalf("fetch auction %d: %v", id, err)
	}
	return &a
}

type auctionSnapshot struct {
	CurrentBid      float64
	CurrentBidderID *int64
	EndTime         time.Time
	ExtensionCount  int
}
