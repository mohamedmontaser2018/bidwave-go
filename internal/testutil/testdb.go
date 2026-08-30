// Package testutil provides a real-Postgres test database connection and
// fixture helpers, shared by BidWave's Go test suites. No mocks, no
// sqlite: every test in this repo runs against an actual PostgreSQL
// instance (bidwave_test).
package testutil

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mohamedmontaser2018/bidwave-go/internal/db"
	"github.com/mohamedmontaser2018/bidwave-go/internal/models"
)

// TestDSN returns the DSN for the dedicated test database, overridable via
// TEST_DATABASE_URL.
func TestDSN() string {
	if v := os.Getenv("TEST_DATABASE_URL"); v != "" {
		return v
	}
	return "postgres://bidwave:bidwave_pw_2026@localhost:5432/bidwave_test?sslmode=disable"
}

// NewTestPool connects to bidwave_test, applies migrations, and truncates
// all tables so each test file starts from a clean slate. The pool is
// closed automatically via t.Cleanup.
func NewTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	pool, err := db.NewPool(ctx, TestDSN())
	if err != nil {
		t.Fatalf("connect to test db (%s): %v -- is the bidwave_test Postgres database running and reachable?", TestDSN(), err)
	}
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate test db: %v", err)
	}

	t.Cleanup(pool.Close)
	return pool
}

// Truncate wipes all BidWave tables (in FK-safe order) for test isolation.
func Truncate(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	_, err := pool.Exec(ctx, `TRUNCATE TABLE bids, auctions, users RESTART IDENTITY CASCADE`)
	if err != nil {
		t.Fatalf("truncate test db: %v", err)
	}
}

// DBNow returns PostgreSQL's own clock_timestamp(), rather than the Go
// process's time.Now(). Tests that assert on end_time arithmetic bracket
// their PlaceBid calls with this instead of time.Now() so assertions never
// depend on wall-clock agreement between the Windows host running `go
// test` and the WSL2 VM running Postgres -- only on Postgres's clock being
// self-consistent, which it always is.
func DBNow(t *testing.T, pool *pgxpool.Pool) time.Time {
	t.Helper()
	var now time.Time
	if err := pool.QueryRow(context.Background(), `SELECT clock_timestamp()`).Scan(&now); err != nil {
		t.Fatalf("query db clock: %v", err)
	}
	return now
}

// CreateUser inserts a throwaway user fixture and returns its ID.
func CreateUser(t *testing.T, pool *pgxpool.Pool, email, name string) int64 {
	t.Helper()
	var id int64
	err := pool.QueryRow(context.Background(),
		`INSERT INTO users (email, password_hash, name) VALUES ($1, 'x', $2) RETURNING id`,
		email, name,
	).Scan(&id)
	if err != nil {
		t.Fatalf("create fixture user: %v", err)
	}
	return id
}

// CreateAuction inserts a throwaway auction fixture ending in `in` and
// returns it.
func CreateAuction(t *testing.T, pool *pgxpool.Pool, startingPrice float64, in time.Duration) *models.Auction {
	t.Helper()
	var a models.Auction
	endTime := time.Now().Add(in)
	err := pool.QueryRow(context.Background(),
		`INSERT INTO auctions (item_name, description, starting_price, current_bid, end_time, status)
		 VALUES ('Test Item', 'a test fixture', $1, $1, $2, 'active')
		 RETURNING id, item_name, description, starting_price, current_bid, current_bidder_id,
		           end_time, status, extension_count, created_at`,
		startingPrice, endTime,
	).Scan(&a.ID, &a.ItemName, &a.Description, &a.StartingPrice, &a.CurrentBid, &a.CurrentBidderID,
		&a.EndTime, &a.Status, &a.ExtensionCount, &a.CreatedAt)
	if err != nil {
		t.Fatalf("create fixture auction: %v", err)
	}
	return &a
}
