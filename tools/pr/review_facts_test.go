package pr

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"aid/internal/github"
)

func reviewRequestPR() restPullRequest {
	pr := testMetadata()
	pr.RequestedReviewers = []restActor{}
	pr.RequestedTeams = []restTeam{}
	return pr
}

func reviewFactsResponse(viewer, permission, decision string, nodes ...*graphQLReviewThread) reviewThreadsData {
	return reviewThreadsData{
		Viewer: Actor{Login: viewer},
		Repository: &graphQLReviewRepository{
			ViewerPermission: permission,
			PullRequest: &graphQLReviewPull{
				ReviewDecision: json.RawMessage(decision),
				ReviewThreads: &graphQLReviewThreadsConnection{
					TotalCount: intPointer(len(nodes)), Nodes: nodes,
					PageInfo: graphQLPageInfo{HasNextPage: boolPointer(false)},
				},
			},
		},
	}
}

func fakeReviewFacts(pr restPullRequest, response reviewThreadsData) *fakeAPI {
	return &fakeAPI{
		metadata: []restPullRequest{pr},
		graphHook: func(_ string, _ map[string]any, out any) (bool, error) {
			return true, copyJSON(out, response)
		},
	}
}

func TestCollectReviewFactsOptIn(t *testing.T) {
	for _, tc := range []struct {
		name, host      string
		assess, reasons bool
	}{
		{"raw", "github.com", false, false},
		{"cloud", "github.com", true, true},
		{"enterprise", "ghe.example", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pr := reviewRequestPR()
			pr.RequestedReviewers = []restActor{{Login: "z"}, {Login: "alice"}}
			pr.RequestedTeams = []restTeam{{Slug: "platform"}}
			ref := testReference()
			ref.Host = tc.host
			fake := &fakeAPI{metadata: []restPullRequest{pr}}
			fake.graphHook = func(query string, _ map[string]any, out any) (bool, error) {
				for _, field := range []string{"viewer { login }", "viewerPermission", "reviewDecision", "viewerCanResolve"} {
					if strings.Contains(query, field) != tc.assess {
						t.Errorf("unexpected %s selection in %s", field, query)
					}
				}
				if strings.Contains(query, "resolutionReason") != tc.reasons {
					t.Errorf("unexpected resolutionReason selection in %s", query)
				}
				thread := &graphQLReviewThread{
					ID: "thread", IsResolved: true, ViewerCanResolve: boolPointer(false),
					Comments: &graphQLCommentsConnection{TotalCount: intPointer(0), PageInfo: graphQLPageInfo{HasNextPage: boolPointer(false)}},
				}
				if tc.reasons || !tc.assess {
					thread.ResolutionReason = "ADDRESSED"
				}
				return true, copyJSON(out, reviewFactsResponse("OCTOCAT", "WRITE", "null", thread))
			}
			got := Collect(context.Background(), fake, ref, Options{Assess: tc.assess})
			if !got.Complete || len(got.ReviewThreads) != 1 || got.Sources[SourceReviewThreads].Requests != 1 {
				t.Fatalf("unexpected sources: %+v", got.Sources)
			}
			if _, ok := got.Sources[SourceAuthorPermission]; ok {
				t.Fatal("unnecessary author permission request")
			}
			if !tc.assess {
				body, err := json.Marshal(got)
				if err != nil {
					t.Fatal(err)
				}
				for _, key := range []string{"requested_reviewers", "requested_teams", "review_requests_known", "review_decision", "author_permission", "resolution_reason", "viewer_can_resolve", "assessment"} {
					if strings.Contains(string(body), key) {
						t.Errorf("raw snapshot contains %q", key)
					}
				}
				return
			}
			m := got.PullRequest
			if !m.ReviewRequestsKnown || !slices.Equal(m.RequestedReviewers, []string{"alice", "z"}) ||
				!slices.Equal(m.RequestedTeams, []string{"platform"}) || !m.ReviewDecisionKnown || m.ReviewDecision != "" || m.AuthorPermission != "WRITE" {
				t.Errorf("unexpected metadata: %+v", m)
			}
			thread := got.ReviewThreads[0]
			if thread.ViewerCanResolve == nil || *thread.ViewerCanResolve || tc.reasons && thread.ResolutionReason != "ADDRESSED" {
				t.Errorf("unexpected thread: %+v", thread)
			}
		})
	}
}

