package main

import (
	"log/slog"
	"os"

	"chronos/internal/app"
)

func main() {
	if err := app.Run(false); err != nil {
		slog.Error("chronos server stopped", "error", err)
		os.Exit(1)
	}
}
