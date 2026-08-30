// Package store provides plain CRUD/read helpers around Postgres for
// users, auctions, and bids (everything that isn't the guarded bid-write
// path, which lives in package bidding).
package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mohamedmontaser2018/bidwave-go/internal/models"
)

var ErrNotFound = errors.New("not found")
var ErrDuplicateEmail = errors.New("email already registered")

type Store struct {
	Pool *pgxpool.Pool
}

func New(pool *pgxpool.Pool) *Store { return &Store{Pool: pool} }

// --- Users ---------------------------------------------------------------

func (s *Store) CreateUser(ctx context.Context, email, passwordHash, name string) (*models.User, error) {
	var u models.User
	err := s.Pool.QueryRow(ctx,
		`INSERT INTO users (email, password_hash, name) VALUES ($1, $2, $3)
		 RETURNING id, email, password_hash, name, created_at`,
		email, passwordHash, name,
	).Scan(&u.ID, &u.Email, &u.PasswordHash, &u.Name, &u.CreatedAt)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, ErrDuplicateEmail
		}
		return nil, err
	}
	return &u, nil
}

func (s *Store) GetUserByEmail(ctx context.Context, email string) (*models.User, error) {
	var u models.User
	err := s.Pool.QueryRow(ctx,
		`SELECT id, email, password_hash, name, created_at FROM users WHERE email = $1`, email,
	).Scan(&u.ID, &u.Email, &u.PasswordHash, &u.Name, &u.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (s *Store) GetUserByID(ctx context.Context, id int64) (*models.User, error) {
	var u models.User
	err := s.Pool.QueryRow(ctx,
		`SELECT id, email, password_hash, name, created_at FROM users WHERE id = $1`, id,
	).Scan(&u.ID, &u.Email, &u.PasswordHash, &u.Name, &u.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

// --- Auctions --------------------------------------------------------------

func (s *Store) CreateAuction(ctx context.Context, createdBy int64, itemName, description string, startingPrice float64, endTime time.Time) (*models.Auction, error) {
	var a models.Auction
	err := s.Pool.QueryRow(ctx,
		`INSERT INTO auctions (item_name, description, starting_price, current_bid, end_time, status, created_by)
		 VALUES ($1, $2, $3, $3, $4, 'active', $5)
		 RETURNING id, item_name, description, starting_price, current_bid, current_bidder_id,
		           end_time, status, extension_count, created_by, created_at`,
		itemName, description, startingPrice, endTime, createdBy,
	).Scan(&a.ID, &a.ItemName, &a.Description, &a.StartingPrice, &a.CurrentBid, &a.CurrentBidderID,
		&a.EndTime, &a.Status, &a.ExtensionCount, &a.CreatedByID, &a.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &a, nil
}

const auctionSelectCols = `a.id, a.item_name, a.description, a.starting_price, a.current_bid, a.current_bidder_id,
	a.end_time, a.status, a.extension_count, a.created_by, a.created_at, u.name`

func scanAuctionRow(row pgx.Row) (*models.Auction, error) {
	var a models.Auction
	var bidderName *string
	err := row.Scan(&a.ID, &a.ItemName, &a.Description, &a.StartingPrice, &a.CurrentBid, &a.CurrentBidderID,
		&a.EndTime, &a.Status, &a.ExtensionCount, &a.CreatedByID, &a.CreatedAt, &bidderName)
	if err != nil {
		return nil, err
	}
	a.CurrentBidderNm = bidderName
	return &a, nil
}

func (s *Store) ListAuctions(ctx context.Context) ([]*models.Auction, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT `+auctionSelectCols+` FROM auctions a LEFT JOIN users u ON u.id = a.current_bidder_id
		 ORDER BY a.status ASC, a.end_time ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*models.Auction
	for rows.Next() {
		a, err := scanAuctionRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) GetAuction(ctx context.Context, id int64) (*models.Auction, error) {
	row := s.Pool.QueryRow(ctx,
		`SELECT `+auctionSelectCols+` FROM auctions a LEFT JOIN users u ON u.id = a.current_bidder_id
		 WHERE a.id = $1`, id)
	a, err := scanAuctionRow(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return a, nil
}

// --- Bids --------------------------------------------------------------

func (s *Store) ListBidsByUser(ctx context.Context, userID int64) ([]*models.Bid, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT id, auction_id, bidder_id, amount, placed_at FROM bids WHERE bidder_id = $1 ORDER BY placed_at DESC`,
		userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*models.Bid
	for rows.Next() {
		var b models.Bid
		if err := rows.Scan(&b.ID, &b.AuctionID, &b.BidderID, &b.Amount, &b.PlacedAt); err != nil {
			return nil, err
		}
		out = append(out, &b)
	}
	return out, rows.Err()
}

func (s *Store) ListBidsByAuction(ctx context.Context, auctionID int64) ([]*models.Bid, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT id, auction_id, bidder_id, amount, placed_at FROM bids WHERE auction_id = $1 ORDER BY placed_at DESC`,
		auctionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*models.Bid
	for rows.Next() {
		var b models.Bid
		if err := rows.Scan(&b.ID, &b.AuctionID, &b.BidderID, &b.Amount, &b.PlacedAt); err != nil {
			return nil, err
		}
		out = append(out, &b)
	}
	return out, rows.Err()
}

func isUniqueViolation(err error) bool {
	var pgErr interface{ SQLState() string }
	if errors.As(err, &pgErr) {
		return pgErr.SQLState() == "23505"
	}
	return false
}