func TestCollectAuthorPermission(t *testing.T) {
	const endpoint = "repos/acme/widget/collaborators/octocat/permission"
	for _, tc := range []struct {
		name, body, want, code string
	}{
		{"write", `{"permission":"write","user":{"login":"Octocat","id":9}}`, "WRITE", ""},
		{"read", `{"permission":"read","role_name":"read"}`, "READ", ""},
		{"ambiguous read", `{"permission":"read"}`, "", "permission_unknown"},
		{"triage", `{"permission":"read","role_name":"triage"}`, "TRIAGE", ""},
		{"moderate", `{"permission":"read","role_name":"moderate"}`, "MODERATE", ""},
		{"maintain", `{"permission":"write","role_name":"maintain"}`, "MAINTAIN", ""},
		{"none", `{"permission":"none"}`, "NONE", ""},
		{"custom", `{"permission":"read","role_name":"custom"}`, "", "permission_unknown"},
		{"different user", `{"permission":"write","user":{"login":"observer"}}`, "", "invalid_response"},
		{"reused login", `{"permission":"write","user":{"login":"octocat","id":8}}`, "", "invalid_response"},
		{"invalid", `{"permission":"unknown"}`, "", "invalid_response"},
		{"forbidden", "", "", "permission_denied"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := fakeReviewFacts(reviewRequestPR(), reviewFactsResponse("observer", "ADMIN", "null"))
			fake.restHook = func(path string, out any) (bool, error) {
				if path != endpoint {
					return false, nil
				}
				if tc.body == "" {
					return true, &github.Error{Kind: github.KindPermissionDenied}
				}
				return true, json.Unmarshal([]byte(tc.body), out)
			}
			got := Collect(context.Background(), fake, testReference(), Options{Assess: true})
			source := got.Sources[SourceAuthorPermission]
			if source.Requests != 1 || source.CapturedAt == "" || source.Complete != (tc.code == "") || got.Complete != source.Complete ||
				got.PullRequest.AuthorPermission != tc.want || !got.Sources[SourceFreshness].Complete || fake.pullReads != 2 {
				t.Fatalf("permission = %q, complete = %v, sources = %+v", got.PullRequest.AuthorPermission, got.Complete, got.Sources)
			}
			if tc.code == "" && source.Items != 1 || tc.code != "" && (source.Error == nil || source.Error.Code != tc.code || source.Items != 0) {
				t.Fatalf("permission source = %+v, want code %q", source, tc.code)
			}
			if endpoints := fake.endpoints; endpoints[len(endpoints)-2] != endpoint || endpoints[len(endpoints)-1] != "repos/acme/widget/pulls/7" {
				t.Fatalf("permission request was not pinned to the base before the final read: %v", endpoints)
			}
		})
	}
}

func TestCollectSkipsPermissionLookup(t *testing.T) {
	for _, tc := range []struct {
		name                         string
		edit                         func(*restPullRequest)
		viewer, permission, decision string
		code                         string
	}{
		{"author", nil, "octocat", "READ", "null", ""},
		{"reviewer", func(m *restPullRequest) { m.RequestedReviewers = []restActor{{Login: "alice"}} }, "other", "ADMIN", "null", ""},
		{"team", func(m *restPullRequest) { m.RequestedTeams = []restTeam{{Slug: "team"}} }, "other", "ADMIN", "null", ""},
		{"approved", nil, "other", "ADMIN", `"APPROVED"`, ""},
		{"changes", nil, "other", "ADMIN", `"CHANGES_REQUESTED"`, ""},
		{"draft", func(m *restPullRequest) { m.Draft = true }, "other", "ADMIN", "null", ""},
		{"closed", func(m *restPullRequest) { m.State = "closed" }, "other", "ADMIN", "null", ""},
		{"missing viewer", nil, "", "ADMIN", "null", "permission_unknown"},
		{"missing permission", nil, "octocat", "", "null", "permission_unknown"},
		{"invalid login", func(m *restPullRequest) { m.User.Login = "../somebody" }, "other", "ADMIN", "null", "permission_unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pr := reviewRequestPR()
			if tc.edit != nil {
				tc.edit(&pr)
			}
			fake := fakeReviewFacts(pr, reviewFactsResponse(tc.viewer, tc.permission, tc.decision))
			got := Collect(context.Background(), fake, testReference(), Options{Assess: true})
			source, ok := got.Sources[SourceAuthorPermission]
			if ok != (tc.code != "") || source.Requests != 0 || tc.code != "" && (source.Error == nil || source.Error.Code != tc.code) {
				t.Errorf("permission source = %+v", source)
			}
			if got.Complete != (tc.code == "") || tc.viewer != "octocat" && got.PullRequest.AuthorPermission != "" {
				t.Errorf("permission = %q, complete = %v", got.PullRequest.AuthorPermission, got.Complete)
			}
		})
	}
}

func TestCollectMissingReviewFacts(t *testing.T) {
	for _, tc := range []struct {
		name                string
		edit                func(*restPullRequest)
		decision, key, code string
	}{
		{"reviewers missing", func(m *restPullRequest) { m.RequestedReviewers = nil }, "null", SourcePullRequest, "invalid_response"},
		{"teams missing", func(m *restPullRequest) { m.RequestedTeams = nil }, "null", SourcePullRequest, "invalid_response"},
		{"invalid team", func(m *restPullRequest) { m.RequestedTeams = []restTeam{{}} }, "null", SourcePullRequest, "invalid_response"},
		{"too many", func(m *restPullRequest) { m.RequestedTeams = []restTeam{{Slug: "a"}, {Slug: "b"}} }, "null", SourcePullRequest, "item_limit"},
		{"decision missing", nil, "", SourceReviewThreads, "invalid_response"},
		{"decision invalid", nil, `"UNKNOWN"`, SourceReviewThreads, "invalid_response"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pr := reviewRequestPR()
			if tc.edit != nil {
				tc.edit(&pr)
			}
			fake := fakeReviewFacts(pr, reviewFactsResponse("observer", "ADMIN", tc.decision))
			got := Collect(context.Background(), fake, testReference(), Options{Assess: true, MaxItems: 1})
			source := got.Sources[tc.key]
			if got.Complete || source.Error == nil || source.Error.Code != tc.code ||
				got.PullRequest.ReviewRequestsKnown != (tc.key != SourcePullRequest) || got.PullRequest.ReviewDecisionKnown != (tc.key != SourceReviewThreads) {
				t.Errorf("metadata = %+v, source = %+v", got.PullRequest, source)
			}
			if _, ok := got.Sources[SourceAuthorPermission]; ok {
				t.Fatal("permission lookup despite missing review facts")
			}
		})
	}
}

