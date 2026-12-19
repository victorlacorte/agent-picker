package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/victorlacorte/agent-picker/internal/agentpicker"
)

func main() {
	// Cancel on these signals so child processes are stopped, rather than
	// left running when the popup closes or the user interrupts the picker.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	code := agentpicker.NewApp().Main(ctx, os.Args[1:])
	stop()
	os.Exit(code)
}
