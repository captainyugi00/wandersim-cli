// Command wandersim is the agentic coding CLI for wandersim.
package main

import (
	"context"
	"os"
	"os/signal"

	"github.com/captainyugi00/wandersim-cli/internal/app"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := app.Run(ctx, os.Args[1:], app.IO{In: os.Stdin, Out: os.Stdout, Err: os.Stderr})
	stop()
	os.Exit(int(code))
}
