package pr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"aid/internal/config"
	"aid/internal/github"
)

func configForCLI(t *testing.T, toolSettings string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yml")
	content := "version: 1\nglobal:\n  timeout_seconds: 10\n  output: json\ntools:\n  pr:\n    hostname: github.com\n" + toolSettings
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func noAPI(t *testing.T) func(github.Client) API {
	t.Helper()
	return func(github.Client) API {
		t.Error("unexpected API construction")
		return nil
	}
}

func TestPRLimits(t *testing.T) {
	fresh := filepath.Join(t.TempDir(), "fresh.yml")
	if err := config.EnsureDefault(fresh); err != nil {
		t.Fatal(err)
	}
	custom := configForCLI(t, "    max_output_bytes: 131072\n    text_limit: 4000\n")
	for _, tc := range []struct {
		name, path, maxBytes, textLimit string
		flags                           []string
	}{
		{"built in", configForCLI(t, ""), "1048576", "8000", nil},
		{"generated config", fresh, "1048576", "8000", nil},
		{"existing config", custom, "131072", "4000", nil},
		{"explicit flags", custom, "2097152", "0", []string{"--max-output-bytes", "2097152", "--text-limit", "0"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, errs bytes.Buffer
			args := append([]string{"https://github.com/owner/repo/pull/42", "--dry-run", "--config", tc.path}, tc.flags...)
			if code := run(args, &out, &errs, noAPI(t)); code != 0 {
				t.Fatalf("dry run exit %d: %s", code, &errs)
			}
			limits := readRendered(t, out.Bytes())["limits"].(map[string]any)
			if limits["max_output_bytes"] != json.Number(tc.maxBytes) || limits["text_limit"] != json.Number(tc.textLimit) {
				t.Fatalf("unexpected limits: %v", limits)
			}
		})
	}
}

func TestCLIDryRunUsesConfigAndOverridesWithoutAPI(t *testing.T) {
	configPath := configForCLI(t, "    max_output_bytes: 65536\n    page_size: 40\n    timeout_seconds: 50\n")
	var out, errs bytes.Buffer
	code := run([]string{"https://github.com/owner/repo/pull/42", "--dry-run", "--config", configPath, "--page-size", "20"}, &out, &errs, noAPI(t))
	if code != 0 {
		t.Fatalf("dry-run exit = %d, stderr = %s", code, &errs)
	}
	result := readRendered(t, out.Bytes())
	if _, ok := result["assessment"]; ok {
		t.Errorf("unexpected assessment in ordinary dry-run: %s", &out)
	}
	limits := result["limits"].(map[string]any)
	if limits["max_output_bytes"].(json.Number).String() != "65536" || limits["page_size"].(json.Number).String() != "20" || result["timeout_seconds"].(json.Number).String() != "50" {
		t.Errorf("resolved dry-run = %#v, want configured output/timeout and overridden page size", result)
	}
}

func TestCLIAssessDryRunWithoutCredentialsOrAPI(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("GEMINI_API_KEY", "")
	configPath := configForCLI(t, "    provider: openai\n    model: configured\n    api_key_file: missing-key\n")
	for _, tc := range []struct {
		name, provider, model, input string
		requests                     json.Number
		flags                        []string
	}{
		{"configured", "openai", "configured", "reviews, comments, and replies", "1", nil},
		{"overrides", "gemini", "selected", "reviews, comments, and replies", "1", []string{"--provider", "gemini", "--model", "selected"}},
		{"no text", "openai", "configured", "disables model requests", "0", []string{"--text-limit", "0"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, errs bytes.Buffer
			args := append([]string{"https://github.com/owner/repo/pull/42", "--config", configPath, "--dry-run", "--assess"}, tc.flags...)
			if code := run(args, &out, &errs, noAPI(t)); code != 0 || errs.Len() != 0 || strings.Contains(out.String(), "missing-key") {
				t.Fatalf("dry-run exit = %d, stdout = %s, stderr = %s", code, &out, &errs)
			}
			result := readRendered(t, out.Bytes())
			preview, _ := result["assessment"].(map[string]any)
			input, _ := preview["input"].(string)
			if result["read_only"] != true || preview["provider"] != tc.provider || preview["model"] != tc.model ||
				preview["max_model_requests"] != tc.requests || preview["optional_github_lookup"] != "author_permission" || !strings.Contains(input, tc.input) {
				t.Errorf("unexpected assessment preview: %s", &out)
			}
		})
	}
}

func TestCLIAssessSelectionBeforeAPI(t *testing.T) {
	configPath := configForCLI(t, "")
	for _, tc := range []struct {
		flags []string
		want  string
	}{
		{[]string{"--assess"}, "AID -c"},
		{[]string{"--assess", "--dry-run", "--provider", "openai"}, "AID -c"},
		{[]string{"--assess", "--model", "only"}, "AID -c"},
		{[]string{"--provider", "openai"}, "require --assess"},
		{[]string{"--model", "override"}, "require --assess"},
		{[]string{"--assess", "--provider", "unknown"}, "unknown provider"},
		{[]string{"--assess", "--provider="}, "provider must be nonempty"},
		{[]string{"--assess", "--model="}, "model must be nonempty"},
	} {
		t.Run(strings.Join(tc.flags, " "), func(t *testing.T) {
			var out, errs bytes.Buffer
			args := append([]string{"--config", configPath, "--repo", "owner/repo", "--pr", "42"}, tc.flags...)
			if code := run(args, &out, &errs, noAPI(t)); code != 2 || out.Len() != 0 || !strings.Contains(errs.String(), tc.want) {
				t.Errorf("exit = %d, stdout = %s, stderr = %s, want usage error containing %q", code, &out, &errs, tc.want)
			}
		})
	}
}

func TestCLIVersionDoesNotLoadConfiguration(t *testing.T) {
	t.Setenv("AID_CONFIG", filepath.Join(t.TempDir(), "missing.yml"))
	var out, errs bytes.Buffer
	if code := run([]string{"--version", "--json"}, &out, &errs, noAPI(t)); code != 0 {
		t.Fatalf("version exit = %d, stderr = %s", code, &errs)
	}
	result := readRendered(t, out.Bytes())
	if result["command"] != "AID.pr" || result["tool_version"] != "0.4.0" {
		t.Errorf("version = %#v", result)
	}
}

func TestCLIVerboseAssessment(t *testing.T) {
	opts := assessmentModel(t, func(f feedback) string {
		if f.Clipped || !strings.HasSuffix(f.Body, "end of review") {
			t.Error("the model did not receive the entire review")
		}
		return "fix_now"
	})
	path := configForCLI(t, "    provider: gemini\n    model: gemini-decision-2\n    endpoint: "+opts.Endpoint+"\n")
	api := fakeReviewFacts(reviewRequestPR(), reviewFactsResponse("", "", `"APPROVED"`))
	api.restHook = func(endpoint string, out any) (bool, error) {
		if !strings.Contains(endpoint, "/reviews?") {
			return false, nil
		}
		return true, copyJSON(out, []restReview{{
			ID: 1, NodeID: "review", User: restActor{Login: "reviewer"}, State: "APPROVED",
			Body:    "Check the timeout.\n\x1b[2J" + strings.Repeat("a", 3000) + "end of review",
			HTMLURL: "https://github.com/acme/widget/pull/7#pullrequestreview-1",
		}})
	}
	var out, errs bytes.Buffer
	args := []string{"https://github.com/acme/widget/pull/7", "--config", path, "--assess", "--verbose"}
	if code := run(args, &out, &errs, func(github.Client) API { return api }); code != 0 {
		t.Fatalf("exit %d: %s\n%s", code, &errs, &out)
	}
	for _, want := range []string{"verify and fix (1)", "fix now", "Check the timeout.", "#pullrequestreview-1"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in %s", want, &out)
		}
	}
	if strings.Contains(out.String(), "\x1b") || strings.Contains(out.String(), "end of review") {
		t.Fatal("verbose output exposed a terminal control sequence or the full review")
	}
}

