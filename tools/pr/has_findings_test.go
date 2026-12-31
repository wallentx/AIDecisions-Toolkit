package pr

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"aid/internal/config"
	"aid/internal/github"
)

func TestHasFindingsCLI(t *testing.T) {
	for _, tc := range []struct {
		name, decision, text string
		open, drift          bool
		requests, exit       int
	}{
		{"approved with open thread", `"APPROVED"`, "Yes", true, false, 3, 0},
		{"changes requested", `"CHANGES_REQUESTED"`, "Yes", false, false, 3, 0},
		{"resolved", "null", "No", false, false, 5, 0},
		{"head changed", `"APPROVED"`, "Unknown", true, true, 3, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pr := reviewRequestPR()
			pr.Labels = []restLabel{{Name: "unresolved-conversations"}}
			end := pr
			if tc.drift {
				end.Head.SHA = "new-head"
			}
			api := &fakeAPI{metadata: []restPullRequest{pr, end}}
			queries := 0
			api.graphHook = func(query string, _ map[string]any, out any) (bool, error) {
				queries++
				if strings.Contains(query, "body") || strings.Contains(query, "viewerPermission") ||
					!strings.Contains(query, "reviewDecision") || !strings.Contains(query, "comments(first: 1)") {
					t.Errorf("unexpected query: %s", query)
				}
				thread := &graphQLReviewThread{ID: "t", IsResolved: !tc.open,
					Comments: &graphQLCommentsConnection{Nodes: []*graphQLComment{{NodeID: "c"}}}}
				return true, copyJSON(out, reviewFactsResponse("", "", tc.decision, thread))
			}
			var out, errs bytes.Buffer
			args := []string{"--repo", "acme/widget", "--pr", "7", "--has-findings", "--text", "--config", configForCLI(t, "")}
			code := run(args, &out, &errs, func(github.Client) API { return api })
			if code != tc.exit || !strings.HasPrefix(out.String(), tc.text) || strings.Count(out.String(), "\n") != 1 {
				t.Fatalf("exit %d, stdout %q, stderr %q", code, &out, &errs)
			}
			if api.pullReads != 2 || queries != 1 || len(api.endpoints)+queries != tc.requests {
				t.Fatalf("unexpected requests: %v and %d queries", api.endpoints, queries)
			}
		})
	}
}

func TestHasFindingsRequiresReviewEvidence(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"ordinary comment", nil, "needs_assessment"},
		{"comments unavailable", []string{"--max-requests", "4"}, "incomplete_evidence"},
		{"body omitted", []string{"--text-limit", "0"}, "unassessed_feedback"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := fakeReviewFacts(reviewRequestPR(), reviewFactsResponse("", "", "null"))
			api.restHook = func(path string, out any) (bool, error) {
				if strings.Contains(path, "/issues/7/comments?") {
					return true, copyJSON(out, []restIssueComment{{ID: 1, Body: "private text"}})
				}
				return false, nil
			}
			var out, errs bytes.Buffer
			args := append([]string{"--repo", "acme/widget", "--pr", "7", "--has-findings", "--json", "--config", configForCLI(t, "")}, tc.args...)
			code := run(args, &out, &errs, func(github.Client) API { return api })
			result := readRendered(t, out.Bytes())
			value, exists := result["has_findings"]
			if code != 3 || !exists || value != nil || result["model_requests"] != json.Number("0") ||
				result["reason"] != tc.want || strings.Contains(out.String(), "private text") {
				t.Fatalf("exit %d, stdout %q, stderr %q", code, &out, &errs)
			}
		})
	}
}

func TestHasFindingsCurrentOpinions(t *testing.T) {
	s := assessmentFixture()
	s.PullRequest.ReviewDecision = "APPROVED"
	reviewer := Actor{Login: "reviewer"}
	s.Reviews = []Review{{Author: reviewer, State: "CHANGES_REQUESTED"}, {Author: Actor{Login: "other"}, State: "APPROVED"}}
	if !hasOpenReview(s) {
		t.Fatal("another person's approval cleared an active request")
	}
	for _, state := range []string{"DISMISSED", "APPROVED"} {
		s.Reviews = append(s.Reviews[:2], Review{Author: reviewer, State: state})
		if hasOpenReview(s) {
			t.Fatalf("request still active after %s", state)
		}
	}
}

func TestHasFindingsAssessment(t *testing.T) {
	for _, tc := range []struct {
		choice string
		want   *bool
	}{
		{"fix_now", new(true)}, {"follow_up", new(true)}, {"question", new(true)},
		{"addressed", new(false)}, {"informational", new(false)}, {"uncertain", nil},
	} {
		t.Run(tc.choice, func(t *testing.T) {
			s := assessmentFixture()
			s.PullRequest.ReviewDecision = "APPROVED"
			s.Reviews = []Review{{State: "APPROVED", Author: Actor{Login: "reviewer"}, Body: "LGTM, one nit"}}
			opts := assessmentModel(t, func(f feedback) string {
				if f.State != "APPROVED" || f.Body != "LGTM, one nit" {
					t.Error("approval missing from assessment")
				}
				return tc.choice
			})
			got := checkFindings(t.Context(), s, opts, true, 4000)
			if got.ModelRequests != 1 || (got.HasFindings == nil) != (tc.want == nil) ||
				tc.want != nil && *got.HasFindings != *tc.want {
				t.Fatalf("wrong result for %s: %+v", tc.choice, got)
			}
		})
	}
}

func TestHasFindingsAvoidsUnnecessaryModelRequests(t *testing.T) {
	s := assessmentFixture()
	s.IssueComments = []Comment{{Body: "Please handle timeouts."}}
	for _, limit := range []int{0, 4} {
		got := checkFindings(t.Context(), s, config.Options{}, true, limit)
		if got.HasFindings != nil || got.ModelRequests != 0 || got.Reason == "model_unavailable" {
			t.Fatalf("omitted or clipped text: %+v", got)
		}
	}
	s.ReviewThreads = []ReviewThread{{ID: "open", Outdated: true}}
	got := checkFindings(t.Context(), s, config.Options{}, true, 4000)
	if got.HasFindings == nil || !*got.HasFindings || got.ModelRequests != 0 {
		t.Fatalf("outdated unresolved thread: %+v", got)
	}
}
