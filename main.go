// Command go-seek-help indexes Markdown and serves a searchable help site.
package main

import (
	"context"
	"errors"
	"log"
	"os"
	"os/signal"
	"syscall"
)

func setting(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, args []string) error {
	usage := errors.New("usage: go-seek-help index|serve")
	if len(args) != 1 {
		return usage
	}

	index := setting("CORPUS_PATH", "data/corpus.json")
	switch args[0] {
	case "index":
		return runIndexer(ctx, index)
	case "serve":
		return runServer(ctx, index)
	default:
		return usage
	}
}
