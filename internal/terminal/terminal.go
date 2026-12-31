// Package terminal styles human-readable CLI output. JSON encoders write
// directly to their destination without using Style.
package terminal

import (
	"io"
	"os"
	"strings"
	"unicode"

	"golang.org/x/term"
)

// Style holds the color preference for one output stream. Its zero value
// produces plain text.
type Style struct {
	enabled bool
}

// For checks the destination independently for stdout and stderr.
func For(w io.Writer) Style {
	file, ok := w.(*os.File)
	return Style{enabled: ok && file != nil && os.Getenv("NO_COLOR") == "" &&
		!strings.EqualFold(os.Getenv("TERM"), "dumb") && term.IsTerminal(int(file.Fd()))}
}

func (s Style) Enabled() bool { return s.enabled }

// Safe removes terminal controls and bidirectional formatting from a field.
func Safe(text string) string {
	return strings.Map(safeRune, text)
}

func safeRune(r rune) rune {
	if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
		return -1
	}
	return r
}

func (s Style) paint(code, text string) string {
	text = Safe(text)
	if !s.enabled || text == "" {
		return text
	}
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

func (s Style) Title(text string) string   { return s.paint("1;35", text) }
func (s Style) Flag(text string) string    { return s.paint("36", text) }
func (s Style) Muted(text string) string   { return s.paint("2", text) }
func (s Style) Success(text string) string { return s.paint("32", text) }
func (s Style) Warning(text string) string { return s.paint("33", text) }
func (s Style) Error(text string) string   { return s.paint("1;31", text) }
func (s Style) Accent(text string) string  { return s.paint("1", text) }

// Status preserves the original spelling and any column padding.
func (s Style) Status(text string) string {
	switch strings.ToLower(strings.TrimSpace(text)) {
	case "true", "yes", "ok", "success", "passed", "complete", "supported", "observed", "present", "available", "approved":
		return s.Success(text)
	case "error", "failed", "failure", "fatal", "timed_out", "malformed", "unreadable", "dependency_failed", "startup_failure":
		return s.Error(text)
	case "false", "no", "warning", "warn", "pending", "queued", "in_progress", "cancelled", "incomplete",
		"partial", "truncated", "unsupported", "unavailable", "unknown", "missing", "mismatch", "changed",
		"changes_requested", "action_required":
		return s.Warning(text)
	case "skipped", "neutral", "unchanged", "moved_only", "moved only", "unchecked", "not_declared", "empty":
		return s.Muted(text)
	default:
		return Safe(text)
	}
}
