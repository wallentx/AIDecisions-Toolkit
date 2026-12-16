package pr

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"aid/internal/config"
	"aid/internal/decisions"
	"aid/internal/evidence"
)

const sourceAssessment = "assessment"

// Assessment records who can act next. Several parties can have work at once.
// GitHub state remains authoritative even when a model declines to classify text.
type Assessment struct {
	ReviewDecision     string       `json:"review_decision,omitempty"`
	RequestedReviewers []string     `json:"requested_reviewers,omitempty"`
	RequestedTeams     []string     `json:"requested_teams,omitempty"`
	HeadSHA            string       `json:"head_sha"`
	State              string       `json:"state"`
	WaitingOn          []string     `json:"waiting_on"`
	Actions            []NextAction `json:"actions"`
	CI                 CIState      `json:"ci"`
	OpenThreads        int          `json:"open_threads"`
	NeedsReply         int          `json:"needs_reply"`
	Items              []ReviewItem `json:"items"`
	Provider           string       `json:"provider"`
	Model              string       `json:"model"`
	ModelRequests      int          `json:"model_requests"`
	ItemsOmitted       int          `json:"items_omitted"`
	Complete           bool         `json:"complete"`
}

type NextAction struct {
	Owner  string `json:"owner"`
	Action string `json:"action"`
	Count  int    `json:"count"`
}

type ReviewItem struct {
	ViewerCanResolve          *bool    `json:"viewer_can_resolve,omitempty"`
	Source                    string   `json:"source"`
	ID                        string   `json:"id"`
	URL                       string   `json:"url,omitempty"`
	Author                    string   `json:"author,omitempty"`
	Excerpt                   string   `json:"excerpt,omitempty"`
	Untrusted                 bool     `json:"untrusted"`
	Bot                       *string  `json:"bot,omitempty"`
	ReviewState               string   `json:"review_state,omitempty"`
	Commit                    string   `json:"commit,omitempty"`
	Outdated                  bool     `json:"outdated,omitempty"`
	Classification            string   `json:"classification"`
	Probability               *float64 `json:"probability,omitempty"`
	Owner                     string   `json:"owner,omitempty"`
	Action                    string   `json:"action,omitempty"`
	NeedsReply                bool     `json:"needs_reply,omitempty"`
	OpenedByAuthor            bool     `json:"opened_by_author,omitempty"`
	NeedsResolution           bool     `json:"needs_resolution,omitempty"`
	ReplyStateUnknown         bool     `json:"reply_state_unknown,omitempty"`
	SuggestedResolutionReason string   `json:"suggested_resolution_reason,omitempty"`
	Clipped                   bool     `json:"clipped,omitempty"`
}

func (a *Assessment) add(owner, action string, n int) {
	if n <= 0 {
		return
	}
	if !slices.Contains(a.WaitingOn, owner) {
		a.WaitingOn = append(a.WaitingOn, owner)
	}
	for i := range a.Actions {
		entry := &a.Actions[i]
		if entry.Owner == owner && entry.Action == action {
			entry.Count += n
			return
		}
	}
	a.Actions = append(a.Actions, NextAction{Owner: owner, Action: action, Count: n})
}

// The collector orders REST reviews by submission time. A later COMMENTED
// review does not withdraw a change request or an approval.
func currentOpinions(s Snapshot) (approved, changes bool) {
	seen := make(map[string]bool)
	for _, review := range slices.Backward(s.Reviews) {
		if review.State != "APPROVED" && review.State != "CHANGES_REQUESTED" && review.State != "DISMISSED" {
			continue
		}
		login := strings.ToLower(review.Author.Login)
		if login == "" || seen[login] || sameActor(review.Author, s.PullRequest.Author) {
			continue
		}
		seen[login] = true
		kind, _ := authorKind(review.Author)
		if review.State == "CHANGES_REQUESTED" {
			changes = true
		}
		if review.State == "APPROVED" && kind == "human" && review.CommitID == s.PullRequest.Head.SHA {
			approved = true
		}
	}
	return approved, changes
}

func needsReviewRequest(s Snapshot) bool {
	pr := s.PullRequest
	if pr.State != "open" || pr.Draft || pr.Merged || !pr.ReviewRequestsKnown || !pr.ReviewDecisionKnown ||
		len(pr.RequestedReviewers)+len(pr.RequestedTeams) != 0 || !s.Sources[SourceReviews].Complete {
		return false
	}
	switch pr.ReviewDecision {
	case "REVIEW_REQUIRED":
		return true
	case "APPROVED", "CHANGES_REQUESTED":
		return false
	case "":
		approved, changes := currentOpinions(s)
		return !approved && !changes
	}
	return false
}

func (a *Assessment) githubActions(s Snapshot) {
	pr := s.PullRequest
	if pr.Draft {
		a.add("author", "mark_ready_for_review", 1)
	}
	if pr.MergeableState == "dirty" || (pr.Mergeable != nil && !*pr.Mergeable) {
		a.add("author", "resolve_conflicts", 1)
	} else if pr.MergeableState == "behind" {
		a.add("author", "update_branch", 1)
	} else if pr.Mergeable == nil && (pr.MergeableState == "" || pr.MergeableState == "unknown") {
		a.add("unknown", "check_mergeability", 1)
	}
	a.add("author", "investigate_failed_ci", a.CI.Failed)
	a.add("ci", "finish_checks", a.CI.Pending)
	a.add("unknown", "inspect_check_status", a.CI.Unknown)
	requested := len(pr.RequestedReviewers) + len(pr.RequestedTeams)
	a.add("reviewer", "submit_review", requested)
	_, changes := currentOpinions(s)
	if pr.ReviewDecision == "CHANGES_REQUESTED" || (pr.ReviewDecision == "" && changes) {
		a.add("author", "address_requested_changes", 1)
	}
	if needsReviewRequest(s) {
		switch pr.AuthorPermission {
		case "WRITE", "MAINTAIN", "ADMIN", "TRIAGE", "MODERATE":
			a.add("author", "request_review", 1)
		case "READ", "NONE":
			a.add("maintainer", "request_review", 1)
		default:
			a.add("unknown", "verify_review_request_permission", 1)
		}
	}
	if pr.MergeableState == "blocked" && len(a.Actions) == 0 {
		a.add("unknown", "inspect_merge_requirements", 1)
	}
}

