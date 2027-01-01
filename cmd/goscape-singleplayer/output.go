package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
)

// output is where this program says what it has to say: always the terminal,
// the log file as soon as the data folder is ours, and a message box where
// there is nobody at a terminal to read it.
//
// The log is written on every platform and however the program was started. A
// program that was started by a double click has no terminal, and "nothing
// happens" is then all its player can report.
type output struct {
	log    *os.File // nil until openLog, and while stdout and stderr are the log
	dialog bool     // started without any terminal: say in a window why there is no game
	exit   func(int)
}

// openLog starts this run's log in dataDir. The caller must hold the folder:
// the file is emptied, and another running copy may be writing to it.
func (o *output) openLog(dataDir string, stdioUsable bool) error {
	f, err := openLogFile(dataDir)
	if err != nil {
		return err
	}
	if !stdioUsable {
		// Everything goes to the file, the runtime's own writes included, so
		// there is nothing left to copy to it.
		redirectStdio(f)
		return nil
	}
	o.log = f
	// The trace of a panic in any goroutine, which no Go code gets to see.
	return debug.SetCrashOutput(f, debug.CrashOptions{})
}

// writer is a stream for the server's log. The file comes first: a terminal
// that has been closed must not keep a line from it.
func (o *output) writer() io.Writer {
	if o.log == nil {
		return os.Stdout
	}
	return io.MultiWriter(o.log, os.Stdout)
}

func (o *output) errorf(format string, args ...any) {
	if o.log != nil {
		_, _ = fmt.Fprintf(o.log, format+"\n", args...)
	}
	_, _ = fmt.Fprintf(os.Stderr, format+"\n", args...)
}

// show puts the reason there is no game where somebody without a terminal sees
// it. It waits until they have closed the window.
func (o *output) show(format string, args ...any) {
	if o.dialog {
		showMessage(fmt.Sprintf(format, args...))
	}
}

func (o *output) fatalf(format string, args ...any) {
	o.errorf(format, args...)
	o.show(format, args...)
	o.exit(1)
}

// logFilePath is where the log is.
//
// Under -data-dir rather than beside the executable: -data-dir is already the
// one directory this command requires to be writable — the sqlite database and
// the player saves live there — while the binary itself is often unpacked
// somewhere read-only, or under Program Files where a write would be
// virtualised somewhere the user will never find it.
func logFilePath(dataDir string) string {
	return filepath.Join(dataDir, "logs", logFileName)
}

// openLogFile creates the log directory and opens this run's log.
//
// O_TRUNC: the question this file answers is always "why did the run I just
// did fail", so the previous run's bytes are noise, and a file nobody ever
// looks at must not grow without bound. O_APPEND: the runtime writes a crash
// through a descriptor of its own.
func openLogFile(dataDir string) (*os.File, error) {
	path := logFilePath(dataDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create log directory: %w", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|os.O_APPEND, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open log file: %w", err)
	}
	return f, nil
}
