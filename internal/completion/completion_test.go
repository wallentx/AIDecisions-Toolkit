package completion

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"aid/internal/catalog"
	"aid/internal/decisions"
	"aid/internal/installer"
	"aid/internal/update"
	"aid/tools/ci"
	"aid/tools/diff"
	"aid/tools/discover"
	"aid/tools/pr"
	"aid/tools/pr-delta"
	"aid/tools/review-queue"
	"aid/tools/runtime"
)

// The generated Bash function runs this test binary as the local launcher.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "__complete" {
		os.Exit(Complete(os.Args[2:], os.Stdout))
	}
	os.Exit(m.Run())
}

func TestBash(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil || os.PathSeparator != '/' {
		t.Skip("this test requires Bash on Unix")
	}
	dir := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(self, filepath.Join(dir, "AID")); err != nil {
		t.Fatal(err)
	}
	var script strings.Builder
	if code := Run([]string{"bash"}, &script, io.Discard); code != 0 {
		t.Fatalf("script generation exited with %d", code)
	}
	script.WriteString(`
set -eu
COMP_WORDS=(AID.diff --provider = openrouter --model nvidia/nemotron-3.5-decision-8b : fr)
COMP_CWORD=7
_aid
[[ ${COMPREPLY[*]} == free ]]
COMP_WORDS=(AID.diff --context '$(>unexpected)' --output = js)
COMP_CWORD=5
_aid
[[ ! -e unexpected && ${COMPREPLY[*]} == json ]]
: >'data file[1]'
COMP_WORDS=(AID.runtime --file 'data\ f')
COMP_CWORD=2
_aid
[[ ${COMPREPLY[*]} == 'data file[1]' ]]
`)
	cmd := exec.Command(bash, "--noprofile", "--norc", "-c", script.String())
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + dir, "HOME=" + dir}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Bash completion: %v\n%s", err, out)
	}
}

func TestScripts(t *testing.T) {
	tools, err := catalog.All()
	if err != nil {
		t.Fatal(err)
	}
	for _, shell := range shells {
		var out, errs strings.Builder
		if code := Run([]string{shell}, &out, &errs); code != 0 || errs.Len() != 0 {
			t.Fatalf("%s: exit %d, %s", shell, code, errs.String())
		}
		script := out.String()
		if strings.ContainsAny(script, "\x1b\r") || strings.Contains(script, "@COMMANDS@") || !strings.Contains(script, "AID __complete") {
			t.Errorf("%s generated a malformed script", shell)
		}
		for _, tool := range tools {
			if commands[tool.Command] == "" || !strings.Contains(script, tool.Command) {
				t.Errorf("%s lacks completion for %s", shell, tool.Command)
			}
		}
	}
	for _, args := range [][]string{nil, {"../aid.bash"}, {"unknown"}, {"bash", "extra"}} {
		var out, errs strings.Builder
		if code := Run(args, &out, &errs); code != 2 || out.Len() != 0 || !strings.Contains(errs.String(), "Usage:") {
			t.Errorf("unexpected usage response to %q", args)
		}
	}
}

func TestFlagCoverage(t *testing.T) {
	type cli func([]string, io.Reader, io.Writer, io.Writer) int
	for command, run := range map[string]cli{
		"AID.ci": ci.Run, "AID.pr": pr.Run, "AID.diff": diff.Run, "AID.discover": discover.Run,
		"AID.pr-delta": prdelta.Run, "AID.review-queue": reviewqueue.Run, "AID.runtime": runtime.Run,
	} {
		var out strings.Builder
		if run([]string{"--help"}, nil, &out, &out) != 0 {
			t.Fatalf("%s --help failed", command)
		}
		checkFlags(t, command, out.String(), commands[command])
	}
	var initHelp, updateHelp strings.Builder
	installer.Run([]string{"--help"}, nil, &initHelp, &initHelp)
	update.Run([]string{"--help"}, &updateHelp, &updateHelp)
	// The launcher consumes --config itself for the installer.
	checkFlags(t, "--init", initHelp.String()+"  --config string\n", actionFlags("--init"))
	checkFlags(t, "--update", updateHelp.String(), actionFlags("--update"))
}

func checkFlags(t *testing.T, command, usage, spec string) {
	t.Helper()
	want := strings.Fields(help)
	for line := range strings.SplitSeq(usage, "\n") {
		if strings.HasPrefix(line, "  --") {
			name, _, takesValue := strings.Cut(strings.TrimSpace(line), " ")
			if takesValue {
				name += "="
			}
			want = append(want, name)
		}
	}
	got := strings.Fields(spec)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("%s flags differ from help\n got %q\nwant %q", command, got, want)
	}
}

func TestComplete(t *testing.T) {
	t.Setenv("AID_CONFIG", "missing.yml")
	for _, test := range []struct {
		line string
		want string
	}{
		{"AID --in", "--init"},
		{"AID completion p", "powershell"},
		{"AID --completion z", "zsh"},
		{"AID --config=other.yml -l --j", "--json"},
		{"AID --config other.yml --update --in", "--install-dir"},
		{"AID -v --prov", ""},
		{"AID -c --conf", "--config"},
		{"AID -i --provider co", "codex copilot"},
		{"AID --init --provider=cu", "--provider=cursor"},
		{"AID --init --provider=codex,cl", "--provider=codex,claude"},
		{"AID --init --provider=$(anything),cl", ""},
		{"AID --mcp --config ", ":file"},
		{"AID.discover --provider ", "codex claude"},
		{"AID.discover --input - --provider a", "antigravity all"},
		{"AID.pr --provider ", strings.Join(decisions.ProviderIDs(), " ")},
		{"AID.pr --provider=gemini --assess --model ", strings.Join(decisions.ModelPresets(decisions.ProviderGemini), " ")},
		{"AID.diff --provider litellm --model ", ""},
		{"AID.diff --context --provider --output=", "--output=auto --output=json --output=text --output=table"},
		{"AID.diff --output t", "text table"},
		{"AID.diff --provider openrouter --model=nvidia/nemotron-3.5-decision-8b:f", "--model=nvidia/nemotron-3.5-decision-8b:free"},
		{"AID.pr.exe https://example.org/x/y/pull/1 --fi", "--findings"},
		{"AID.ci --run ", ""},
		{"AID.review-queue --workspace=./", ":dir"},
		{"AID.runtime ./lib", ":file"},
		{"AID.runtime -- --x", ":file"},
		{"AID.diff -- --pr", ""},
		{"AID.pr --out", ""},
		{"AID.diff --provider=$(anything) --model ", ""},
		{"unknown --", ""},
	} {
		var out strings.Builder
		code := Complete(strings.Split(test.line, " "), &out)
		if got := strings.Join(strings.Fields(out.String()), " "); code != 0 || got != test.want {
			t.Errorf("%q: exit %d, got %q, want %q", test.line, code, got, test.want)
		}
	}
}
