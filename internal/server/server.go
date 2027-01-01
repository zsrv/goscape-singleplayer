package server

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/goscape/goscape-services/pkg/util/log"
	"github.com/zsrv/goscape/cmd/goscape/app"
)

// Server is the goscape stack running inside this process.
type Server struct {
	app  *app.App
	done chan struct{}
	err  error // app.Run's result; valid only after done is closed
}

// NewLogger builds the server-side logger the same way cmd/goscape does
// (text handler, info level), writing to w.
func NewLogger(w io.Writer) (*slog.Logger, error) {
	return log.NewLogger(slog.LevelInfo, "text", w)
}

// Start creates the state directories, constructs the app, and runs it on a
// background goroutine. app.Run installs the process SIGINT/SIGTERM handler —
// in singleplayer the server is the intended owner of shutdown signals; the
// binary watches Done to exit after a signal-driven stop.
func Start(logger *slog.Logger, cfg *app.Config) (*Server, error) {
	for _, dir := range []string{
		filepath.Dir(cfg.Database.SQLite.DSN),
		cfg.Login.SavePath,
		cfg.OnDemand.PublicDir,
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create state dir: %w", err)
		}
	}

	a, err := app.New(logger, *cfg)
	if err != nil {
		return nil, fmt.Errorf("construct server app: %w", err)
	}

	s := &Server{app: a, done: make(chan struct{})}
	go func() {
		s.err = a.Run()
		close(s.done)
	}()
	return s, nil
}

// Done is closed when app.Run returns — after Stop, a shutdown signal, or a
// module failure. Err reports why; call it only after Done is closed.
func (s *Server) Done() <-chan struct{} { return s.done }

func (s *Server) Err() error { return s.err }

// WaitReady polls the ondemand /crc endpoint until it serves 200, the server
// dies, or ctx expires. /crc is the first thing the game client fetches at
// boot, so "crc answers" is exactly the readiness the client needs. The
// client and base URL come from the caller because the transport underneath
// may be in-memory rather than TCP; each Get here runs with whatever
// deadline is attached to it, not ctx, so the caller's httpClient must carry
// its own per-attempt timeout (e.g. Timeout: 2 * time.Second) — otherwise, in
// fabric mode, bufconn's DialContext blocks until Accept and a Get that never
// returns would keep this loop from ever reaching the select on
// ctx.Done()/s.done, making the deadline below unenforceable.
func (s *Server) WaitReady(ctx context.Context, httpClient *http.Client, baseURL string) error {
	url := baseURL + "/crc"
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	lastProbe := "no probe completed"
	for {
		resp, err := httpClient.Get(url)
		if err == nil {
			if resp.StatusCode == http.StatusOK {
				resp.Body.Close()
				return nil
			}
			lastProbe = fmt.Sprintf("status %d", resp.StatusCode)
			resp.Body.Close()
		} else {
			lastProbe = err.Error()
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("server not ready before deadline (last probe of %s: %s): %w", url, lastProbe, ctx.Err())
		case <-s.done:
			return fmt.Errorf("server exited during startup: %w", s.err)
		case <-ticker.C:
		}
	}
}

// Stop asks the app to shut down and waits up to timeout for Run to return —
// player saves and the sqlite database flush during service shutdown, so the
// caller must not os.Exit before this returns. Call only after Start
// succeeded and WaitReady returned nil (app.Stop panics on a non-running
// app). Safe if the app already stopped on its own: app.Stop's underlying
// signal-handler Stop is idempotent.
func (s *Server) Stop(timeout time.Duration) error {
	s.app.Stop()
	select {
	case <-s.done:
		return s.err
	case <-time.After(timeout):
		return fmt.Errorf("server did not stop within %s", timeout)
	}
}
