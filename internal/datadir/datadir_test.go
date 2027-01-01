package datadir

import (
	"bufio"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestTakeMakesAndMarksTheFolder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data", "rev245.2")

	c, err := Take(dir, "291")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Release()

	b, err := os.ReadFile(filepath.Join(dir, "revision"))
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "291\n" {
		t.Errorf("the folder is marked %q, want %q", b, "291\n")
	}
}

func TestTakeAgainAfterRelease(t *testing.T) {
	dir := t.TempDir()
	for range 2 {
		c, err := Take(dir, "291")
		if err != nil {
			t.Fatal(err)
		}
		c.Release()
	}
}

func TestTakeRefusesAnotherRevisionsFolder(t *testing.T) {
	dir := t.TempDir()
	c, err := Take(dir, "225")
	if err != nil {
		t.Fatal(err)
	}
	c.Release()

	_, err = Take(dir, "291")
	var other *OtherRevisionError
	if !errors.As(err, &other) {
		t.Fatalf("Take = %v, want an OtherRevisionError", err)
	}
	if other.Have != "225" || other.Want != "291" {
		t.Errorf("got have %q, want %q", other.Have, other.Want)
	}

	// The refusal must neither keep the folder nor change whose it is.
	c, err = Take(dir, "225")
	if err != nil {
		t.Fatalf("the folder's own revision cannot take it any more: %v", err)
	}
	c.Release()
}

// A mark without content is what a program leaves that died between making the
// file and writing it.
func TestTakeRepairsAnEmptyMark(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "revision"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Take(dir, "291")
	if err != nil {
		t.Fatal(err)
	}
	c.Release()
}

// The lock has to hold against another process, and it has to go when that
// process is killed without a chance to clean up.
func TestTakeAgainstAnotherProcess(t *testing.T) {
	if dir := os.Getenv("DATADIR_TEST_HOLD"); dir != "" {
		c, err := Take(dir, "291")
		if err != nil {
			t.Fatal(err)
		}
		defer c.Release()
		_, _ = os.Stdout.WriteString("held\n")
		_, _ = io.Copy(io.Discard, os.Stdin) // until we are killed
		return
	}

	dir := t.TempDir()
	other := exec.Command(os.Args[0], "-test.run=^TestTakeAgainstAnotherProcess$")
	other.Env = append(os.Environ(), "DATADIR_TEST_HOLD="+dir)
	in, err := other.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := other.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Process.Kill() }()
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || line != "held\n" {
		t.Fatalf("the other process did not take the folder: %q, %v", line, err)
	}

	if _, err := Take(dir, "291"); !errors.Is(err, ErrInUse) {
		t.Errorf("Take = %v while another process has the folder, want ErrInUse", err)
	}

	if err := other.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = other.Wait()
	c, err := Take(dir, "291")
	if err != nil {
		t.Fatalf("the folder is still locked after the process is gone: %v", err)
	}
	c.Release()
}
