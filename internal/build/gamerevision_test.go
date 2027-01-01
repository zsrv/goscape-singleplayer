package build

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/io/protocol/revision"
)

// The constant is written by hand on each branch, so hold it to what the branch
// is made of: the server that is linked in and the content that is packed.
func TestGameRevisionIsTheBranchs(t *testing.T) {
	number, _, _ := strings.Cut(GameRevision, ".")
	if got := strconv.Itoa(revision.Expected); got != number {
		t.Errorf("GameRevision is %s, but the server in go.mod speaks revision %s", GameRevision, got)
	}

	lock, err := os.ReadFile("../../content.lock")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^branch\s*=\s*(\S+)$`).FindSubmatch(lock)
	if m == nil {
		t.Fatal("content.lock names no branch")
	}
	if got := string(m[1]); got != GameRevision {
		t.Errorf("GameRevision is %s, but content.lock names Content's branch %s", GameRevision, got)
	}
}
