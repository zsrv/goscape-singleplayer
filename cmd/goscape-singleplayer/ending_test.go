package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// endingOf runs f against an ending whose server closes done when it is
// stopped, as the real one does, and a goroutine that waits for that, as main's
// does. It returns the exit code of the process that f ends, and the log.
func endingOf(t *testing.T, stopErr error, f func(e *ending)) (code int, log string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "log")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()

	codes := make(chan int, 2)
	done := make(chan struct{})
	e := &ending{
		out: &output{log: file},
		stop: func() error {
			close(done)
			time.Sleep(20 * time.Millisecond) // the watcher gets every chance to be first
			return stopErr
		},
		exit: func(c int) {
			codes <- c
			runtime.Goexit() // os.Exit does not return either
		},
	}
	go func() {
		<-done
		e.serverEnded(stopErr)
	}()
	go f(e)

	code = <-codes
	select {
	case again := <-codes:
		t.Errorf("the process was ended twice, with %d and then with %d", code, again)
	case <-time.After(20 * time.Millisecond):
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return code, string(b)
}

// Without a window there is no game, and both the player and a script have to be
// told so. Stopping the server cleanly on the way out once turned this into a
// silent success.
func TestNoWindowIsAnErrorAndSaysWhy(t *testing.T) {
	code, log := endingOf(t, nil, func(e *ending) {
		runWindow(func() { panic("glfw init: no display") }, e.clientFailed)
	})
	if code != 1 {
		t.Errorf("exit code %d, want 1", code)
	}
	for _, want := range []string{"glfw init: no display", "ending_test.go"} {
		if !strings.Contains(log, want) {
			t.Errorf("the log lacks %q:\n%s", want, log)
		}
	}
}

func TestClosingTheWindowEndsCleanly(t *testing.T) {
	code, _ := endingOf(t, nil, func(e *ending) { e.clientEnded(0) })
	if code != 0 {
		t.Errorf("exit code %d, want 0", code)
	}
}

func TestAServerThatCannotStopCleanlyIsAnError(t *testing.T) {
	code, log := endingOf(t, errors.New("disk full"), func(e *ending) { e.clientEnded(0) })
	if code != 1 {
		t.Errorf("exit code %d, want 1", code)
	}
	if !strings.Contains(log, "disk full") {
		t.Errorf("the log lacks the reason:\n%s", log)
	}
}

func TestServerThatEndsByItself(t *testing.T) {
	code, _ := endingOf(t, nil, func(e *ending) { e.serverEnded(nil) })
	if code != 0 {
		t.Errorf("after a signal: exit code %d, want 0", code)
	}
	code, log := endingOf(t, nil, func(e *ending) { e.serverEnded(errors.New("no such table")) })
	if code != 1 || !strings.Contains(log, "no such table") {
		t.Errorf("after a failure: exit code %d, want 1; the log:\n%s", code, log)
	}
}