func (item ReviewItem) responder() string {
	if item.OpenedByAuthor {
		return "reviewer"
	}
	return "author"
}

func (a *Assessment) reviewAction(item *ReviewItem) {
	owner, action := "author", ""
	switch item.Classification {
	case "fix_now":
		action = "verify_and_fix"
	case "follow_up":
		action = "track_follow_up"
	case "question":
		owner, action = item.responder(), "respond"
	case "reviewer_next":
		owner, action = "reviewer", "verify_reply"
		if item.Source == "issue_comment" && item.OpenedByAuthor {
			action = "respond"
		}
	case "uncertain", "unassessed":
		owner, action = "unknown", "inspect_feedback"
	}
	if item.NeedsResolution {
		// An assessment never closes a conversation. Even an approval or an
		// apparently complete fix still needs a reply and explicit resolution.
		if item.ReplyStateUnknown {
			owner, action = "unknown", "check_thread_replies"
		} else if item.NeedsReply {
			owner = item.responder()
			if item.OpenedByAuthor || action == "" || action == "verify_reply" || action == "inspect_feedback" {
				action = "respond"
			}
		} else if action == "" {
			action = "verify_then_resolve"
			if item.Bot != nil && *item.Bot == "copilot" && !item.Clipped {
				switch item.Classification {
				case "addressed":
					item.SuggestedResolutionReason = "ADDRESSED"
				case "declined":
					item.SuggestedResolutionReason = "WONT_FIX"
				case "invalid":
					item.SuggestedResolutionReason = "INVALID"
				}
			}
		}
	}
	if action != "" {
		item.Owner, item.Action = owner, action
		a.add(owner, action, 1)
	}
}

func assessPR(ctx context.Context, s *Snapshot, opts config.Options, textLimit int) {
	a := &Assessment{HeadSHA: s.PullRequest.Head.SHA, WaitingOn: []string{}, Actions: []NextAction{}, Items: []ReviewItem{},
		Provider: opts.Provider, Model: opts.Model, Complete: true}
	s.Assessment = a
	source := evidence.Source{}
	defer func() {
		source.CapturedAt = time.Now().UTC().Format(time.RFC3339Nano)
		source.Requests = a.ModelRequests
		source.Items = len(a.Items)
		source.Complete = a.Complete
		s.Sources[sourceAssessment] = source
		s.Complete = s.Complete && a.Complete
	}()
	incomplete := func(reason string) {
		a.Complete = false
		if !slices.Contains(source.Limitations, reason) {
			source.Limitations = append(source.Limitations, reason)
		}
	}
	pr := s.PullRequest
	if !s.Sources[SourceFreshness].Complete || pr.Head.SHA == "" {
		incomplete("unstable_or_missing_pr")
		a.State = "unknown"
		a.add("unknown", "refresh_pull_request", 1)
		return
	}
	a.CI = assessCI(*s)
	a.ReviewDecision = pr.ReviewDecision
	a.RequestedReviewers = pr.RequestedReviewers
	a.RequestedTeams = pr.RequestedTeams
	if pr.Merged || pr.State == "closed" {
		a.State = "closed"
		if pr.Merged {
			a.State = "merged"
		}
		return
	}
	for _, key := range []string{SourcePullRequest, SourceReviews, SourceReviewThreads, SourceIssueComments, SourceChecks, SourceStatuses} {
		if !s.Sources[key].Complete {
			incomplete("incomplete_source:" + key)
		}
	}
	if permission, ok := s.Sources[SourceAuthorPermission]; ok && !permission.Complete {
		incomplete("incomplete_source:" + SourceAuthorPermission)
	}
	if !pr.ReviewDecisionKnown || !pr.ReviewRequestsKnown || pr.Author.Login == "" {
		incomplete("missing_review_metadata")
	}
	a.githubActions(*s)
	batch := collectFeedback(*s, a, textLimit)
	if a.ItemsOmitted > 0 {
		incomplete("item_limit")
	}
	if batch.inputCapped {
		incomplete("model_input_limit")
	}
	if len(batch.questions) > 0 {
		err := a.classify(ctx, opts, batch)
		if err != nil {
			incomplete("classification_failed")
			code := "model_unavailable"
			var apiErr *decisions.APIError
			if errors.As(err, &apiErr) {
				code = string(apiErr.Kind)
			}
			source.Error = &evidence.Error{Code: code, Message: "Review text could not be assessed. Check the Decisions configuration and provider."}
		}
	}
	for i := range a.Items {
		item := &a.Items[i]
		if item.Clipped {
			incomplete("feedback_clipped")
		}
		if item.ReplyStateUnknown {
			incomplete("reply_state_incomplete")
		}
		if item.Classification == "unassessed" || item.Classification == "uncertain" {
			incomplete("unclassified_feedback")
		}
		a.reviewAction(item)
	}
	if slices.Contains(a.WaitingOn, "unknown") {
		incomplete("unknown_owner")
	}
	if !a.Complete && !slices.Contains(a.WaitingOn, "unknown") {
		a.add("unknown", "check_incomplete_evidence", 1)
	}
	a.State = "waiting"
	if len(a.WaitingOn) == 0 {
		a.State = "no_pending_action"
	}
}
