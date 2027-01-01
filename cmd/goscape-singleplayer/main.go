// Command goscape-singleplayer runs a complete singleplayer game: the full
// goscape server stack (world, login, friends, ondemand, sqlite) and the
// goscape-client game window in the same process. By default everything
// rides in-memory transports and the process opens no sockets; --expose-tcp
// restores the loopback ports for debugging (a second client, tcpdump, curl).
//
// Exit paths, all of them through the one type in ending.go, which ends the
// process once and with the exit code of whatever came first:
//   - window closed → clientextras.ExitFunc → the server stops, then the
//     fabric closes (only after the server has stopped) → exit 0
//   - SIGINT/SIGTERM → app's signal handler stops the services → exit 0
//   - server module failure → exit 1
//   - the client panics, above all because no window can be opened (no
//     display, no OpenGL) → runWindow reports why, stops the server so that
//     sqlite closes cleanly → exit 1
//
// The data folder belongs to one revision and to one running program; package
// datadir has the reasons.
//
// Windows output. The Windows build links as a GUI app (-H windowsgui), so
// double-clicking it opens the game window and nothing else — no console
// window alongside. Started from a terminal it still writes there, by
// attaching to the console it was launched from. Started from Explorer it has
// no standard streams at all: what it says is in its log file only, a message
// box says why there is no game, and -console asks for a console window as
// well. console_windows.go holds the detail, output.go the log file, which is
// written on every platform.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"github.com/zsrv/goscape-client/pkg/jagex2/client/clientextras"
	"github.com/zsrv/goscape-client/pkg/jagex2/launch"
	"github.com/zsrv/goscape-singleplayer/internal/build"
	"github.com/zsrv/goscape-singleplayer/internal/content"
	"github.com/zsrv/goscape-singleplayer/internal/datadir"
	"github.com/zsrv/goscape-singleplayer/internal/inproc"
	"github.com/zsrv/goscape-singleplayer/internal/server"
)

const (
	// defaultDataDir is the -data-dir default: a folder for each revision, so
	// that the releases of two revisions can be unpacked and started in the
	// same place.
	defaultDataDir = "./data/rev" + build.GameRevision

	logFileName = "goscape-singleplayer.log"
)

// options is the parsed command line. Separating it from main keeps flag
// parsing and validation reachable from a test — main itself cannot be
// tested, because it ends in launch.Run opening a real window.
type options struct {
	dataDir     string
	cacheDir    string
	wordencPath string

	worldPort    int
	ondemandPort int
	loginPort    int
	friendsPort  int

	exposeTCP bool
	lowMemory bool
	members   bool

	// console asks the Windows build for a console window. Declared on every
	// platform so shortcuts, scripts and docs stay portable; inert everywhere
	// else, which main reports rather than ignores.
	console bool

	// explicitCacheDir records whether -cache-dir was actually passed, which
	// content.ResolveCacheDir needs to tell "user asked for this directory"
	// apart from "nobody said, so the embedded bundle may win".
	explicitCacheDir bool

	// explicit names every flag the user actually passed, so a flag that is
	// accepted but cannot take effect can be reported rather than ignored. A
	// default value cannot carry this; only flag.Visit can.
	explicit map[string]bool
}

