package launcher

import (
	"bufio"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"aid/internal/config"
	"aid/internal/decisions"
)

func runMenu(t *testing.T, path, input string) (string, error) {
	t.Helper()
	editor, err := config.OpenEditor(path)
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	menu := configMenu{editor: editor, in: bufio.NewScanner(strings.NewReader(input)), out: &out}
	err = menu.run()
	return out.String(), err
}

func TestMenuCreatesPrivateXDGConfigAndSwitchesProfiles(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("AID_CONFIG", "")
	t.Setenv("GEMINI_API_KEY", "test-key-content")
	path := filepath.Join(dir, "AID", "config.yml")
	out, err := runMenu(t, "", "gemini\n1\nk\n./key file\nt\n45\no\njson\ns\n")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out+string(data), "test-key-content") || !strings.Contains(out, "GEMINI_API_KEY") {
		t.Fatal("the menu must only identify credentials by name")
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("private file permissions: %v %v", info, err)
		}
	}
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	got, err := cfg.ResolveDecisions("diff", config.Overrides{})
	if err != nil || got.Provider != "gemini" || got.Model != "gemini-decision-2" || got.Endpoint != decisions.GeminiEndpoint || got.APIKeyFile != filepath.Join(dir, "AID", "key file") || got.TimeoutSeconds != 45 || got.Output != "json" {
		t.Fatalf("saved settings: %+v %v", got, err)
	}
	if _, err := runMenu(t, "", "nvidia\n1\ns\n"); err != nil {
		t.Fatal(err)
	}
	cfg, err = config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	got, err = cfg.ResolveDecisions("diff", config.Overrides{})
	if err != nil || got.Provider != "nvidia" || got.Model != "nvidia/nemotron-3.5-decision-8b" || got.APIKeyFile != "" || got.Endpoint != decisions.NVIDIAEndpoint {
		t.Fatalf("new provider inherited settings: %+v %v", got, err)
	}
	provider := "gemini"
	got, err = cfg.ResolveDecisions("diff", config.Overrides{Provider: &provider})
	if err != nil || got.Model != "gemini-decision-2" || got.APIKeyFile != filepath.Join(dir, "AID", "key file") {
		t.Fatalf("lost Gemini settings: %+v %v", got, err)
	}
}

func TestMenuPreservesConfigAndToolOverrides(t *testing.T) {
	const original = `version: 1
global:
  provider: openai
  model: original-model
  endpoint: https://original.example/decisions
  api_key_file: old.key
tools:
  diff:
    model: tool-model
    api_key_file: tool.key
    context: "the public API"
  discover:
    provider: codex # history provider
    page_size: 8
  pr:
    endpoint: https://original.example/pr
    api_key_file: pr.key
updates:
  repository: owner/fork
`
	path := filepath.Join(t.TempDir(), "custom.yml")
	t.Setenv("AID_CONFIG", path)
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := runMenu(t, "", "openrouter\ngoogle/gemini-decision-2\ns\n")
	if err != nil || !strings.Contains(out, "overrides") {
		t.Fatalf("override notice: %q %v", out, err)
	}
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	got, err := cfg.ResolveDecisions("diff", config.Overrides{})
	if err != nil || got.Provider != "openai" || got.Model != "tool-model" || got.Endpoint != "https://original.example/decisions" || filepath.Base(got.APIKeyFile) != "tool.key" {
		t.Fatalf("wrong inherited route: %+v %v", got, err)
	}
	if _, err := runMenu(t, "", "\n\nd\ns\n"); err != nil {
		t.Fatal(err)
	}
	cfg, err = config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	got, err = cfg.ResolveDecisions("diff", config.Overrides{})
	if err != nil || got.Provider != "openrouter" || got.Model != "google/gemini-decision-2" || got.Endpoint != decisions.OpenRouterEndpoint || got.APIKeyFile != "" || got.Context != "the public API" {
		t.Fatalf("wrong route: %+v %v", got, err)
	}
	if cfg.Providers["openai"].Model != "original-model" || cfg.Updates.Repository != "owner/fork" {
		t.Fatal("unrelated config lost")
	}
	pr, err := cfg.ResolveDecisions("pr", config.Overrides{})
	if err != nil || pr.Provider != "openai" || pr.Endpoint != "https://original.example/pr" || filepath.Base(pr.APIKeyFile) != "pr.key" {
		t.Fatalf("PR assessment settings were reassigned: %+v %v", pr, err)
	}
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(data, []byte("# history provider")) || !bytes.Contains(data, []byte("page_size: 8")) {
		t.Fatalf("unrelated YAML lost: %v %s", err, data)
	}
}

func TestMenuCancelAndInvalidConfiguration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "other", "settings.yml")
	for _, input := range []string{"q\n", "\n\nq\n", "gemini\n\nq\n", "openrouter\nq\n", "gemini\n1\nq\n", "gemini\n1\n", "litellm\nexample\ns\nq\n"} {
		if _, err := runMenu(t, path, input); !errors.Is(err, errCancelled) {
			t.Fatalf("%q: %v", input, err)
		}
		if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
			t.Fatal("menu wrote on cancel")
		}
	}
	_, err := runMenu(t, path, "bogus\nlitellm\ntest-model\ne\nhttps://user:pass@example.org\ne\nhttp://127.0.0.1:4000\nt\nNaN\nk\ninvalid-secret\ns\n")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := cfg.ResolveDecisions("diff", config.Overrides{})
	if err != nil || got.Provider != "litellm" || got.Model != "test-model" || got.Endpoint != "http://127.0.0.1:4000" || got.TimeoutSeconds != 30 || got.APIKeyFile != "" {
		t.Fatalf("invalid values saved: %+v %v", got, err)
	}
	const invalid = "version: 1\nglobal: [bad"
	if err := os.WriteFile(path, []byte(invalid), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := runMenu(t, path, "gemini\n1\ns\n"); err == nil {
		t.Fatal("accepted invalid YAML")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != invalid {
		t.Fatal("replaced invalid YAML")
	}
}

func TestConfigActionAndPathFlag(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yml")
	t.Setenv("AID_CONFIG", path)
	for _, args := range [][]string{{"-c"}, {"--config"}, {"-c", "--config", path}, {"--config=" + path, "-c"}} {
		var out, errs bytes.Buffer
		if code := Run(args, nil, &out, &errs); code == 0 || !strings.Contains(errs.String(), "requires a terminal") {
			t.Errorf("non-interactive %v: %d %s", args, code, &errs)
		}
	}
	for _, args := range [][]string{{"-c", "--help"}, {"--config", "--help"}, {"--config", path, "--list"}, {"--list", "--config", path}, {"--list", "--config=" + path}} {
		var out, errs bytes.Buffer
		if code := Run(args, nil, &out, &errs); code != 0 || out.Len() == 0 {
			t.Errorf("%v: %d %s", args, code, &errs)
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("noninteractive invocation created file")
	}
}
