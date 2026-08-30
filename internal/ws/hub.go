// Package ws implements a small per-auction WebSocket broadcast hub for
// live bid updates.
package ws

import (
	"encoding/json"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

var upgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
	CheckOrigin:     func(r *http.Request) bool { return true }, // demo project: allow any origin
}

// BidPlacedMessage is broadcast to every client watching an auction when a
// bid is accepted.
type BidPlacedMessage struct {
	Type       string    `json:"type"` // "bidPlaced"
	AuctionID  int64     `json:"auctionId"`
	Amount     float64   `json:"amount"`
	BidderID   int64     `json:"bidderId"`
	BidderName string    `json:"bidderName,omitempty"`
	EndTime    time.Time `json:"endTime"`
	Extended   bool      `json:"extended"`
}

type client struct {
	conn *websocket.Conn
	send chan []byte
}

// Hub fans messages out to clients subscribed to a given auction ID.
type Hub struct {
	mu      sync.RWMutex
	clients map[int64]map[*client]struct{}
}

func NewHub() *Hub {
	return &Hub{clients: make(map[int64]map[*client]struct{})}
}

// Broadcast marshals msg and sends it to every client currently watching
// auctionID.
func (h *Hub) Broadcast(auctionID int64, msg any) {
	data, err := json.Marshal(msg)
	if err != nil {
		log.Printf("ws: marshal broadcast: %v", err)
		return
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for c := range h.clients[auctionID] {
		select {
		case c.send <- data:
		default:
			// slow client; drop rather than block the broadcaster
		}
	}
}

// ServeWS upgrades the request to a WebSocket connection and registers it
// as a subscriber to auctionID until the connection closes.
func (h *Hub) ServeWS(w http.ResponseWriter, r *http.Request, auctionID int64) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("ws: upgrade failed: %v", err)
		return
	}

	c := &client{conn: conn, send: make(chan []byte, 16)}

	h.mu.Lock()
	if h.clients[auctionID] == nil {
		h.clients[auctionID] = make(map[*client]struct{})
	}
	h.clients[auctionID][c] = struct{}{}
	h.mu.Unlock()

	go h.writePump(c)
	h.readPump(auctionID, c)
}

// readPump just drains incoming frames (pings/close); this endpoint is
// server -> client only for data. When the connection dies, it unregisters.
func (h *Hub) readPump(auctionID int64, c *client) {
	defer h.unregister(auctionID, c)
	c.conn.SetReadLimit(4096)
	for {
		if _, _, err := c.conn.ReadMessage(); err != nil {
			return
		}
	}
}

func (h *Hub) writePump(c *client) {
	defer c.conn.Close()
	for data := range c.send {
		if err := c.conn.WriteMessage(websocket.TextMessage, data); err != nil {
			return
		}
	}
}

func (h *Hub) unregister(auctionID int64, c *client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if set, ok := h.clients[auctionID]; ok {
		if _, ok := set[c]; ok {
			delete(set, c)
			close(c.send)
		}
		if len(set) == 0 {
			delete(h.clients, auctionID)
		}
	}
}

// SubscriberCount reports how many clients are currently watching an
// auction (useful for tests/diagnostics).
func (h *Hub) SubscriberCount(auctionID int64) int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.clients[auctionID])
}
