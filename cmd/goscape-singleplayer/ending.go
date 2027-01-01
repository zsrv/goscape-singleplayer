package main

import "sync"

// ending ends the process: once, and with the exit code of whatever ended it
// first. Everything that can end it goes through here, because each way of
// ending sets off the others: stopping the server for any reason wakes the
// goroutine that waits for the server to stop.
type ending struct {
	once sync.Once
	out  *output
	// stop stops the server and then closes the transports. Player saves and
	// the database are written during it, so it has to return before exit.
	stop func() error
	exit func(code int)
}

// serverEnded is called when the server has stopped: after a signal, after a
// failure, or because one of the methods below stopped it, in which case it
// does nothing.
func (e *ending) serverEnded(err error) {
	e.once.Do(func() {
		if err != nil {
			e.out.errorf("the server failed: %v", err)
			e.out.show("The game's server failed: %v", err)
			e.exit(1)
			return
		}
		e.exit(0)
	})
}

// clientEnded is called when the window was closed. It does not return.
func (e *ending) clientEnded(code int) {
	e.once.Do(func() {
		if err := e.stop(); err != nil {
			e.out.errorf("stopping the server: %v", err)
			if code == 0 {
				code = 1
			}
		}
		e.exit(code)
	})
	select {} // another goroutine is ending the process
}

// clientFailed is called when the client panicked, which is how it says that it
// cannot open a window. It does not return.
//
// The reason is reported before the server is stopped, so that it is there even
// if stopping takes long, and the process ends with 1 however cleanly the
// server stops.
func (e *ending) clientFailed(reason any, stack []byte) {
	e.once.Do(func() {
		const text = "The game cannot go on: %v\n\n" +
			"If its window never opened: it needs a desktop session and a graphics driver with OpenGL 2.1 or newer."
		e.out.errorf(text+"\n\n%s", reason, stack)
		if err := e.stop(); err != nil {
			e.out.errorf("stopping the server: %v", err)
		}
		e.out.show(text, reason)
		e.exit(1)
	})
	select {}
}
