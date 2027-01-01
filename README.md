# goscape-singleplayer

A single-binary, singleplayer RuneScape: the
[goscape](https://github.com/goscape/goscape) server stack and the
[goscape-client](https://github.com/goscape/goscape-client) game client running in
one process, communicating over in-memory transports (or loopback TCP with
`--expose-tcp`).

No server to deploy, no configuration file, no account to register — run a
release binary, or build one and point it at a packed game cache, and you are
at the login screen. Close the window and the embedded server shuts down
gracefully, flushing your saves.

## Branches

`main` carries documentation only. The launcher lives on the revision branches,
each pinned to the same-named branches of both upstream projects:

| Branch | Revision | Cache layout |
|---|---|---|
| [`rev-291`](https://github.com/goscape/goscape-singleplayer/tree/rev-291) | 291 | flat, separate `wordenc` |
| [`rev-289`](https://github.com/goscape/goscape-singleplayer/tree/rev-289) | 289 | flat, separate `wordenc` |
| [`rev-274`](https://github.com/goscape/goscape-singleplayer/tree/rev-274) | 274 | flat, separate `wordenc` |
| [`rev-254`](https://github.com/goscape/goscape-singleplayer/tree/rev-254) | 254 | flat, separate `wordenc` |
| [`rev-245.2`](https://github.com/goscape/goscape-singleplayer/tree/rev-245.2) | 245.2 | flat, separate `wordenc` |
| [`rev-244`](https://github.com/goscape/goscape-singleplayer/tree/rev-244) | 244 | flat, separate `wordenc` |
| [`rev-225`](https://github.com/goscape/goscape-singleplayer/tree/rev-225) | 225 | split `client/` + `server/`, `wordenc` inside the cache |

All of them are maintained. Each branch's README has the build and run
instructions for that revision, including the flags that differ between them.

## Quick start

A [release](https://github.com/goscape/goscape-singleplayer/releases) binary
carries the game content and needs nothing else. Your character and your world
are in `data/rev291` beside where you start it; each revision has a folder of
its own there. To build from source:

```bash
git clone -b rev-291 https://github.com/goscape/goscape-singleplayer
cd goscape-singleplayer
CGO_ENABLED=1 go build -o goscape-singleplayer ./cmd/goscape-singleplayer
./goscape-singleplayer --cache-dir /path/to/pack
```

Requirements: Go 1.27 or newer, and **CGO** — the client links GLFW, OpenGL and
ALSA. On Debian or Ubuntu the system packages are the ones in
[goscape-client's `apt-packages.txt`](https://github.com/goscape/goscape-client/blob/rev-291/.devcontainer/apt-packages.txt).

**A build from source contains no game assets.** You supply the packed cache;
`make pack` in a [goscape](https://github.com/goscape/goscape) checkout on the
matching revision branch produces one.

## How the pieces fit

This repository contains no game logic. It is the launcher:

- `internal/server` builds the goscape app configuration for a self-contained
  stack — `world`, `login`, `friends`, `ondemand` and SQLite, every module
  enabled, on in-memory transports (`internal/inproc`) unless `--expose-tcp`
  asks for loopback listeners, all state rooted under `--data-dir` — and owns
  the embedded server's start, readiness and shutdown.
- `cmd/goscape-singleplayer` starts that server, waits for it to report ready,
  then opens the client window against it. Four things can end the
  process — the window closing, a signal, a server module failing, or a client
  that cannot go on — and all of them go through one `sync.Once`, so that the
  server stops exactly once and player saves always flush before exit.
- `internal/datadir` locks the data folder for as long as the game runs, and
  keeps the revisions out of each other's.

Both upstreams are pinned by exact pseudo-version in each branch's `go.mod`,
checksummed in `go.sum`. There are deliberately no `replace` directives: a
clone builds with nothing else checked out. [`CONTRIBUTING.md`](CONTRIBUTING.md)
covers how those pins are maintained.

## Security

This is a singleplayer launcher and its trust model is one trusted user on one
machine. By default there is no listener at all. `--expose-tcp` opens loopback
ports, whose internal `login` and `friends` gRPC services have no
authentication, and accounts auto-register by design.
[`SECURITY.md`](SECURITY.md) has the details, including what loopback binding
does not protect against on a shared machine.

To run goscape for more than one player, run the real server instead of this
launcher.

## License

MIT — see [LICENSE](LICENSE). This launcher combines two MIT-licensed projects
derived from [Lost City](https://github.com/LostCityRS)'s work; [`NOTICE`](NOTICE)
carries the attribution. The original RuneScape client and server are the
intellectual property of Jagex Ltd; this is an unofficial, fan-made
preservation and study effort, not affiliated with or endorsed by Jagex. The
NOTICE says what release binaries embed.
