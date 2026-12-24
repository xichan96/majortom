// RunServer starts the majortom HTTP / WebSocket service.
package run

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"github.com/xichan96/majortom/cmd/majortom/router"
	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/internal/di"
)

// RunServer starts the Gin web service and handles graceful shutdown.
func RunServer(args []string) error {
	if err := agent.EnsureMajortomHome(); err != nil {
		return err
	}
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	listen := fs.String("listen", envOr("MAJORTOM_LISTEN", ":8787"), "listen address")
	configPath := fs.String("config", agent.DefaultConfigPath(), "config file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := agent.LoadConfig(*configPath)
	if err != nil {
		return err
	}
	rt, err := di.BuildRuntime(di.Params{Config: cfg, ConfigPath: *configPath})
	if err != nil {
		return err
	}
	defer rt.Close()

	srv := &http.Server{
		Addr:    *listen,
		Handler: router.New(rt),
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		fmt.Printf("majortom web service started: http://127.0.0.1%s\n", *listen)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
		return nil
	}
}
