package pr

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"aid/internal/github"
)

func TestFindingsShowsApprovalAndOpenThreadsOnSameHead(t *testing.T) {
	pr := reviewRequestPR()
	pr.Body = strings.Repeat("irrelevant description", 10000)
	pr.Labels = []restLabel{{Name: "ready"}, {Name: "stack"}}
	comment := testGraphQLComment(1)
	comment.Author = &Actor{Login: "copilot-pull-request-reviewer", Type: "Bot"}
	comment.Body = "Please handle an empty response."
	thread := &graphQLReviewThread{
		ID: "thread", Path: "client.go", Line: intPointer(42),
		Comments: &graphQLCommentsConnection{
			TotalCount: intPointer(1), Nodes: []*graphQLComment{comment},
			PageInfo: graphQLPageInfo{HasNextPage: boolPointer(false)},
		},
	}
	api := &fakeAPI{metadata: []restPullRequest{pr}}
	api.graphHook = func(query string, _ map[string]any, out any) (bool, error) {
		if !strings.Contains(query, "reviewDecision") || strings.Contains(query, "viewerPermission") {
			t.Fatal("incorrect findings query")
		}
		return true, copyJSON(out, reviewFactsResponse("", "", "\"APPROVED\"", thread))
	}
	submitted := comment.CreatedAt.Add(6 * time.Minute)
	api.restHook = func(endpoint string, out any) (bool, error) {
		if !strings.Contains(endpoint, "/reviews?") {
			return false, nil
		}
		return true, copyJSON(out, []restReview{{ID: 7, User: restActor{Login: "reviewer", Type: "User"}, State: "APPROVED", SubmittedAt: &submitted, CommitID: pr.Head.SHA}})
	}
	var out, errs bytes.Buffer
	args := []string{"--config", configForCLI(t, ""), "--repo", "acme/widget", "--pr", "7", "--findings", "--json"}
	if code := run(args, &out, &errs, func(github.Client) API { return api }); code != 0 {
		t.Fatalf("exit %d: %s\n%s", code, &errs, &out)
	}
	if len(api.endpoints) != 3 || api.pullReads != 2 {
		t.Errorf("unexpected GitHub requests: %v", api.endpoints)
	}
	doc := readRendered(t, out.Bytes())
	if doc["scope"] != "findings" || doc["assessment"] != nil || doc["review_threads"] != nil || doc["files"] != nil || bytes.Contains(out.Bytes(), []byte("irrelevant description")) {
		t.Fatal("wrong scope or duplicate evidence")
	}
	var snapshot Snapshot
	if err := json.Unmarshal(out.Bytes(), &snapshot); err != nil {
		t.Fatal(err)
	}
	if snapshot.OpenFindings.Counts.Unresolved != 1 || snapshot.OpenFindings.Counts.Bot != 1 || snapshot.OpenFindings.Counts.UnthreadedBodies != 0 || !snapshot.Complete {
		t.Fatalf("incorrect counts: %+v", snapshot.OpenFindings)
	}
	var display bytes.Buffer
	if err := writeText(&display, out.Bytes(), false); err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"1 unresolved", "APPROVED with unresolved conversations", "reviewer", "client.go:42", "copilot", comment.URL, comment.CreatedAt.Format(time.RFC3339)[11:19], submitted.Format(time.RFC3339)[11:19], "Labels (hints)"} {
		if !strings.Contains(display.String(), part) {
			t.Errorf("missing %q in %s", part, &display)
		}
	}
}

