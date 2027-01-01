package server

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/zsrv/goscape-singleplayer/internal/inproc"
)

// Boots the real module stack against a packed cache and verifies
// ready→stop. Needs a cache: GOSCAPE_SP_TEST_CACHE overrides; default is the
// sibling goscape-rev225 checkout's pack output (split layout: client/ +
// server/ under data/pack). Skips when absent so `go test ./...` stays green
// on a fresh machine.
func TestServerBootsReadyAndStops(t *testing.T) {
	cacheDir := os.Getenv("GOSCAPE_SP_TEST_CACHE")
	if cacheDir == "" {
		cacheDir = "../../../goscape-rev225/data/pack"
	}
	if err := CheckCache(cacheDir); err != nil {
		t.Skipf("packed cache unavailable: %v", err)
	}

	cfg, err := NewConfig(Options{
		DataDir:      t.TempDir(),
		CacheDir:     cacheDir,
		WorldPort:    43794, // offset from defaults so a dev server can coexist
		OndemandPort: 48080,
		LoginPort:    42104,
		FriendsPort:  42105,
	})
	if err != nil {
		t.Fatalf("NewConfig: %v", err)
	}

	var logged bytes.Buffer
	srv, err := Start(&logged, cfg)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	httpClient := &http.Client{Timeout: 2 * time.Second}
	if err := srv.WaitReady(ctx, httpClient, "http://127.0.0.1:48080"); err != nil {
		t.Fatalf("WaitReady: %v", err)
	}

	if err := srv.Stop(30 * time.Second); err != nil {
		t.Fatalf("Stop: %v", err)
	}

	select {
	case <-srv.Done():
	default:
		t.Fatal("Done not closed after successful Stop")
	}

	// The world is a part of the server with a logger of its own.
	for _, want := range []string{"component=world.server", "goscape stopped"} {
		if !strings.Contains(logged.String(), want) {
			t.Errorf("the log has no %q:\n%s", want, logged.String())
		}
	}
}

// Boots the real module stack on in-memory transports and proves the four
// loopback listeners are gone. Needs a cache, like the TCP boot test.
func TestServerBootsInProcess(t *testing.T) {
	cacheDir := os.Getenv("GOSCAPE_SP_TEST_CACHE")
	if cacheDir == "" {
		cacheDir = "../../../goscape-rev225/data/pack"
	}
	if err := CheckCache(cacheDir); err != nil {
		t.Skipf("packed cache unavailable: %v", err)
	}

	f := inproc.New()
	t.Cleanup(func() { _ = f.Close() })

	cfg, err := NewConfig(Options{
		DataDir:      t.TempDir(),
		CacheDir:     cacheDir,
		WorldPort:    43594,
		OndemandPort: 8080,
		LoginPort:    2004,
		FriendsPort:  2005,
		Fabric:       f,
	})
	if err != nil {
		t.Fatalf("NewConfig: %v", err)
	}

	srv, err := Start(io.Discard, cfg)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	ondemandEP := f.Endpoint(EndpointOndemand, inproc.OndemandBufSize)
	httpClient := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DialContext: ondemandEP.DialContext}}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := srv.WaitReady(ctx, httpClient, "http://ondemand"); err != nil {
		t.Fatalf("WaitReady over in-process HTTP: %v", err)
	}

	// The whole point: no socket anywhere.
	for _, port := range []int{43594, 8080, 2004, 2005} {
		addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
		conn, err := net.DialTimeout("tcp", addr, 250*time.Millisecond)
		if err == nil {
			conn.Close()
			t.Errorf("something is listening on %s; the in-process build must bind nothing", addr)
		}
	}

	if err := srv.Stop(30 * time.Second); err != nil {
		t.Fatalf("Stop: %v", err)
	}
}
