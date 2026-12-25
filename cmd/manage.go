package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"

	"github.com/arc53/DocsGPT-cli/internal/config"
	"github.com/arc53/DocsGPT-cli/internal/display"
	"github.com/arc53/DocsGPT-cli/internal/manage"
	"github.com/arc53/DocsGPT-cli/internal/ui"

	"github.com/mattn/go-isatty"
	"github.com/spf13/cobra"
)

// Exit codes of every command; they mirror `bench`:
// 0 ok, 1 the operation failed, 2 usage / configuration / validation error.
const (
	exitFailure = 1
	exitUsage   = 2
)

// exitError carries a specific process exit code up to Execute.
type exitError struct {
	code int
	err  error
}

func (e *exitError) Error() string { return e.err.Error() }
func (e *exitError) Unwrap() error { return e.err }

// usageErr marks err as a usage/validation problem (exit code 2).
func usageErr(err error) error {
	if err == nil {
		return nil
	}
	return &exitError{code: exitUsage, err: err}
}

func usageErrf(format string, args ...any) error {
	return usageErr(fmt.Errorf(format, args...))
}

// exitCodeFor maps a command error to the process exit code.
func exitCodeFor(err error) int {
	if err == nil {
		return 0
	}
	var ee *exitError
	if errors.As(err, &ee) && ee.code != 0 {
		return ee.code
	}
	var ue *manage.UsageError
	if errors.As(err, &ue) {
		return exitUsage
	}
	// Ended by TERM or HUP: 128 + the signal, as a shell reports it.
	var sig ui.Signal
	if errors.As(err, &sig) {
		if n, ok := sig.Signal.(syscall.Signal); ok {
			return 128 + int(n)
		}
	}
	return exitFailure
}

// usageArgs wraps a positional-args validator so its failures exit with 2.
func usageArgs(v cobra.PositionalArgs) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		return usageErr(v(cmd, args))
	}
}

// userAgent is the User-Agent of account-level requests.
func userAgent() string { return "docsgpt-cli/" + Version }

// newManageClient resolves the base URL (--url > DOCSGPT_URL > config) and the
// personal access token (--token > DOCSGPT_TOKEN > config) into a client of
// the workspace (--workspace > DOCSGPT_WORKSPACE > Personal).
func newManageClient() (*manage.Client, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, usageErrf("load config: %w", err)
	}
	token, _ := cfg.ResolveToken(globalToken)
	if token == "" {
		return nil, usageErrf("no personal access token configured: run 'docsgpt-cli login', set %s, or pass --token", config.EnvToken)
	}
	client := manage.New(cfg.ResolveURL(globalURL), token, userAgent())
	client.Workspace = config.ResolveWorkspace(globalWorkspace)
	return client, nil
}

// writeJSON pretty-prints a raw server document (or any value) to w.
func writeJSON(w io.Writer, v any) error {
	if raw, ok := v.(json.RawMessage); ok {
		var buf bytes.Buffer
		if err := json.Indent(&buf, raw, "", "  "); err == nil {
			buf.WriteByte('\n')
			_, err = w.Write(buf.Bytes())
			return err
		}
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

// confirmDestructive asks before a destructive action. Without a terminal
// (CI) it refuses and asks for --yes, so a pipeline never hangs on a prompt
// and never deletes by accident.
func confirmDestructive(question string) error {
	if !ui.Interactive() {
		return usageErrf("%s refusing without confirmation: pass --yes", question)
	}
	ok, err := ui.Confirm(question, false)
	if err != nil {
		return err
	}
	if !ok {
		return &exitError{code: exitFailure, err: errors.New("aborted")}
	}
	return nil
}

func stdinIsTerminal() bool {
	return isatty.IsTerminal(os.Stdin.Fd()) || isatty.IsCygwinTerminal(os.Stdin.Fd())
}

// textOrDash renders a table cell or a value in a human line: "-" when
// empty, control characters made visible (servers supply most of them).
func textOrDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return display.Safe(s)
}

// anyText renders loosely typed server fields (dates, token counts).
func anyText(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case float64:
		if t == float64(int64(t)) {
			return fmt.Sprintf("%d", int64(t))
		}
		return fmt.Sprintf("%g", t)
	default:
		return fmt.Sprint(t)
	}
}

func warnLine(w io.Writer, msg string) {
	fmt.Fprintln(w, display.Warn("warning:"), msg)
}
