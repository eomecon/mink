package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// TestEveryLeafCommandAcceptsJSONFlag walks the command tree and proves --json
// is accepted everywhere: an agent that learned the flag on one command must
// not fall into an unknown-flag error on the next. --help keeps the check to
// flag parsing, so no command runs.
func TestEveryLeafCommandAcceptsJSONFlag(t *testing.T) {
	app := New(&bytes.Buffer{}, &bytes.Buffer{}, t.TempDir())
	root := app.root()

	var leaves [][]string
	var walk func(*cobra.Command, []string)
	walk = func(cmd *cobra.Command, path []string) {
		path = append(path, cmd.Name())
		if !cmd.HasSubCommands() {
			leaves = append(leaves, append([]string{}, path...))
			return
		}
		for _, child := range cmd.Commands() {
			walk(child, path)
		}
	}
	for _, child := range root.Commands() {
		walk(child, nil)
	}
	if len(leaves) == 0 {
		t.Fatal("command tree has no leaf commands")
	}

	for _, path := range leaves {
		t.Run(strings.Join(path, " "), func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			trial := New(&stdout, &stderr, t.TempDir())
			args := append(append([]string{}, path...), "--json", "--help")
			if code := trial.Run(args); code != 0 {
				t.Fatalf("%v --json --help exit = %d\nstdout:\n%s\nstderr:\n%s",
					path, code, stdout.String(), stderr.String())
			}
			for name, out := range map[string]string{"stdout": stdout.String(), "stderr": stderr.String()} {
				if strings.Contains(out, "unknown flag") {
					t.Errorf("%s reports an unknown flag for --json:\n%s", name, out)
				}
			}
		})
	}
}

// TestJSONFlagIsNoOp proves the accepted flag does not change the envelope.
func TestJSONFlagIsNoOp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	app := New(&stdout, &stderr, t.TempDir())
	if code := app.Run([]string{"datasource", "list", "--json"}); code != 0 {
		t.Fatalf("exit = %d\n%s", code, stdout.String())
	}
	if !strings.Contains(stdout.String(), `"success": true`) || !strings.Contains(stdout.String(), `"count": 0`) {
		t.Errorf("envelope = %s", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q, want empty", stderr.String())
	}
}
