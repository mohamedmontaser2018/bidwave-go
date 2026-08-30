-- BidWave schema

CREATE TABLE IF NOT EXISTS users (
    id            BIGSERIAL PRIMARY KEY,
    email         TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    name          TEXT NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS auctions (
    id                 BIGSERIAL PRIMARY KEY,
    item_name          TEXT NOT NULL,
    description        TEXT NOT NULL DEFAULT '',
    starting_price     NUMERIC(12,2) NOT NULL,
    current_bid        NUMERIC(12,2) NOT NULL,
    current_bidder_id  BIGINT REFERENCES users(id),
    end_time           TIMESTAMPTZ NOT NULL,
    status             TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active','ended')),
    extension_count    INT NOT NULL DEFAULT 0,
    created_by         BIGINT REFERENCES users(id),
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS bids (
    id          BIGSERIAL PRIMARY KEY,
    auction_id  BIGINT NOT NULL REFERENCES auctions(id),
    bidder_id   BIGINT NOT NULL REFERENCES users(id),
    amount      NUMERIC(12,2) NOT NULL,
    placed_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_bids_auction ON bids(auction_id);
CREATE INDEX IF NOT EXISTS idx_bids_bidder ON bids(bidder_id);
CREATE INDEX IF NOT EXISTS idx_auctions_status ON auctions(status);
