// Package bidding contains BidWave's centerpiece: atomic, strictly-
// increasing bid placement with race-safe anti-sniping auto-extension.
package bidding

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mohamedmontaser2018/bidwave-go/internal/models"
)

// Service implements bid placement.
type Service struct {
	Pool            *pgxpool.Pool
	AntiSnipeWindow time.Duration
	AntiSnipeExtend time.Duration
}

func NewService(pool *pgxpool.Pool, window, extend time.Duration) *Service {
	return &Service{Pool: pool, AntiSnipeWindow: window, AntiSnipeExtend: extend}
}

// Result is what a successful PlaceBid returns.
type Result struct {
	Auction  models.Auction
	Bid      models.Bid
	Extended bool
}

// PlaceBid attempts to place `amount` by `bidderID` on `auctionID`.
//
// # Correctness under concurrency
//
// The write is a single guarded UPDATE:
//
//	UPDATE auctions SET current_bid = $new, ...
//	WHERE id = $id AND current_bid < $new AND status = 'active' AND end_time > now
//
// Postgres evaluates the WHERE clause against the row's latest COMMITTED
// state at the moment this statement acquires the row's write lock -- never
// against a value read earlier in application code. When two transactions
// race for the same row, Postgres serializes them: the second blocks on the
// row lock until the first commits or rolls back, then re-checks its WHERE
// clause against the now-current row before it is allowed to proceed. That
// means at most one of two simultaneous (or out-of-order) equal bids can
// ever observe `current_bid < amount`. The "is this still the highest bid"
// check and the write are literally the same statement, so there is no gap
// for a second writer to slip through -- unlike a SELECT-then-UPDATE
// pattern based on a value read in Go, which would be racy without an
// explicit SELECT ... FOR UPDATE.
//
// # Anti-sniping extension
//
// Extension is folded into the very same UPDATE (same row lock, same
// transaction) so it can never desync from the bid that triggered it. The
// new end_time is computed as `now() + extend` (a "reset the countdown"
// semantic), not `old_end_time + extend` (an "additive" semantic). This
// choice is what makes a burst of near-simultaneous winning bids safe: each
// bid that lands inside the anti-snipe window just resets end_time to
// "extend seconds from *this* bid's commit time". Because being inside the
// window means `end_time - now < window`, and `window <= extend` in the
// default config, `now + extend` is always >= the current end_time, so
// every such update is a genuine (or no-op-safe) extension -- never a
// shortening, and never a double-extension stacked on top of a previous
// one. The final end_time after N racing bids in the window is simply
// "extend seconds after whichever of those bids committed last", which is
// deterministic and race-safe by construction of Postgres's row-lock
// serialization above.
func (s *Service) PlaceBid(ctx context.Context, auctionID, bidderID int64, amount float64) (*Result, error) {
	if amount <= 0 {
		return nil, errors.New("bid amount must be positive")
	}

	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx) // no-op once Commit has succeeded

	windowSeconds := s.AntiSnipeWindow.Seconds()
	extendSeconds := s.AntiSnipeExtend.Seconds()

	// NOTE: `locked` is a SELECT ... FOR UPDATE inside a CTE. That acquires
	// the auction row's write lock (and, under READ COMMITTED, blocks and
	// re-reads the latest committed row if someone else holds it) at the
	// same point in the plan the outer UPDATE would anyway -- so it gives
	// the exact same serialization guarantee as guarding the UPDATE's own
	// WHERE clause directly. The only reason it's split out is so we have
	// a handle on the PRE-update end_time: inside RETURNING, `a.end_time`
	// would already reflect the NEW (possibly just-extended) value, which
	// would make the "was this bid inside the anti-snipe window" flag we
	// return to the caller always false. `locked.end_time` is captured
	// before the write and stays the pre-update value throughout.
	const updateSQL = `
WITH t AS (SELECT clock_timestamp() AS now),
     locked AS (
       SELECT end_time, current_bid, status
       FROM auctions
       WHERE id = $5
       FOR UPDATE
     )
UPDATE auctions a
SET current_bid       = $1,
    current_bidder_id = $2,
    end_time = CASE
                 WHEN locked.end_time - t.now < make_interval(secs => $3) THEN t.now + make_interval(secs => $4)
                 ELSE locked.end_time
               END,
    extension_count = CASE
                 WHEN locked.end_time - t.now < make_interval(secs => $3) THEN a.extension_count + 1
                 ELSE a.extension_count
               END
FROM t, locked
WHERE a.id = $5 AND locked.current_bid < $1 AND locked.status = 'active' AND locked.end_time > t.now
RETURNING a.id, a.item_name, a.description, a.starting_price, a.current_bid, a.current_bidder_id,
          a.end_time, a.status, a.extension_count, (locked.end_time - t.now < make_interval(secs => $3))`

	var auc models.Auction
	var extended bool
	row := tx.QueryRow(ctx, updateSQL, amount, bidderID, windowSeconds, extendSeconds, auctionID)
	err = row.Scan(&auc.ID, &auc.ItemName, &auc.Description, &auc.StartingPrice, &auc.CurrentBid,
		&auc.CurrentBidderID, &auc.EndTime, &auc.Status, &auc.ExtensionCount, &extended)

	if errors.Is(err, pgx.ErrNoRows) {
		return nil, s.diagnoseRejection(ctx, tx, auctionID, amount)
	}
	if err != nil {
		return nil, err
	}

	var bid models.Bid
	const insertSQL = `INSERT INTO bids (auction_id, bidder_id, amount, placed_at)
		VALUES ($1, $2, $3, now()) RETURNING id, auction_id, bidder_id, amount, placed_at`
	if err := tx.QueryRow(ctx, insertSQL, auctionID, bidderID, amount).
		Scan(&bid.ID, &bid.AuctionID, &bid.BidderID, &bid.Amount, &bid.PlacedAt); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	return &Result{Auction: auc, Bid: bid, Extended: extended}, nil
}

// diagnoseRejection runs, inside the same (about-to-be-rolled-back)
// transaction, a plain read of the auction row to determine *why* the
// guarded UPDATE affected zero rows, so the caller gets a precise typed
// error rather than a silent no-op.
func (s *Service) diagnoseRejection(ctx context.Context, tx pgx.Tx, auctionID int64, attempted float64) error {
	var currentBid float64
	var status string
	var endTime time.Time
	err := tx.QueryRow(ctx,
		`SELECT current_bid, status, end_time FROM auctions WHERE id = $1`, auctionID,
	).Scan(&currentBid, &status, &endTime)
	if errors.Is(err, pgx.ErrNoRows) {
		return &AuctionNotFoundError{AuctionID: auctionID}
	}
	if err != nil {
		return err
	}
	if status != "active" || !endTime.After(time.Now()) {
		return &AuctionEndedError{AuctionID: auctionID}
	}
	return &BidTooLowError{AuctionID: auctionID, CurrentHighest: currentBid, Attempted: attempted}
}

// CloseExpired marks every auction whose end_time has passed as "ended".
// Safe to call repeatedly/concurrently (plain WHERE-guarded UPDATE).
func CloseExpired(ctx context.Context, pool *pgxpool.Pool) (int64, error) {
	tag, err := pool.Exec(ctx,
		`UPDATE auctions SET status = 'ended' WHERE status = 'active' AND end_time <= now()`)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}
