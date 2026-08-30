package handlers_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/mohamedmontaser2018/bidwave-go/internal/bidding"
	"github.com/mohamedmontaser2018/bidwave-go/internal/handlers"
	"github.com/mohamedmontaser2018/bidwave-go/internal/store"
	"github.com/mohamedmontaser2018/bidwave-go/internal/testutil"
	"github.com/mohamedmontaser2018/bidwave-go/internal/ws"
)

// TestWebSocket_ReceivesLiveBidUpdate spins up a real HTTP test server
// backed by the real bidwave_test Postgres database, connects a real
// WebSocket client to /ws/auctions/{id}, places a bid via a *separate*
// HTTP request, and asserts the WS client actually receives the resulting
// bidPlaced broadcast. Nothing here is mocked: real DB, real HTTP server,
// real WebSocket connection.
func TestWebSocket_ReceivesLiveBidUpdate(t *testing.T) {
	pool := testutil.NewTestPool(t)
	testutil.Truncate(t, pool)

	st := store.New(pool)
	bidSvc := bidding.NewService(pool, 30*time.Second, 30*time.Second)
	hub := ws.NewHub()
	srv := &handlers.Server{
		Store:     st,
		Bidding:   bidSvc,
		Hub:       hub,
		JWTSecret: []byte("test-secret"),
		JWTTTL:    time.Hour,
	}
	router := srv.NewRouter("")
	ts := httptest.NewServer(router)
	defer ts.Close()

	auc := testutil.CreateAuction(t, pool, 100, time.Hour)

	token, bidderID := mustRegisterToken(t, ts.URL, "wsclient@bidwave.test")

	// Connect the WebSocket client BEFORE placing the bid.
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/auctions/" + itoa(auc.ID)
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("ws dial failed: %v", err)
	}
	defer conn.Close()

	// Give the server a moment to register the subscriber before we place
	// the bid, so the broadcast isn't sent before the client subscribes.
	deadline := time.Now().Add(2 * time.Second)
	for hub.SubscriberCount(auc.ID) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("hub never registered the ws subscriber")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Place the bid over a completely separate HTTP request/connection.
	placeBid(t, ts.URL, token, auc.ID, 250)

	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, data, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("did not receive ws message: %v", err)
	}

	var msg ws.BidPlacedMessage
	if err := json.Unmarshal(data, &msg); err != nil {
		t.Fatalf("could not decode ws message %q: %v", data, err)
	}
	if msg.Type != "bidPlaced" {
		t.Errorf("expected type=bidPlaced, got %q", msg.Type)
	}
	if msg.AuctionID != auc.ID {
		t.Errorf("expected auctionId=%d, got %d", auc.ID, msg.AuctionID)
	}
	if msg.Amount != 250 {
		t.Errorf("expected amount=250, got %v", msg.Amount)
	}
	if msg.BidderID != bidderID {
		t.Errorf("expected bidderId=%d, got %d", bidderID, msg.BidderID)
	}
}

// mustRegisterToken registers a brand-new user via the real HTTP API and
// returns its auth token and server-assigned user ID, so the test's notion
// of "the bidder" matches exactly what the server itself created (no
// separately-inserted fixture that could conflict or diverge).
func mustRegisterToken(t *testing.T, baseURL, email string) (string, int64) {
	t.Helper()
	resp, err := http.Post(baseURL+"/api/auth/register", "application/json",
		bytes.NewReader(mustJSON(map[string]string{"email": email, "password": "supersecret", "name": "WS Client"})))
	if err != nil {
		t.Fatalf("register request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("register returned %d", resp.StatusCode)
	}

	var out struct {
		Token string `json:"token"`
		User  struct {
			ID int64 `json:"id"`
		} `json:"user"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode register response: %v", err)
	}
	return out.Token, out.User.ID
}

func placeBid(t *testing.T, baseURL, token string, auctionID int64, amount float64) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, baseURL+"/api/auctions/"+itoa(auctionID)+"/bids",
		bytes.NewReader(mustJSON(map[string]float64{"amount": amount})))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("place bid request failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("place bid returned %d", resp.StatusCode)
	}
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func itoa(n int64) string {
	return strconv.FormatInt(n, 10)
}
