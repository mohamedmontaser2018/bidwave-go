// Command server runs the BidWave HTTP + WebSocket API.
package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/mohamedmontaser2018/bidwave-go/internal/bidding"
	"github.com/mohamedmontaser2018/bidwave-go/internal/config"
	"github.com/mohamedmontaser2018/bidwave-go/internal/db"
	"github.com/mohamedmontaser2018/bidwave-go/internal/handlers"
	"github.com/mohamedmontaser2018/bidwave-go/internal/store"
	"github.com/mohamedmontaser2018/bidwave-go/internal/ws"
)

func main() {
	cfg := config.Load()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := db.NewPool(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("connect db: %v", err)
	}
	defer pool.Close()

	if err := db.Migrate(ctx, pool); err != nil {
		log.Fatalf("migrate: %v", err)
	}

	st := store.New(pool)
	bidSvc := bidding.NewService(pool, cfg.AntiSnipeWindow, cfg.AntiSnipeExtend)
	hub := ws.NewHub()

	srv := &handlers.Server{
		Store:     st,
		Bidding:   bidSvc,
		Hub:       hub,
		JWTSecret: cfg.JWTSecret,
		JWTTTL:    cfg.JWTTTL,
	}

	webDir := "web"
	if _, err := os.Stat(webDir); err != nil {
		webDir = ""
	}
	router := srv.NewRouter(webDir)

	httpSrv := &http.Server{
		Addr:    ":" + cfg.Port,
		Handler: router,
	}

	// Periodically close auctions whose end_time has passed.
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if n, err := bidding.CloseExpired(ctx, pool); err != nil {
					log.Printf("close expired auctions: %v", err)
				} else if n > 0 {
					log.Printf("closed %d expired auction(s)", n)
				}
			}
		}
	}()

	go func() {
		log.Printf("BidWave listening on :%s (anti-snipe window=%s extend=%s)", cfg.Port, cfg.AntiSnipeWindow, cfg.AntiSnipeExtend)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("serve: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("shutting down...")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
}
