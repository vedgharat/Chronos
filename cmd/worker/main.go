package main

import (
	"log/slog"
	"os"

	"chronos/internal/app"
)

func main() {
	if err := app.Run(true); err != nil {
		slog.Error("chronos worker stopped", "error", err)
		os.Exit(1)
	}
}
