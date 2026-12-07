package main

import (
	"log"

	"github.com/P0lt3rg31st/personal-finance-analytics/internal/httpserver"
)

func main() {
	if err := httpserver.Run("auth", ":8081"); err != nil {
		log.Fatalf("auth: %v", err)
	}
}
