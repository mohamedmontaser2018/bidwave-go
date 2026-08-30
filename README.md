# BidWave

A real-time auction platform in Go: strictly-increasing bid placement that is
race-safe under real concurrency, anti-sniping auto-extension, and live
WebSocket propagation to every client watching an auction.

Stack: **Go** (standard library `net/http` + `chi` router, no heavy
framework), **PostgreSQL** (`pgx/v5`), **WebSockets** (`gorilla/websocket`),
JWT auth (`golang-jwt`), and a small plain-JS/HTML frontend.

## The centerpiece: one guarded UPDATE, correct under concurrency

Every other part of this app is standard CRUD. The interesting part is
`internal/bidding/service.go`'s `PlaceBid`, so start there.

### The problem

Two bidders can submit a bid for the same auction at effectively the same
instant. Whatever mechanism decides "is this bid the new highest?" must not
have a gap between *reading* the current highest bid and *writing* the new
one -- otherwise both bids can read "current highest = $100", both see their
own $150 as higher, and both write, corrupting the auction into an undefined
state (or silently letting the lower of two conflicting writes win, "last
write wins" style).

### The mechanism: a single guarded UPDATE, not SELECT-then-UPDATE

```sql
WITH t AS (SELECT clock_timestamp() AS now),
     locked AS (
       SELECT end_time, current_bid, status
       FROM auctions WHERE id = $5 FOR UPDATE
     )
UPDATE auctions a
SET current_bid       = $1,
    current_bidder_id = $2,
    end_time = CASE WHEN locked.end_time - t.now < make_interval(secs => $3)
                     THEN t.now + make_interval(secs => $4) ELSE locked.end_time END,
    extension_count = CASE WHEN locked.end_time - t.now < make_interval(secs => $3)
                     THEN a.extension_count + 1 ELSE a.extension_count END
FROM t, locked
WHERE a.id = $5 AND locked.current_bid < $1 AND locked.status = 'active' AND locked.end_time > t.now
RETURNING ...
```

The whole "is this still the highest bid, and if so extend the clock and
write it" decision is **one statement**. Why that's correct:

- `locked` is a `SELECT ... FOR UPDATE` inside a CTE. Under PostgreSQL's
  default READ COMMITTED isolation, this acquires the row's write lock, and
  if another transaction is already holding it, **blocks until that
  transaction commits or rolls back, then re-reads the row's latest
  committed values** before proceeding. This is not a snapshot read from
  when the transaction started -- it's a fresh read taken *after* the lock
  is acquired.
- Because the `WHERE` guard (`locked.current_bid < $1 AND ... locked.end_time
  > t.now`) is evaluated against that freshly-locked, freshly-read row --
  not against a value some earlier Go code read into a variable -- there is
  no window in which a second writer can observe stale data. Two
  transactions racing for the same row are fully serialized by Postgres
  itself: the first to acquire the lock writes and commits; the second
  blocks, then re-checks the guard against the first transaction's result,
  and if its own bid no longer qualifies (e.g. the two bids were for the
  *same* amount), it affects zero rows.
- Zero rows affected is unambiguous, not a silent no-op: the Go code then
  runs a plain read (in the same, about-to-roll-back transaction) to
  determine *why* -- auction not found, auction ended, or bid too low -- and
  returns a typed error (`BidTooLowError`, `AuctionNotFoundError`,
  `AuctionEndedError`). The caller gets an HTTP 409 with the actual current
  highest bid, so they know exactly what to beat.
- The bid row itself (`INSERT INTO bids`) is written in the *same*
  transaction as the guarded UPDATE, so a rejected bid never leaves a
  dangling `bids` row, and an accepted bid's `auctions` and `bids` rows are
  always consistent with each other.

This is deliberately **not** `SELECT current_bid ... ; if amount > current
{ UPDATE ... }` from application code -- that pattern has exactly the
read-then-write gap described above and would double-accept bids under
load. It's also not a `SELECT ... FOR UPDATE` followed by a *separate*
`UPDATE` statement in application code -- functionally similar, but folding
everything into one statement means there's no place for a bug to
reintroduce the gap later, and it lets Postgres evaluate the "did this
change?" and "extend the clock" logic against the exact same locked-row
values in one atomic pass.

**Proven by test, not just argued**:
`TestPlaceBid_ConcurrentSameAmount_ExactlyOneWins` fires two goroutines at
the same auction for the *same* bid amount, waits for both, and asserts
exactly one succeeded, the other got `BidTooLowError`, and the persisted
`bids` table has exactly one row at that amount (i.e. the loser's INSERT
really did roll back, not just its UPDATE).

### Anti-sniping: "reset the countdown," not "add time"

If a valid bid lands within `ANTI_SNIPE_WINDOW_SECONDS` of the auction's
current end time, the SAME transaction extends `end_time`. The chosen
semantics: the new end time is **`now() + ANTI_SNIPE_EXTEND_SECONDS`**
(anchored to *this bid's* commit time), not `old_end_time +
ANTI_SNIPE_EXTEND_SECONDS` (anchored to the previous deadline).

Why "reset," not "add": it makes a burst of near-simultaneous qualifying
bids safe *by construction*, with no extra locking logic needed. Being
inside the window means `end_time - now < window`; since `window <= extend`
in the default config, `now + extend` is always `>= end_time` -- every
qualifying bid is a genuine extension, never a shortening. And because each
qualifying bid computes its new end time from its *own* commit-time `now()`
rather than compounding onto whatever the previous end time was, two bids
racing inside the window can't stack into a double extension: the final
`end_time` is deterministically "extend-seconds after whichever bid
committed last," which is exactly what `PlaceBid`'s row-lock serialization
(above) already guarantees a well-defined answer for. Both the highest-bid
guard and the anti-snipe extension ride on the same lock, so they can never
desync from each other.

`extension_count` is incremented (not just `end_time` overwritten) so the
UI/API can show "this auction was extended N times" -- and so tests can
assert on it precisely.

Verified by `TestAntiSnipe_ExtendsWithinWindow` (extends by exactly the
configured amount), `TestAntiSnipe_NoExtendOutsideWindow` (bids outside the
window never touch `end_time`), and
`TestAntiSnipe_ConcurrentBidsWithinWindow_NoDoubleExtension` (two
concurrent, non-conflicting-amount bids both inside the window -- final
`end_time` reflects one clean extension relative to whichever bid landed
last, not two stacked extensions).

### Real-time propagation

On a successful bid, the HTTP handler (`internal/handlers/bid_handlers.go`)
broadcasts a `bidPlaced` WebSocket message (new amount, bidder, new end
time, whether it extended) to every client subscribed to that auction via
`internal/ws/hub.go`. `TestWebSocket_ReceivesLiveBidUpdate` spins up a real
`httptest.Server`, connects a real `gorilla/websocket` client to
`/ws/auctions/{id}`, places a bid over a **separate** HTTP connection, and
asserts the WS client actually receives the correctly-shaped message --
nothing about the broadcast path is mocked.

## Architecture

```
cmd/server/main.go          entrypoint: config, DB pool, migrations, router, expiry sweeper
internal/config              env-based configuration (.env optional)
internal/db                  pgx pool + migration runner
internal/models               User / Auction / Bid structs
internal/store                 plain CRUD/read queries (users, auctions, bids)
internal/bidding                the centerpiece: atomic guarded-UPDATE bid placement
internal/ws                    per-auction WebSocket broadcast hub
internal/auth                  JWT issuance/verification, bcrypt, HTTP middleware
internal/handlers               REST + WS HTTP handlers, chi router
internal/testutil                real-Postgres test fixtures (bidwave_test)
migrations/0001_init.sql        schema (idempotent DDL)
web/index.html                  minimal login/browse/bid frontend, live via WebSocket
```

### REST API

| Method | Path                        | Auth | Description                       |
|--------|-----------------------------|------|------------------------------------|
| POST   | `/api/auth/register`        | no   | create account, returns JWT        |
| POST   | `/api/auth/login`           | no   | returns JWT                        |
| GET    | `/api/auctions`             | no   | list auctions                      |
| GET    | `/api/auctions/{id}`        | no   | auction detail                     |
| GET    | `/api/auctions/{id}/bids`   | no   | bid history for an auction         |
| POST   | `/api/auctions`             | yes  | create an auction                  |
| POST   | `/api/auctions/{id}/bids`   | yes  | place a bid (the centerpiece)      |
| GET    | `/api/me/bids`              | yes  | your own bid history               |
| GET    | `/ws/auctions/{id}`         | no   | WebSocket upgrade, live bid feed   |

A background goroutine in `main.go` sweeps every 5s and marks auctions
`ended` once `end_time` has passed (`bidding.CloseExpired`), also via a
plain guarded `UPDATE ... WHERE status='active' AND end_time <= now()`.

## Running it

```bash
# Go 1.25+ toolchain (go.mod pins go 1.25.0; `go` auto-fetches it if needed)
cp .env.example .env   # edit DATABASE_URL / JWT_SECRET as needed
go run ./cmd/server
# -> serves the API and the frontend (web/) on :8080
```

### Database setup

```sql
CREATE ROLE bidwave LOGIN PASSWORD '...';
CREATE DATABASE bidwave OWNER bidwave;
CREATE DATABASE bidwave_test OWNER bidwave;  -- used only by `go test`
```

Migrations run automatically on server startup (and at the start of every
test, against `bidwave_test`).

## Testing

All tests run against a **real PostgreSQL database** (`bidwave_test`) --
no mocks, no sqlite, no fakes. Because the `bidding` and `handlers`
packages both truncate that same real database for test isolation, run
package test binaries **sequentially** (`-p 1`); otherwise Go's default
per-package parallelism can interleave one package's `TRUNCATE` with
another's in-flight fixtures:

```bash
go build ./...            # zero errors
go test -p 1 ./... -v
```

Actual run (7 tests, 0 failures):

```
--- PASS: TestPlaceBid_ValidHigherBid_Succeeds
--- PASS: TestPlaceBid_EqualOrLower_Rejected
--- PASS: TestPlaceBid_ConcurrentSameAmount_ExactlyOneWins   <- the key race test
--- PASS: TestAntiSnipe_ExtendsWithinWindow
--- PASS: TestAntiSnipe_NoExtendOutsideWindow
--- PASS: TestAntiSnipe_ConcurrentBidsWithinWindow_NoDoubleExtension
--- PASS: TestWebSocket_ReceivesLiveBidUpdate                <- real WS client, real broadcast
ok      .../internal/bidding    (6 tests)
ok      .../internal/handlers   (1 test)
```

Timing assertions in the anti-snipe tests compare against PostgreSQL's own
`clock_timestamp()` (via `testutil.DBNow`), not the Go test process's wall
clock -- this keeps the tests correct even when the database runs on a
different clock domain than the test runner (e.g. a WSL2 VM vs. its
Windows host), which is exactly this project's dev setup.

## Configuration

| Env var                       | Default                                   | Meaning                          |
|--------------------------------|--------------------------------------------|-----------------------------------|
| `PORT`                          | `8080`                                     | HTTP port                         |
| `DATABASE_URL`                  | `postgres://bidwave:...@localhost/bidwave` | Postgres DSN                      |
| `JWT_SECRET`                    | dev default (**change in prod**)           | HMAC signing key                  |
| `JWT_TTL_SECONDS`               | `86400`                                    | token lifetime                    |
| `ANTI_SNIPE_WINDOW_SECONDS`     | `30`                                       | "bid landed within N seconds of end" trigger |
| `ANTI_SNIPE_EXTEND_SECONDS`     | `30`                                       | how far a qualifying bid pushes the end time |

## What was simplified

- No admin/moderation role -- any authenticated user can create an
  auction, matching the scope of a demo/portfolio project.
- No pagination on list endpoints (fine at demo scale).
- The frontend is intentionally minimal plain JS/HTML -- the bidding logic
  is the point, not frontend polish.