// parseArgs parses and validates args. done is true when the command has
// already finished its work and the game must not start (--version). A
// non-nil error is a usage problem; the flag package has already reported
// syntax errors to out by then.
func parseArgs(args []string, out io.Writer) (opts *options, done bool, err error) {
	fs := flag.NewFlagSet("goscape-singleplayer", flag.ContinueOnError)
	fs.SetOutput(out)

	dataDir := fs.String("data-dir", defaultDataDir, "directory for the world database and player saves")
	cacheDir := fs.String("cache-dir", "./data/pack", "packed game cache directory (goscape `make pack` output)")
	wordencPath := fs.String("wordenc-path", "", "raw wordenc jagfile for the chat word-filter (default: <cache-dir>/../raw/wordenc)")
	worldPort := fs.Int("world-port", 43594, "loopback game (world) TCP port")
	ondemandPort := fs.Int("ondemand-port", 8080, "loopback cache/OnDemand HTTP port")
	loginPort := fs.Int("login-port", 2004, "loopback login gRPC port (internal)")
	friendsPort := fs.Int("friends-port", 2005, "loopback friends gRPC port (internal)")
	exposeTCP := fs.Bool("expose-tcp", false, "bind the loopback ports instead of running everything in-process (debugging: lets a second client, tcpdump or curl reach the server)")
	mem := fs.String("mem", "high", "client memory mode: high|low")
	worldType := fs.String("world-type", "members", "world type: free|members")
	showVersion := fs.Bool("version", false, "print build and content provenance, then exit")
	console := fs.Bool("console", false, "Windows only: also open a console window for log output when launched from Explorer (a console inherited from a terminal is always used, with or without this)")

	if err := fs.Parse(args); err != nil {
		return nil, false, err
	}

	if *showVersion {
		fmt.Fprintln(out, build.Info())
		fmt.Fprintln(out, content.Info())
		return nil, true, nil
	}

	o := &options{
		dataDir:      *dataDir,
		cacheDir:     *cacheDir,
		wordencPath:  *wordencPath,
		worldPort:    *worldPort,
		ondemandPort: *ondemandPort,
		loginPort:    *loginPort,
		friendsPort:  *friendsPort,
		exposeTCP:    *exposeTCP,
		console:      *console,
	}

	switch *mem {
	case "high":
		o.lowMemory = false
	case "low":
		o.lowMemory = true
	default:
		return nil, false, fmt.Errorf("invalid -mem %q (want high|low)", *mem)
	}

	switch *worldType {
	case "free":
		o.members = false
	case "members":
		o.members = true
	default:
		return nil, false, fmt.Errorf("invalid -world-type %q (want free|members)", *worldType)
	}

	o.explicit = make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { o.explicit[f.Name] = true })
	o.explicitCacheDir = o.explicit["cache-dir"]

	return o, false, nil
}

// wantsConsole reports whether args ask for a console window.
//
// The console has to exist before the first write, which is earlier than the
// real parseArgs call can help with: the flag package reports usage errors to
// its output, and on a windowsgui binary launched from Explorer that output
// has nowhere to go yet. So the command line is parsed twice — here with the
// output discarded, purely to learn the intent, and then for real.
//
// Reusing parseArgs rather than scanning os.Args is what keeps the two passes
// from disagreeing about what the command line says: a hand-rolled scan has to
// know which flags take a value to tell `-console` the flag from `-console`
// the value of -cache-dir, and there is no reason to maintain that knowledge
// twice. It holds only while parseArgs stays free of side effects other than
// writing to out.
//
// -version short-circuits parseArgs before options exist, so `-console
// -version` reports false. That combination has no use — an AllocConsole
// window closes with the process — and every launch from a terminal has stdio
// without the flag anyway.
func wantsConsole(args []string) bool {
	opts, _, _ := parseArgs(args, io.Discard)
	return opts != nil && opts.console
}

// inertPortFlags names the port flags the user passed that cannot take effect
// in the selected mode, in flag-declaration order.
//
// In fabric mode each module serves an injected listener instead of binding,
// so Login.GRPCListenPort, Friends.GRPCListenPort and
// OnDemand.Server.HTTPListenPort are all overridden, and world's two bridge
// addresses are replaced with passthrough:/// targets. -world-port is NOT
// inert: the fabric routes the client's socket by it (BindPort) and
// cfg.OnDemand.Port derives portoff from it. Under --expose-tcp every port is
// bound for real, so nothing is inert.
func inertPortFlags(o *options) []string {
	if o.exposeTCP {
		return nil
	}
	var inert []string
	for _, name := range []string{"ondemand-port", "login-port", "friends-port"} {
		if o.explicit[name] {
			inert = append(inert, "-"+name)
		}
	}
	return inert
}

