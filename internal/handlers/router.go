package handlers

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/mohamedmontaser2018/bidwave-go/internal/auth"
)

// NewRouter builds the full BidWave HTTP router: REST API, WebSocket
// endpoint, and (if webDir is non-empty) a static file server for the
// minimal frontend.
func (s *Server) NewRouter(webDir string) http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)
	r.Use(corsMiddleware)

	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	r.Route("/api", func(r chi.Router) {
		r.Post("/auth/register", s.Register)
		r.Post("/auth/login", s.Login)

		r.Get("/auctions", s.ListAuctions)
		r.Get("/auctions/{id}", s.GetAuction)
		r.Get("/auctions/{id}/bids", s.ListAuctionBids)

		r.Group(func(r chi.Router) {
			r.Use(auth.Middleware(s.JWTSecret))
			r.Post("/auctions", s.CreateAuction)
			r.Post("/auctions/{id}/bids", s.PlaceBid)
			r.Get("/me/bids", s.ListMyBids)
		})
	})

	r.Get("/ws/auctions/{id}", s.ServeAuctionWS)

	if webDir != "" {
		fs := http.FileServer(http.Dir(webDir))
		r.Handle("/*", fs)
	}

	return r
}

// corsMiddleware allows the (locally served, possibly separately hosted)
// frontend to call the API during development/demoing.
func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
