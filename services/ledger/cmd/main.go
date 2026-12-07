package main

import (
	"log"

	"github.com/P0lt3rg31st/personal-finance-analytics/internal/httpserver"
)

func main() {
	if err := httpserver.Run("ledger", ":8082"); err != nil {
		log.Fatalf("ledger: %v", err)
	}
}
