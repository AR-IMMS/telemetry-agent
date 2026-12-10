package dependency

import (
	"context"
	"io"
	"reflect"
	"testing"

	"github.com/spf13/cobra"
)

func TestNewCommandForwardsLegacyPathAndExitCode(t *testing.T) {
	var gotArgs []string
	var gotContext context.Context
	var gotStdout, gotStderr io.Writer
	gotExitCode := 0
	root := &cobra.Command{Use: "agentctl", SilenceErrors: true, SilenceUsage: true}
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	root.AddCommand(NewCommand(func(ctx context.Context, args []string, stdout, stderr io.Writer) int {
		gotContext = ctx
		gotArgs = append([]string(nil), args...)
		gotStdout, gotStderr = stdout, stderr
		return 7
	}, func(code int) { gotExitCode = code }))

	ctx := context.WithValue(context.Background(), struct{}{}, "retained")
	root.SetArgs([]string{"dependency", "status", "--state-path", "custom.db"})
	if err := root.ExecuteContext(ctx); err != nil {
		t.Fatalf("ExecuteContext() error = %v", err)
	}

	if want := []string{"dependency", "status", "--state-path", "custom.db"}; !reflect.DeepEqual(gotArgs, want) {
		t.Fatalf("dispatch args = %#v, want %#v", gotArgs, want)
	}
	if gotContext != ctx {
		t.Fatal("dispatch did not receive the command context")
	}
	if gotStdout != root.OutOrStdout() || gotStderr != root.ErrOrStderr() {
		t.Fatal("dispatch did not receive the configured output streams")
	}
	if gotExitCode != 7 {
		t.Fatalf("exit code = %d, want 7", gotExitCode)
	}
}

func TestNewCommandRegistersOnlyImplementedSubcommands(t *testing.T) {
	group := NewCommand(
		func(context.Context, []string, io.Writer, io.Writer) int { return 0 },
		func(int) {},
	)

	var names []string
	for _, sub := range group.Commands() {
		if sub.Name() == "configure" {
			t.Fatal("unexpected unimplemented subcommand \"configure\" registered")
		}
		names = append(names, sub.Name())
	}

	want := []string{"disable", "install", "list", "pending", "status", "uninstall"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("registered subcommands = %v, want %v", names, want)
	}
}
