package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"personal-dashboard/internal/app"
)

func main() {
	addr, sources := app.LoadConfig()
	dbPath := os.Getenv("DATABASE_PATH")
	if dbPath == "" {
		dbPath = "./data/dashboard.db"
	}
	db, err := app.Open(dbPath)
	if err != nil {
		log.Fatalf("database initialization failed: %v", err)
	}
	defer db.Close()
	application, err := app.New(db, sources)
	if err != nil {
		log.Fatalf("application initialization failed: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	go func() {
		defer cancel()
		if count, issues := application.Refresh(ctx); len(issues) > 0 {
			log.Printf("RSS refresh had errors for %d source(s); stored %d articles", len(issues), count)
		} else {
			log.Printf("RSS refresh stored %d articles", count)
		}
	}()
	server := &http.Server{Addr: addr, Handler: application.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second}
	stop, cancelSignal := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancelSignal()
	go func() {
		<-stop.Done()
		shutdown, c := context.WithTimeout(context.Background(), 10*time.Second)
		defer c()
		if err := server.Shutdown(shutdown); err != nil {
			log.Printf("graceful shutdown: %v", err)
		}
	}()
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatalf("cannot listen on %s (the address may already be in use): %v", addr, err)
	}
	log.Printf("dashboard listening on %s", listener.Addr())
	if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("http server: %v", err)
	}
}
