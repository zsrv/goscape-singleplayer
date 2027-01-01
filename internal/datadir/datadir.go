// Package datadir takes a folder for one running game of one revision.
//
// Two things can spoil a game, and neither shows until it is too late. Two
// programs on the same folder each hold the character in memory, and the one
// that is closed last writes its state over what was played in the other. And
// programs of different revisions do not understand each other's database. So
// a folder is locked for as long as the program runs, and it says which
// revision it belongs to.
package datadir

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	lockName     = "lock"
	revisionName = "revision"
)

// ErrInUse says that another running program has the folder.
var ErrInUse = errors.New("the game is already running with this data folder")

// OtherRevisionError says that the folder holds a game of another revision.
type OtherRevisionError struct {
	Dir  string
	Have string // the revision the folder belongs to
	Want string // the revision of this program
}

func (e *OtherRevisionError) Error() string {
	return fmt.Sprintf("the data folder %s holds a game of revision %s, and this program is revision %s: "+
		"each revision needs a folder of its own", e.Dir, e.Have, e.Want)
}

// Claim is a folder that belongs to this process until Release, or until the
// process ends, however it ends: the lock is the operating system's, so a
// crash leaves nothing behind that has to be cleaned up. Keep it reachable:
// a Claim that is collected closes its file, and with it the lock is gone.
type Claim struct {
	lock *os.File
}

// Take makes dir if it is not there, locks it and marks it as revision's.
func Take(dir, revision string) (*Claim, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("make the data folder: %w", err)
	}

	f, err := os.OpenFile(filepath.Join(dir, lockName), os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open the data folder's lock: %w", err)
	}
	c := &Claim{lock: f}
	if err := lock(f); err != nil {
		c.Release()
		if errors.Is(err, ErrInUse) {
			return nil, fmt.Errorf("%w: %s", ErrInUse, dir)
		}
		return nil, fmt.Errorf("lock the data folder %s: %w", dir, err)
	}

	// Under the lock, so that two programs cannot both find no mark.
	if err := mark(dir, revision); err != nil {
		c.Release()
		return nil, err
	}
	return c, nil
}

func mark(dir, revision string) error {
	path := filepath.Join(dir, revisionName)
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read the data folder's revision: %w", err)
	}
	switch have := strings.TrimSpace(string(b)); have {
	case revision:
		return nil
	case "": // new, or the program died before it had written the mark
		if err := os.WriteFile(path, []byte(revision+"\n"), 0o644); err != nil {
			return fmt.Errorf("write the data folder's revision: %w", err)
		}
		return nil
	default:
		return &OtherRevisionError{Dir: dir, Have: have, Want: revision}
	}
}

// Release gives the folder up.
func (c *Claim) Release() { _ = c.lock.Close() }