// consoleFlagInert reports whether -console was passed on a platform where it
// cannot do anything. Only the Windows build links as a GUI app, so only it
// has a hidden console to show.
//
// goos is a parameter rather than a read of runtime.GOOS so the answer for
// every platform is testable from any one of them.
func consoleFlagInert(o *options, goos string) bool {
	return o.console && goos != "windows"
}

// ondemandBaseURL is the base URL both the readiness probe and the client's
// ported fetch sites use for the ondemand HTTP service.
//
// Under --expose-tcp the port is real, so this is the loopback address the
// module actually binds. In fabric mode nothing binds at all and the injected
// dialer ignores the address, which makes the host arbitrary — so it is
// deliberately one that cannot resolve. A loopback host would mean that a
// dialer which somehow failed to be wired up would reach whatever really owns
// that port instead, and the readiness probe would report success against a
// stranger. RFC 2606 reserves .invalid as guaranteed never to resolve, so a
// mis-wiring fails loudly.
func ondemandBaseURL(inProcess bool, port int) string {
	if inProcess {
		return "http://ondemand.invalid"
	}
	return fmt.Sprintf("http://127.0.0.1:%d", port)
}

// runWindow invokes launch and hands a panic of it to failed.
//
// platform.newGLFWBackend panics rather than returning an error on glfw.Init,
// glfw.CreateWindow or gl.Init failure — the usual outcome on a headless or
// forwarded-display machine. Left alone, that panic would end the process with
// the server still running, leaving sqlite without a clean close.
//
// failed is not called when launch returns normally: that path belongs to
// clientextras.ExitFunc, which the client invokes itself.
func runWindow(launch func(), failed func(reason any, stack []byte)) {
	defer func() {
		if r := recover(); r != nil {
			failed(r, debug.Stack())
		}
	}()
	launch()
}

