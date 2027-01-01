#!/usr/bin/env bash
# start-check.sh <program> [option...]
#
# Starts the program on a virtual screen, as a player would, and sees that the
# title screen comes up; that a second copy on the same data folder is refused;
# and that it ends cleanly. Then starts it without a screen, which has to be an
# error that says why. Everything a build can get wrong without failing is in
# between: an embedded pack that does not fit the server or the client, a
# missing library, a server that does not come up.
#
# Needs Xvfb, ImageMagick (import, identify) and Mesa's software OpenGL.
set -euo pipefail

program=$(realpath "$1")
shift
work=$(mktemp -d)
cd "$work"
pids=()
cleanup() {
  for p in "${pids[@]}"; do kill "$p" 2>/dev/null || true; done
  wait 2>/dev/null || true
  rm -rf "$work"
}
trap cleanup EXIT

fail() {
  echo "start-check: $1" >&2
  for f in ./*.out data/*/logs/*.log; do
    [ -f "$f" ] || continue
    echo "--- $f" >&2
    tail -n 40 "$f" >&2
  done
  exit 1
}

# Nothing of the desktop this may be run on: no Wayland, no sound server.
unset DISPLAY WAYLAND_DISPLAY XAUTHORITY XDG_RUNTIME_DIR PULSE_SERVER
export HOME=$work LIBGL_ALWAYS_SOFTWARE=1

mkfifo screen.fifo
exec 3<>screen.fifo
Xvfb -displayfd 3 -screen 0 1024x768x24 -nolisten tcp +extension GLX >xvfb.out 2>&1 &
pids+=($!)
read -r -t 20 screen <&3 || fail "no virtual screen"
export DISPLAY=:$screen

"$program" "$@" >first.out 2>&1 &
first=$!
pids+=("$first")

# The progress bar has a handful of colours; the title screen, which is drawn
# from the game's own files, has thousands.
colours=0
for _ in $(seq 90); do
  sleep 1
  kill -0 "$first" 2>/dev/null || fail "the program ended by itself"
  colours=$(import -silent -window root miff:- | identify -format '%k' -)
  [ "$colours" -gt 1000 ] && break
done
[ "$colours" -gt 1000 ] || fail "no title screen after 90 seconds ($colours colours on the screen)"
echo "title screen: $colours colours"

code=0
timeout 30 "$program" "$@" >second.out 2>&1 || code=$?
[ "$code" = 1 ] || fail "a second copy on the same data folder ended with $code, want 1"
grep -q 'already running' second.out || fail "the second copy does not say why it ended"
echo "a second copy is refused"

kill -TERM "$first"
code=0
wait "$first" || code=$?
[ "$code" = 0 ] || fail "ended with $code, want 0"
echo "ended cleanly"

unset DISPLAY
code=0
timeout 60 "$program" "$@" >noscreen.out 2>&1 || code=$?
[ "$code" = 1 ] || fail "without a screen it ended with $code, want 1"
grep -q 'The game cannot go on' data/*/logs/*.log || fail "without a screen the log does not say why there is no game"
echo "without a screen it says why"