func TestCollectPermissionReservesFinalRead(t *testing.T) {
	fake := fakeReviewFacts(reviewRequestPR(), reviewFactsResponse("other", "READ", `"REVIEW_REQUIRED"`))
	// Two PR reads, two repositories each for checks and statuses, and
	// one page each for review threads, issue comments and reviews.
	got := Collect(context.Background(), fake, testReference(), Options{Assess: true, MaxRequests: 9})
	source := got.Sources[SourceAuthorPermission]
	if got.Complete || source.Requests != 0 || source.Error == nil || source.Error.Code != "request_limit" ||
		!got.Sources[SourceFreshness].Complete || fake.pullReads != 2 {
		t.Fatalf("unexpected sources: %+v", got.Sources)
	}
}

func TestCollectReviewFactsDrift(t *testing.T) {
	start := reviewRequestPR()
	start.RequestedReviewers = []restActor{{Login: "bob"}, {Login: "alice"}}
	end := start
	end.RequestedReviewers = []restActor{{Login: "alice"}, {Login: "bob"}}
	end.RequestedTeams = []restTeam{{Slug: "platform"}}
	end.Mergeable = boolPointer(false)
	end.MergeableState = "dirty"
	fake := fakeReviewFacts(start, reviewFactsResponse("observer", "ADMIN", "null"))
	fake.metadata = append(fake.metadata, end)
	got := Collect(context.Background(), fake, testReference(), Options{Assess: true})
	source := got.Sources[SourceFreshness]
	if got.Complete || source.Error == nil || source.Error.Code != "snapshot_changed" ||
		!slices.Equal(got.Freshness.ChangedFields, []string{"requested_teams", "mergeable", "mergeable_state"}) {
		t.Fatalf("unexpected freshness: %+v, %+v", got.Freshness, source)
	}
}

func TestFindingsIgnoreBackgroundMergeabilityUpdates(t *testing.T) {
	start := reviewRequestPR()
	start.Mergeable, start.MergeableState = nil, "unknown"
	end := start
	end.Mergeable, end.MergeableState = boolPointer(true), "clean"
	thread := &graphQLReviewThread{ID: "open", Comments: &graphQLCommentsConnection{
		TotalCount: intPointer(1), Nodes: []*graphQLComment{testGraphQLComment(1)},
		PageInfo: graphQLPageInfo{HasNextPage: boolPointer(false)},
	}}
	for _, opts := range []Options{{FindingsOnly: true}, {HasFindings: true}, {Assess: true}} {
		api := fakeReviewFacts(start, reviewFactsResponse("octocat", "WRITE", `"APPROVED"`, thread))
		api.metadata = append(api.metadata, end)
		got := Collect(t.Context(), api, testReference(), opts)
		if opts.Assess {
			if got.Complete || !slices.Equal(got.Freshness.ChangedFields, []string{"mergeable", "mergeable_state"}) {
				t.Errorf("assessment lost mergeability drift: %+v", got.Freshness)
			}
		} else if !got.Complete || !hasOpenReview(got) {
			t.Errorf("review check failed on mergeability alone: %+v", got.Freshness)
		}
	}
}

func TestCollectReviewDecisionChangesBetweenPages(t *testing.T) {
	fake := &fakeAPI{metadata: []restPullRequest{reviewRequestPR()}}
	fake.graphHook = func(_ string, variables map[string]any, out any) (bool, error) {
		response := reviewFactsResponse("octocat", "WRITE", `"APPROVED"`)
		if variableString(variables["cursor"]) == "" {
			response.Repository.PullRequest.ReviewDecision = json.RawMessage("null")
			response.Repository.PullRequest.ReviewThreads.PageInfo = graphQLPageInfo{HasNextPage: boolPointer(true), EndCursor: stringPointer("next")}
		}
		return true, copyJSON(out, response)
	}
	got := Collect(context.Background(), fake, testReference(), Options{Assess: true})
	source := got.Sources[SourceReviewThreads]
	if got.Complete || source.Error == nil || source.Error.Code != "inconsistent_response" || source.Requests != 2 ||
		got.PullRequest.ReviewDecisionKnown || got.PullRequest.ReviewDecision != "" || got.PullRequest.AuthorPermission != "" {
		t.Fatalf("unexpected metadata: %+v, %+v", got.PullRequest, source)
	}
}
