// Command alloy manages personal local Alloy servers.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"slices"
	"syscall"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := Run(ctx, os.Args[1:], os.Stdin, os.Stdout); err != nil {
		if !slices.Contains(os.Args[1:], "--json") {
			fmt.Fprintln(os.Stderr, "alloy:", safeText(err.Error()))
		}

		os.Exit(1)
	}
}