func TestFindingsKeepsReviewBodyAfterThreadResolution(t *testing.T) {
	s := findingFixture()
	s.Scope = "findings"
	s.ReviewThreads = s.ReviewThreads[:1]
	s.ReviewThreads[0].Resolved = true
	s.Reviews = s.Reviews[:1]
	review := &s.Reviews[0]
	review.Author = Actor{Login: "reviewer", Type: "User"}
	review.State = "APPROVED"
	review.Body = "LGTM. Please document the timeout."
	review.URL = "https://github.com/acme/example/pull/7#pullrequestreview-1"
	data, complete, err := render(s, 128<<10, 4000)
	if err != nil || !complete {
		t.Fatalf("render: %v %v", complete, err)
	}
	doc := readRendered(t, data)["open_findings"].(map[string]any)
	bodies, _ := doc["matched_review_bodies"].([]any)
	if len(bodies) != 1 || len(doc["unthreaded_review_bodies"].([]any)) != 0 || len(doc["unresolved_threads"].([]any)) != 0 {
		t.Fatalf("mixed review evidence: %v", doc)
	}
	body := bodies[0].(map[string]any)
	if body["excerpt"] != review.Body || body["thread_match"] != "matched" || body["untrusted"] != true {
		t.Fatalf("missing matched review: %v", body)
	}
	var out bytes.Buffer
	if err := writeText(&out, data, false); err != nil || !strings.Contains(out.String(), review.Body) || !strings.Contains(out.String(), review.URL) {
		t.Fatalf("text: %v %s", err, &out)
	}
	data, complete, err = render(s, 128<<10, 4)
	if err != nil || complete || !bytes.Contains(data, []byte(`"excerpt":"LGTM"`)) || bytes.Contains(data, []byte(review.Body)) {
		t.Fatalf("matched body missed text limit: %v %v", complete, err)
	}
}

func TestPRLabelsAreHints(t *testing.T) {
	pr := testMetadata()
	pr.Labels = []restLabel{{Name: "unresolved-conversations"}, {Name: "merge-conflict"}}
	end := pr
	end.Labels = []restLabel{{Name: "merge-conflict"}, {Name: "unresolved-conversations"}}
	s := Collect(context.Background(), &fakeAPI{metadata: []restPullRequest{pr, end}}, testReference(), Options{})
	if !s.Complete || !slices.Equal(s.PullRequest.Labels, []string{"merge-conflict", "unresolved-conversations"}) {
		t.Fatalf("unexpected labels or drift: %+v", s.Freshness)
	}
	got, _ := deriveOpenFindings(s, 4000, 128<<10)
	if got.Counts.Unresolved != 0 {
		t.Fatal("labels invented findings")
	}
	s.PullRequest.ReviewDecisionKnown = true
	s.PullRequest.ReviewDecision = "APPROVED"
	s.PullRequest.ReviewRequestsKnown = true
	var a Assessment
	a.githubActions(s)
	if len(a.Actions) != 0 {
		t.Fatalf("labels invented an action: %+v", a.Actions)
	}
	end.Labels = nil
	s = Collect(context.Background(), &fakeAPI{metadata: []restPullRequest{pr, end}}, testReference(), Options{})
	if s.Complete || !slices.Contains(s.Freshness.ChangedFields, "labels") {
		t.Fatal("missing label drift")
	}
}

func TestFindingsCapsAndSanitizesUntrustedText(t *testing.T) {
	s := findingFixture()
	s.Scope = "findings"
	s.PullRequest.Labels = []string{"stack\x1b[2J\nspoof"}
	s.ReviewThreads[0].Path = "bad\nname.go\x1b[2J"
	s.ReviewThreads[0].Comments[0].URL = "https://example.org/\nforged\x1b"
	for i := 0; i < 400; i++ {
		s.PullRequest.Labels = append(s.PullRequest.Labels, strings.Repeat("x", 45))
	}
	data, complete, err := render(s, 8192, 0)
	if err != nil || complete || len(data) > 8192 {
		t.Fatalf("caps: %d bytes %v %v", len(data), complete, err)
	}
	doc := readRendered(t, data)
	output := doc["output"].(map[string]any)
	omitted := output["omitted_items"].(map[string]any)
	f := doc["open_findings"].(map[string]any)
	if output["truncated_bodies"].(json.Number).String() != "7" || omitted["pull_request.labels"] == nil || len(f["unresolved_threads"].([]any)) != 3 || f["complete"] != false {
		t.Fatalf("bad output limits: %+v", output)
	}
	var out bytes.Buffer
	if err := writeText(&out, data, false); err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(out.String(), "\x1b") || strings.Contains(out.String(), "\nforged") || strings.Contains(out.String(), "\nspoof") {
		t.Fatal("terminal injection")
	}
}
