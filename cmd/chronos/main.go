package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"chronos/internal/cli"
	"chronos/internal/integrity"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := cli.Command().ExecuteContext(ctx); err != nil {
		fmt.Fprintln(os.Stderr, err)
		switch {
		case errors.Is(err, integrity.ErrTrust), errors.Is(err, integrity.ErrSignature):
			os.Exit(2)
		case errors.Is(err, integrity.ErrContent), errors.Is(err, integrity.ErrSchema), errors.Is(err, integrity.ErrLimits):
			os.Exit(3)
		default:
			os.Exit(1)
		}
	}
}
