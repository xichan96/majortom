// Command desktop runs the majortom local agent inside a native desktop window.
//
// It reuses the same runtime wiring as `majortom serve`: the Gin engine (API +
// WebSocket + embedded frontend) is served on a loopback-only, kernel-assigned
// port, and a mygo window points at it. The frontend uses relative URLs and
// derives its WebSocket URL from location.host, so no frontend change is needed.
package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"

	"github.com/xichan96/majortom/cmd/server/router"
	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/internal/di"
)

const (
	windowTitle  = "majortom"
	windowWidth  = 1280
	windowHeight = 860
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run() error {
	if err := agent.EnsureMajortomHome(); err != nil {
		return err
	}
	configPath := agent.DefaultConfigPath()
	if err := ensureConfig(configPath); err != nil {
		return err
	}
	cfg, err := agent.LoadConfig(configPath)
	if err != nil {
		return err
	}
	rt, err := di.BuildRuntime(di.Params{Config: cfg, ConfigPath: configPath})
	if err != nil {
		return err
	}
	defer rt.Close()

	// Loopback only, kernel-assigned port: never collides with a running
	// `majortom serve` and never accepts connections from other hosts.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           router.New(rt),
		ReadHeaderTimeout: 10 * time.Second,
	}

	serveErr := make(chan error, 1)
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
		}
	}()

	baseURL := "http://" + ln.Addr().String()

	mygo.App.SetName(windowTitle)
	mygo.App.WhenReady(func() {
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:  windowTitle,
			URL:    baseURL,
			Width:  windowWidth,
			Height: windowHeight,
		})
		win.Page().OnDidFailLoad(func(e *mygo.LoadError) {
			fmt.Fprintln(os.Stderr, "page load failed:", e)
		})
	})

	// Shut the HTTP server down when the app quits.
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})

	// A failing listener must not leave a window pointing at a dead port.
	go func() {
		if err := <-serveErr; err != nil {
			fmt.Fprintln(os.Stderr, "http server error:", err)
			mygo.App.Exit(1)
		}
	}()

	return mygo.App.Run()
}

// ensureConfig writes the sample config on first launch so the runtime has a
// model to build its factory with; an existing config is never overwritten.
func ensureConfig(path string) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(agent.SampleConfig()), 0o600)
}