func TestCLIRejectsInvalidRequestsBeforeAPI(t *testing.T) {
	configPath := configForCLI(t, "")
	for _, args := range [][]string{
		{"--repo", "owner/repo", "--pr", "0"},
		{"https://elsewhere.example/owner/repo/pull/1"},
		{"--repo", "owner/repo", "--pr", "1", "--timeout", "NaN"},
		{"--repo", "owner/repo", "--pr", "1", "--max-output-bytes", "32"},
		{"--repo", "owner/repo", "--pr", "1", "--json", "--text"},
		{"--repo", "owner/repo", "--pr", "1", "--verbose"},
		{"--repo", "owner/repo", "--pr", "1", "--assess", "--verbose", "--json"},
		{"--repo", "owner/repo", "--pr", "1", "--assess", "--verbose", "--has-findings"},
		{"--repo", "owner/repo", "--pr", "1", "--page-size", "101"},
		{"--repo", "owner/repo", "--pr", "1", "--max-requests", "1"},
		{"https://github.com/owner/repo/pull/1", "--gh"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var out, errs bytes.Buffer
			combined := append([]string{"--config", configPath}, args...)
			if code := run(combined, &out, &errs, noAPI(t)); code != 2 || out.Len() != 0 {
				t.Errorf("invalid request exit = %d, stdout = %s, stderr = %s", code, &out, &errs)
			}
		})
	}
}

