package main

import (
	"log"

	"github.com/P0lt3rg31st/personal-finance-analytics/internal/httpserver"
)

func main() {
	if err := httpserver.Run("gateway", ":8080"); err != nil {
		log.Fatalf("gateway: %v", err)
	}
}
