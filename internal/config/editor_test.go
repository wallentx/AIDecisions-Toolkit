package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEditorRefusesStaleOrConcurrentSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.yml")
	first, err := OpenEditor(path)
	if err != nil {
		t.Fatal(err)
	}
	second, err := OpenEditor(path)
	if err != nil {
		t.Fatal(err)
	}
	opts, err := first.Defaults("nvidia")
	if err != nil {
		t.Fatal(err)
	}
	opts.Model = "nvidia/nemotron-3.5-decision-8b"
	if err := os.WriteFile(path+".lock", []byte("busy"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := first.Save(opts, false); err == nil {
		t.Fatal("accepted concurrent save")
	}
	if data, err := os.ReadFile(path + ".lock"); err != nil || string(data) != "busy" {
		t.Fatal("changed another writer's lock")
	}
	if err := os.Remove(path + ".lock"); err != nil {
		t.Fatal(err)
	}
	if err := first.Save(opts, false); err != nil {
		t.Fatal(err)
	}
	stale, err := second.Defaults("subq")
	if err != nil {
		t.Fatal(err)
	}
	stale.Model = "subq-snap-1.3"
	if err := second.Save(stale, false); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatal("overwrote concurrent changes")
	}
	if _, err := os.Stat(path + ".lock"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("lock left behind")
	}
	cfg, err := Load(path)
	if err != nil || cfg.Global.Provider != "nvidia" {
		t.Fatalf("other editor's config changed: %q %v", cfg.Global.Provider, err)
	}
}

func TestEditorLegacyFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.yml")
	for _, test := range []struct{ input, provider string }{
		{"global:\nproviders:\n", "gemini"},
		{"providers:\n  nvidia:\n", "nvidia"},
		{"global:\n  api_key_file: private.key\n  api_key_files:\n    openai: second.key\n  endpoint: https://proxy.example/decisions\nproviders:\n  openai:\n    api_key_file: third.key\n", "openai"},
	} {
		if err := os.WriteFile(path, []byte("version: 1\n"+test.input), 0600); err != nil {
			t.Fatal(err)
		}
		editor, err := OpenEditor(path)
		if err != nil {
			t.Fatal(err)
		}
		opts, err := editor.Defaults(test.provider)
		if err != nil {
			t.Fatal(err)
		}
		opts.APIKeyFile = ""
		opts.Model = "test-model"
		if test.provider == "openai" {
			opts.Endpoint = "https://api.openai.com/v1/decisions"
		}
		if err := editor.Save(opts, false); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(path)
		if err != nil {
			t.Fatal(err)
		}
		got, err := cfg.ResolveDecisions("diff", Overrides{})
		if err != nil || got.Provider != test.provider || got.Model != opts.Model || got.APIKeyFile != "" || got.Endpoint != opts.Endpoint {
			t.Fatalf("unexpected settings: %+v %v", got, err)
		}
	}
}

func TestEditorRejectsSharedYAML(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.yml")
	const original = "version: 1\nproviders:\n  gemini: &gemini\n    model: custom\n  openai: *gemini\n"
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	editor, err := OpenEditor(path)
	if err != nil {
		t.Fatal(err)
	}
	opts, err := editor.Defaults("gemini")
	if err != nil {
		t.Fatal(err)
	}
	if err := editor.Save(opts, false); err == nil || !strings.Contains(err.Error(), "anchors") {
		t.Fatalf("unexpected save result: %v", err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != original {
		t.Fatal("modified shared YAML")
	}
}