type cliAPI struct {
	metadataCalls int
	drift         bool
	failure       bool
}

func (api *cliAPI) REST(_ context.Context, endpoint string, out any) error {
	if api.failure {
		return &github.Error{Kind: github.KindPermissionDenied, Message: "GitHub denied the request"}
	}
	response := "[]"
	switch {
	case strings.HasSuffix(endpoint, "/pulls/42"):
		api.metadataCalls++
		head := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		if api.drift && api.metadataCalls > 1 {
			head = "cccccccccccccccccccccccccccccccccccccccc"
		}
		response = `{"id":1,"number":42,"html_url":"https://github.com/owner/repo/pull/42","title":"Example","body":"short","state":"open","draft":false,"merged":false,
			"mergeable":true,"user":{"login":"author"},"requested_reviewers":[{"login":"reviewer"}],"requested_teams":[],
			"updated_at":"2026-10-13T00:00:00Z","changed_files":0,"head":{"sha":"` + head + `","ref":"topic","repo":{"id":1,"full_name":"owner/repo"}},"base":{"sha":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","ref":"main","repo":{"id":1,"full_name":"owner/repo"}}}`
	case strings.Contains(endpoint, "/check-runs"):
		response = `{"total_count":0,"check_runs":[]}`
	}
	return json.Unmarshal([]byte(response), out)
}

func (api *cliAPI) GraphQL(_ context.Context, _ string, _ map[string]any, out any) error {
	return json.Unmarshal([]byte(`{"repository":{"pullRequest":{"reviewDecision":"REVIEW_REQUIRED","reviewThreads":{"totalCount":0,"nodes":[],"pageInfo":{"hasNextPage":false,"endCursor":null}}}}}`), out)
}

func TestCLIAssessmentIsOptInWithConfiguredProvider(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	configPath := configForCLI(t, "    provider: openai\n    model: configured\n    api_key_file: missing-key\n")
	args := []string{"--repo", "owner/repo", "--pr", "42", "--config", configPath}
	for _, assess := range []bool{false, true} {
		if assess {
			args = append(args, "--assess")
		}
		var out, errs bytes.Buffer
		if code := run(args, &out, &errs, func(github.Client) API { return &cliAPI{} }); code != 0 || errs.Len() != 0 {
			t.Fatalf("assess = %t, exit = %d, stderr = %s, stdout = %s", assess, code, &errs, &out)
		}
		var result Snapshot
		if err := json.Unmarshal(out.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if (result.Assessment != nil) != assess || result.PullRequest.ReviewRequestsKnown != assess {
			t.Fatalf("unexpected evidence for assess = %t: %s", assess, &out)
		}
		if a := result.Assessment; a != nil && (a.ModelRequests != 0 || len(a.WaitingOn) != 1 || a.WaitingOn[0] != "reviewer") {
			t.Errorf("unexpected reviewer assessment: %+v", a)
		}
	}
}

func TestCLICompleteAndChangedEvidenceExitCodes(t *testing.T) {
	configPath := configForCLI(t, "")
	for _, test := range []struct {
		name string
		api  cliAPI
		want int
	}{{name: "complete", want: 0}, {name: "changed", api: cliAPI{drift: true}, want: 3}, {name: "unavailable", api: cliAPI{failure: true}, want: 3}} {
		t.Run(test.name, func(t *testing.T) {
			var out, errs bytes.Buffer
			code := run([]string{"--repo", "owner/repo", "--pr", "42", "--config", configPath}, &out, &errs, func(github.Client) API { return &test.api })
			if code != test.want {
				t.Fatalf("run(%s) exit = %d, want %d; stderr %s; stdout %s", test.name, code, test.want, &errs, &out)
			}
			result := readRendered(t, out.Bytes())
			if _, ok := result["assessment"]; ok {
				t.Errorf("unexpected assessment without --assess: %s", &out)
			}
			if result["complete"] != (test.want == 0) {
				t.Errorf("complete = %v, want %v", result["complete"], test.want == 0)
			}
		})
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("closed output") }

func TestCLIOutputFailureIsFatal(t *testing.T) {
	var errs bytes.Buffer
	if code := run([]string{"--version"}, brokenWriter{}, &errs, noAPI(t)); code != 1 {
		t.Errorf("output failure exit = %d, want 1", code)
	}
}
