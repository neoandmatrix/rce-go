package main

import (
	"context"
	"log"
	"time"

	"rce/internal/config"
	"rce/internal/db"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	settings := config.LoadPersistence()
	pool, err := db.Open(ctx, settings.DatabaseURL, settings.DatabaseMaxConnections)
	if err != nil {
		log.Fatalf("open database: %v", err)
	}
	defer pool.Close()
	if err := db.Migrate(ctx, pool); err != nil {
		log.Fatalf("migrate database: %v", err)
	}
	log.Print("database migrations applied")
}
