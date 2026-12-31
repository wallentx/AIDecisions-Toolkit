package terminal

import (
	"flag"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"golang.org/x/term"
)

func TestFor(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("NO_COLOR", "")
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	if For(w).Enabled() || For(&strings.Builder{}).Enabled() {
		t.Fatal("a redirected stream enabled color")
	}
	if For(os.Stdout).Enabled() != term.IsTerminal(int(os.Stdout.Fd())) {
		t.Fatal("color did not match the output terminal")
	}
	t.Setenv("NO_COLOR", "1")
	if For(os.Stdout).Enabled() {
		t.Fatal("NO_COLOR enabled color")
	}
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "dumb")
	if For(os.Stdout).Enabled() {
		t.Fatal("TERM=dumb enabled color")
	}
}

func TestHelp(t *testing.T) {
	const usage = "AID - tools\n\nUsage: AID.ci [options]\n  -h, --help   Show read-only options\n"
	var plain strings.Builder
	Help(&plain, usage)
	if plain.String() != usage {
		t.Fatalf("redirected help = %q", plain.String())
	}
	s := Style{enabled: true}
	colored := s.help(usage)
	for _, token := range []string{s.Title("AID - tools"), s.Title("Usage:"), s.Accent("AID.ci"), s.Flag("-h"), s.Flag("--help"), "read-only"} {
		if !strings.Contains(colored, token) {
			t.Errorf("missing %q in %q", token, colored)
		}
	}
	if regexp.MustCompile(`\x1b\[[0-9;]+m`).ReplaceAllString(colored, "") != usage {
		t.Fatalf("colors changed help text: %q", colored)
	}
}

func TestPrintDefaults(t *testing.T) {
	var out strings.Builder
	f := flag.NewFlagSet("test", flag.ContinueOnError)
	f.SetOutput(&out)
	f.Bool("check", false, "check only")
	f.String("repo", "0", "select `owner/repo`")
	f.Duration("timeout", time.Second, "request deadline\n(1..30 seconds)")
	f.Int("count", 3, "count (1..5)")
	if err := f.Set("count", "4"); err != nil {
		t.Fatal(err)
	}
	PrintDefaults(f)
	const want = `
Options:
  --check
      check only
  --count int
      count (1..5) (default 3)
  --repo owner/repo
      select owner/repo (default "0")
  --timeout duration
      request deadline
      (1..30 seconds) (default 1s)
`
	if out.String() != want {
		t.Fatalf("unexpected defaults: %q", out.String())
	}
}

func TestStatusAndControls(t *testing.T) {
	s := Style{enabled: true}
	if s.Status(" TRUE ") != s.Success(" TRUE ") || s.Status("false") != s.Warning("false") ||
		s.Status("failure") != s.Error("failure") || s.Status("skipped") != s.Muted("skipped") {
		t.Fatal("status formatting changed the text or selected the wrong style")
	}
	const unsafe = "\x1b]2;title\a\r\n\u009b\u202etext"
	if Safe(unsafe) != "]2;titletext" || s.Status(unsafe) != Safe(unsafe) || s.Flag(unsafe) != s.Flag(Safe(unsafe)) {
		t.Fatal("a field retained terminal controls")
	}
}
