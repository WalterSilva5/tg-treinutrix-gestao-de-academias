// TG · Treinutrix — binário único da API (Go).
// Mesmas rotas HTTP do servidor Node, SQLite local e PWA embutido.
// Uso: tg [serve]   (porta via API_PORT, padrão 3001)
package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"tg-treinutrix/front"
	"tg-treinutrix/internal/app"
)

func main() {
	args := os.Args[1:]
	if len(args) > 0 && (args[0] == "version" || args[0] == "--version") {
		cfg := app.LoadConfig()
		log.Printf("tg-treinutrix %s", cfg.Version)
		return
	}
	cmd := "serve"
	if len(args) > 0 {
		cmd = args[0]
	}
	switch cmd {
	case "serve":
		runServe()
	default:
		log.Fatalf("comando desconhecido: %s (use: serve | version)", cmd)
	}
}

func runServe() {
	cfg := app.LoadConfig()
	a, err := app.New(cfg)
	if err != nil {
		log.Fatalf("falha ao iniciar: %v", err)
	}
	defer a.Close()

	srv := &http.Server{
		Addr:              ":" + strconv.Itoa(cfg.Port),
		Handler:           a.Handler(front.FS),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("TG Treinutrix API ouvindo em http://localhost:%d (dados em %s)", cfg.Port, cfg.DBFile)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("servidor: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}