func main() {
	// First, before anything writes anything: the Windows build is a GUI
	// binary, which Windows starts with no standard handles unless something
	// hands them over, and the flag package's usage errors are already a
	// write. stdioUsable comes back false for exactly one launch shape — that
	// binary started from Explorer without -console — and is always true
	// elsewhere.
	stdioUsable := setupConsole(wantsConsole(os.Args[1:]))

	out := &output{dialog: !stdioUsable, exit: os.Exit}

	// Buffered rather than written straight out: the message box for somebody
	// without a terminal needs the text, too.
	var early strings.Builder
	opts, done, err := parseArgs(os.Args[1:], &early)
	if done {
		_, _ = io.WriteString(os.Stdout, early.String())
		return
	}
	if err != nil {
		out.fatalf("%s%v", early.String(), err)
	}

	// Before anything is written into the folder, the log included.
	claim, err := datadir.Take(opts.dataDir, build.GameRevision)
	switch _, other := errors.AsType[*datadir.OtherRevisionError](err); {
	case other:
		out.fatalf("%v.\nPass another folder with -data-dir, or none to use %s.", err, defaultDataDir)
	case err != nil:
		out.fatalf("%v", err)
	}
	defer claim.Release() // never reached: os.Exit ends every path, and the lock with it. It keeps claim alive.

	if err := out.openLog(opts.dataDir, stdioUsable); err != nil {
		out.errorf("warning: %v (this run has no log file)", err)
	}

	// Accepted-but-ignored flags are worth a word: without this, -login-port
	// 3000 silently changes nothing and the next hour goes on finding out why.
	if inert := inertPortFlags(opts); len(inert) > 0 {
		out.errorf("warning: %s ignored: those modules run in-process, so nothing binds a port (pass --expose-tcp to bind them)",
			strings.Join(inert, ", "))
	}
	if consoleFlagInert(opts, runtime.GOOS) {
		out.errorf("warning: -console ignored on %s: only the Windows build hides a console to begin with", runtime.GOOS)
	}

	bundle, haveBundle := content.Bundle()
	resolvedCacheDir, resolveErr := content.ResolveCacheDir(
		opts.explicitCacheDir, opts.cacheDir, opts.dataDir, bundle, haveBundle, content.PackDigest)
	if resolveErr != nil {
		out.fatalf("%v", resolveErr)
	}

	if err := server.CheckCache(resolvedCacheDir); err != nil {
		out.fatalf("%v", err)
	}

	var fabric *inproc.Fabric
	if !opts.exposeTCP {
		fabric = inproc.New()
	}

	cfg, err := server.NewConfig(server.Options{
		DataDir:      opts.dataDir,
		CacheDir:     resolvedCacheDir,
		WordEncPath:  opts.wordencPath,
		WorldPort:    opts.worldPort,
		OndemandPort: opts.ondemandPort,
		LoginPort:    opts.loginPort,
		FriendsPort:  opts.friendsPort,
		Fabric:       fabric,
	})
	if err != nil {
		out.fatalf("server config: %v", err)
	}

	if err := server.CheckWordEnc(cfg.World.WordEncPath); err != nil {
		out.fatalf("%v", err)
	}

	// Music is optional: the client logs one line and plays silence when the
	// SoundFont is missing, so a failure to place it must not stop a server
	// that is otherwise fine. Warn and carry on.
	if err := content.EnsureSoundFont(bundle, haveBundle, cfg.OnDemand.PublicDir); err != nil {
		out.errorf("warning: %v (music will be silent)", err)
	}

	logger, err := server.NewLogger(out.writer())
	if err != nil {
		out.fatalf("logger: %v", err)
	}

	srv, err := server.Start(logger, cfg)
	if err != nil {
		out.fatalf("server start: %v", err)
	}

	end := &ending{
		out:  out,
		exit: os.Exit,
		// The server first, the fabric after it: player saves and the sqlite
		// flush happen during service shutdown and still need their transports.
		stop: func() error {
			err := srv.Stop(server.StopTimeout)
			if fabric != nil {
				_ = fabric.Close()
			}
			return err
		},
	}

	// Spawned before the readiness wait so a signal-driven or failed boot can
	// never slip between WaitReady and this watcher and let launch.Run open a
	// window against a dead server. The client has no graceful stop (the stock
	// client's own exit path is os.Exit too), so leave once the server is down.
	go func() {
		<-srv.Done()
		end.serverEnded(srv.Err())
	}()

	// Two distinct clients, not one shared between readiness and asset
	// fetching: the probe needs a bounded per-attempt timeout so WaitReady's
	// deadline is actually enforceable (bufconn's DialContext blocks until
	// Accept, and Get otherwise carries context.Background() with no
	// deadline of its own); the asset fetcher must not cap large archive
	// downloads with that same short timeout.
	baseURL := ondemandBaseURL(fabric != nil, opts.ondemandPort)
	probeClient := &http.Client{Timeout: 2 * time.Second}
	var assetClient *http.Client // nil keeps clientextras.HTTPClient at http.DefaultClient
	transport := clientextras.TransportTCP
	var dialInProc func(port int) (net.Conn, error)

	if fabric != nil {
		ondemandEP := fabric.Endpoint(server.EndpointOndemand, inproc.OndemandBufSize)
		probeClient = &http.Client{Transport: &http.Transport{DialContext: ondemandEP.DialContext}, Timeout: 2 * time.Second}
		assetClient = &http.Client{Transport: &http.Transport{DialContext: ondemandEP.DialContext}}
		transport = clientextras.TransportInProc
		dialInProc = fabric.DialPort
	}

	readyCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	err = srv.WaitReady(readyCtx, probeClient, baseURL)
	cancel()
	if err != nil {
		out.fatalf("server failed to become ready: %v", err)
	}

	// Window close / client shutdown.
	clientextras.ExitFunc = end.clientEnded

	runWindow(func() {
		launch.Run(launch.Options{
			NodeID:          10, // must match the server's world.node-id / ondemand.node-id defaults (both 10)
			StoreID:         32,
			LowMemory:       opts.lowMemory,
			Members:         opts.members,
			Host:            "127.0.0.1",
			Transport:       transport,
			WorldPort:       opts.worldPort,
			WSPath:          "",
			OndemandBaseURL: baseURL,
			DialInProc:      dialInProc,
			HTTPClient:      assetClient,
		})
	}, end.clientFailed)
}
