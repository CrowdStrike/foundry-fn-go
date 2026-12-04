package fdk

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
)

// Runner defines the runtime that executes the request/response handler lifecycle.
// The SDK cancels ctx on SIGTERM or os.Interrupt; a Runner must shut down and
// return once ctx is done. A second signal kills the process.
type Runner func(ctx context.Context, newHandlerFn func(context.Context, *slog.Logger) Handler)

// RegisterRunner registers a runner. The runner must return once its ctx is
// done; the SDK cancels that ctx on SIGTERM or os.Interrupt.
func RegisterRunner(runnerType string, r Runner) {
	if _, ok := runners[runnerType]; ok {
		panic(fmt.Sprintf("runner type already exists: %q", runnerType))
	}

	runners[runnerType] = r
}

func run(ctx context.Context, newHandlerFn func(context.Context, *slog.Logger) Handler) {
	rt := os.Getenv("CS_RUNNER_TYPE")
	if rt == "" {
		rt = "http"
	}

	r := runners[rt]
	if r == nil {
		panic(fmt.Sprintf("invalid RUNNER_TYPE provided: %q", rt))
	}

	// Cancel ctx on SIGTERM/interrupt so every runner can shut down gracefully.
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGTERM, os.Interrupt)
	defer stop()
	go func() {
		// Restore default signal handling so a second signal kills the process,
		// e.g. during a slow drain or in a runner that ignores ctx.
		<-ctx.Done()
		stop()
	}()

	r(ctx, newHandlerFn)
}

var runners = map[string]func(ctx context.Context, newHandlerFn func(context.Context, *slog.Logger) Handler){
	"http": runHTTP,
}
