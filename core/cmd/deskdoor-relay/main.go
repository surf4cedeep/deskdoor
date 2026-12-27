package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"deskdoor/core/internal/relay"
)

func main() {
	listenAddr := flag.String("listen", ":8080", "endereço de escuta HTTP (ex.: :8080 ou 127.0.0.1:8080)")
	publicURL := flag.String("public-url", "", "URL pública base opcional (ex.: https://relay.seudominio.com)")
	flag.Parse()

	srv := relay.NewServer(relay.ServerConfig{
		PublicBaseURL: *publicURL,
	})
	defer srv.Close()

	httpSrv := &http.Server{
		Addr:              *listenAddr,
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		<-ctx.Done()
		shCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shCtx)
	}()

	log.Printf("[deskdoor-relay] ouvindo em %s (zero-config, 100%% em RAM)", *listenAddr)
	if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("[deskdoor-relay] erro fatal: %v", err)
	}
}
