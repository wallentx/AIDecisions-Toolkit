package pr

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"

	"aid/internal/config"
	"aid/internal/terminal"
)

type findingsAnswer struct {
	HasFindings   *bool  `json:"has_findings"`
	Reason        string `json:"reason"`
	HeadSHA       string `json:"head_sha"`
	ModelRequests int    `json:"model_requests"`
}

// A different reviewer's approval does not clear an open conversation or
// withdraw a change request. Only use individual opinions after all pages arrive.
func hasOpenReview(s Snapshot) bool {
	if s.PullRequest.ReviewDecision == "CHANGES_REQUESTED" ||
		slices.ContainsFunc(s.ReviewThreads, func(t ReviewThread) bool { return !t.Resolved }) {
		return true
	}
	if !s.Sources[SourceReviews].Complete {
		return false
	}
	_, changes := currentOpinions(s)
	return changes
}

func checkFindings(ctx context.Context, s Snapshot, opts config.Options, assess bool, textLimit int) findingsAnswer {
	pr := s.PullRequest
	a := Assessment{HeadSHA: pr.Head.SHA}
	answer := func(value *bool, reason string) findingsAnswer {
		return findingsAnswer{HasFindings: value, Reason: reason, HeadSHA: a.HeadSHA, ModelRequests: a.ModelRequests}
	}
	if !s.Sources[SourceFreshness].Complete || a.HeadSHA == "" {
		return answer(nil, "unstable_or_missing_pr")
	}
	if !s.Complete || !pr.ReviewDecisionKnown {
		return answer(nil, "incomplete_evidence")
	}
	if hasOpenReview(s) {
		return answer(new(true), "open_review")
	}
	if !s.Sources[SourceReviews].Complete || !s.Sources[SourceIssueComments].Complete || pr.Author.Login == "" {
		return answer(nil, "incomplete_evidence")
	}

	batch := collectFeedback(s, &a, textLimit)
	if len(a.Items) == 0 {
		return answer(new(false), "no_feedback")
	}
	if pr.Merged || pr.State != "open" || textLimit == 0 {
		return answer(nil, "unassessed_feedback")
	}
	if !assess {
		return answer(nil, "needs_assessment")
	}
	if len(batch.questions) == 0 || a.ItemsOmitted > 0 || batch.inputCapped ||
		slices.ContainsFunc(a.Items, func(item ReviewItem) bool { return item.Clipped }) {
		return answer(nil, "incomplete_feedback")
	}
	if err := a.classify(ctx, opts, batch); err != nil {
		return answer(nil, "model_unavailable")
	}
	uncertain := false
	for _, item := range a.Items {
		switch item.Classification {
		case "fix_now", "follow_up", "question":
			return answer(new(true), item.Classification)
		case "addressed", "declined", "invalid", "informational", "reviewer_next":
		default:
			uncertain = true
		}
	}
	if uncertain {
		return answer(nil, "uncertain_feedback")
	}
	return answer(new(false), "no_outstanding_feedback")
}

func (r findingsAnswer) write(stdout, stderr io.Writer, format string) int {
	var err error
	if format == "json" {
		err = json.NewEncoder(stdout).Encode(r)
	} else {
		style := terminal.For(stdout)
		var text string
		switch {
		case r.HasFindings == nil:
			text = style.Warning("Unknown") + " (check the review manually)"
			switch r.Reason {
			case "needs_assessment":
				text = style.Warning("Unknown") + " (use --assess to check review text)"
			case "unstable_or_missing_pr", "incomplete_evidence":
				text = style.Warning("Unknown") + " (GitHub evidence is incomplete or changed)"
			case "model_unavailable":
				text = style.Warning("Unknown") + " (the model could not assess review text)"
			}
		case *r.HasFindings:
			text = style.Warning("Yes")
		default:
			text = style.Success("No")
		}
		_, err = fmt.Fprintln(stdout, text)
	}
	if err != nil {
		return cliError(stderr, 1, "cannot write findings answer")
	}
	if r.HasFindings == nil {
		return 3
	}
	return 0
}
