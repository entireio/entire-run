package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/entireio/entire-run/internal/entirecli"
)

func TestRunLauncherLaunchesSelectedAgent(t *testing.T) {
	restore := stubLauncher(t, []entirecli.AgentSpec{
		{EntireName: "claude-code", Display: "Claude Code", Binary: "claude"},
		{EntireName: "codex", Display: "Codex", Binary: "codex"},
	})
	defer restore()

	var launched entirecli.AgentSpec
	var launchedArgs []string
	launchAgentFn = func(_ context.Context, spec entirecli.AgentSpec, args []string) error {
		launched = spec
		launchedArgs = args
		return nil
	}

	if err := runLauncher(context.Background(), ioDiscard{}, []string{"codex", "--ask-for-approval"}, launcherOptions{}); err != nil {
		t.Fatalf("runLauncher: %v", err)
	}
	if launched.EntireName != "codex" {
		t.Fatalf("launched %q", launched.EntireName)
	}
	if !reflect.DeepEqual(launchedArgs, []string{"--ask-for-approval"}) {
		t.Fatalf("args = %#v", launchedArgs)
	}
}

func TestRunLauncherRejectsDisabledAgent(t *testing.T) {
	restore := stubLauncher(t, []entirecli.AgentSpec{
		{EntireName: "codex", Display: "Codex", Binary: "codex"},
	})
	defer restore()

	err := runLauncher(context.Background(), ioDiscard{}, []string{"gemini"}, launcherOptions{})
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "not enabled") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRunLauncherPassesYoloArgs(t *testing.T) {
	restore := stubLauncher(t, []entirecli.AgentSpec{
		{EntireName: "codex", Display: "Codex", Binary: "codex", YoloArgs: []string{"--dangerously-bypass-approvals-and-sandbox"}},
	})
	defer restore()

	var launchedArgs []string
	launchAgentFn = func(_ context.Context, _ entirecli.AgentSpec, args []string) error {
		launchedArgs = args
		return nil
	}

	if err := runLauncher(context.Background(), ioDiscard{}, []string{"codex", "fix tests"}, launcherOptions{Yolo: true}); err != nil {
		t.Fatalf("runLauncher: %v", err)
	}
	want := []string{"--dangerously-bypass-approvals-and-sandbox", "fix tests"}
	if !reflect.DeepEqual(launchedArgs, want) {
		t.Fatalf("args = %#v, want %#v", launchedArgs, want)
	}
}

func TestRunLauncherWarnsWhenYoloUnsupported(t *testing.T) {
	restore := stubLauncher(t, []entirecli.AgentSpec{
		{EntireName: "pi", Display: "Pi", Binary: "pi", YoloWarning: "warning: Pi does not support --yolo; launching without YOLO mode\n"},
	})
	defer restore()

	var out bytes.Buffer
	var launchedArgs []string
	launchAgentFn = func(_ context.Context, _ entirecli.AgentSpec, args []string) error {
		launchedArgs = args
		return nil
	}

	if err := runLauncher(context.Background(), &out, []string{"pi"}, launcherOptions{Yolo: true}); err != nil {
		t.Fatalf("runLauncher: %v", err)
	}
	if len(launchedArgs) != 0 {
		t.Fatalf("args = %#v, want none", launchedArgs)
	}
	if !strings.Contains(out.String(), "Pi does not support --yolo") {
		t.Fatalf("missing warning: %s", out.String())
	}
}

func TestPickAgentNonInteractiveDefaultsToFirst(t *testing.T) {
	old := stdinIsTerminalFn
	stdinIsTerminalFn = func(*os.File) bool { return false }
	defer func() { stdinIsTerminalFn = old }()

	var out bytes.Buffer
	spec, err := pickAgent(&out, os.Stdin, []entirecli.AgentSpec{
		{EntireName: "codex", Display: "Codex", Binary: "codex"},
		{EntireName: "gemini", Display: "Gemini CLI", Binary: "gemini"},
	})
	if err != nil {
		t.Fatalf("pickAgent: %v", err)
	}
	if spec.EntireName != "codex" {
		t.Fatalf("picked %q", spec.EntireName)
	}
	if !strings.Contains(out.String(), "Non-interactive stdin") {
		t.Fatalf("missing fallback message: %s", out.String())
	}
}

func TestPickAgentSingleAgentPrintsBannerWithoutMenu(t *testing.T) {
	oldSelect := selectAgentFn
	selectAgentFn = func([]entirecli.AgentSpec) (entirecli.AgentSpec, error) {
		t.Fatal("selectAgentFn should not be called for a single agent")
		return entirecli.AgentSpec{}, nil
	}
	defer func() { selectAgentFn = oldSelect }()

	var out bytes.Buffer
	spec, err := pickAgent(&out, os.Stdin, []entirecli.AgentSpec{
		{EntireName: "codex", Display: "Codex", Binary: "codex"},
	})
	if err != nil {
		t.Fatalf("pickAgent: %v", err)
	}
	if spec.EntireName != "codex" {
		t.Fatalf("picked %q", spec.EntireName)
	}
	if out.String() != "=== entire-run ===\n\n" {
		t.Fatalf("output = %q", out.String())
	}
}

// Runs the real discovery and launch against stand-in `entire` and `devin`
// programs, so the agent list, the agent table and the arguments are checked
// together.
func TestRunLaunchesDevin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in programs are shell scripts")
	}
	bin := t.TempDir()
	argsFile := filepath.Join(t.TempDir(), "args")
	writeScript(t, filepath.Join(bin, "entire"), `printf 'Agents:\n    codex\n  ✓ devin (project)\n'`)
	writeScript(t, filepath.Join(bin, "devin"), `for a in "$@"; do printf '[%s]' "$a"; done > "`+argsFile+`"`)
	t.Setenv("PATH", bin)

	tests := []struct {
		name string
		args []string
		want string
	}{
		{"no arguments keeps Devin's own permission mode", []string{"devin"}, ""},
		{"arguments pass through", []string{"devin", "--model", "opus", "--", "fix the tests"}, "[--model][opus][--][fix the tests]"},
		{"yolo", []string{"--yolo", "devin", "--", "fix the tests"}, "[--permission-mode][dangerous][--][fix the tests]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := NewRootCommand(Options{})
			cmd.SetArgs(tt.args)
			if err := cmd.Execute(); err != nil {
				t.Fatalf("Execute: %v", err)
			}
			got, err := os.ReadFile(argsFile)
			if err != nil {
				t.Fatalf("devin was not started: %v", err)
			}
			if string(got) != tt.want {
				t.Fatalf("devin arguments = %s, want %s", got, tt.want)
			}
			if err := os.Remove(argsFile); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func writeScript(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func stubLauncher(t *testing.T, specs []entirecli.AgentSpec) func() {
	t.Helper()
	oldSpecs := configuredSpecsFn
	oldLaunch := launchAgentFn
	oldSelect := selectAgentFn
	configuredSpecsFn = func(context.Context) ([]entirecli.AgentSpec, error) {
		return specs, nil
	}
	launchAgentFn = func(context.Context, entirecli.AgentSpec, []string) error {
		return nil
	}
	selectAgentFn = func(specs []entirecli.AgentSpec) (entirecli.AgentSpec, error) {
		return specs[0], nil
	}
	return func() {
		configuredSpecsFn = oldSpecs
		launchAgentFn = oldLaunch
		selectAgentFn = oldSelect
	}
}

type ioDiscard struct{}

func (ioDiscard) Write(p []byte) (int, error) {
	return len(p), nil
}
