package pr

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"aid/internal/github"
)

// CIState summarizes the latest observed check and status results on the PR
// head. FailedNames lists up to five distinct labels from the source records.
type CIState struct {
	Failed      int      `json:"failed"`
	Pending     int      `json:"pending"`
	Unknown     int      `json:"unknown"`
	Passed      int      `json:"passed"`
	FailedNames []string `json:"failed_names"`
}

type ciJob struct {
	scope, app, suite, name string
	status                  bool
}

type ciAttempt struct {
	id     int64
	nodeID string
	at     time.Time
	name   string
	result string
}

func assessCI(s Snapshot) CIState {
	histories := make(map[ciJob][]*ciAttempt)
	add := func(scopes []RepositoryScope, job ciJob, attempt *ciAttempt) {
		if len(scopes) == 0 {
			scopes = []RepositoryScope{{}}
		}
		for _, scope := range scopes {
			job.scope = scopeKey(scope)
			histories[job] = append(histories[job], attempt)
		}
	}
	for _, run := range s.Checks {
		sha := cmp.Or(run.HeadSHA, run.CheckSuite.HeadSHA)
		if head := s.PullRequest.Head.SHA; head != "" && sha != "" && !strings.EqualFold(sha, head) {
			continue
		}
		app, ok := localRecordKey(run.App.ID, run.App.NodeID)
		if !ok {
			app = "app:" + strings.ToLower(cmp.Or(run.App.Slug, run.App.Name))
		}
		suite, ok := localRecordKey(run.CheckSuite.ID, run.CheckSuite.NodeID)
		if !ok && run.DetailsURL != "" {
			// An Actions run keeps its ID across attempts. Without a suite
			// or a run ID, identical job names in one app are ambiguous.
			if ref, err := github.ParseWorkflowRun(run.DetailsURL, "", 0, 0, s.Reference.Host); err == nil {
				suite = "run:" + strconv.FormatInt(ref.RunID, 10)
			}
		}
		attempt := &ciAttempt{id: run.ID, nodeID: run.NodeID, name: run.Name, result: checkResult(run)}
		if at := cmp.Or(run.StartedAt, run.CompletedAt); at != nil {
			attempt.at = *at
		}
		add(run.ObservedIn, ciJob{app: app, suite: suite, name: run.Name}, attempt)
	}
	for _, status := range s.Statuses {
		job := ciJob{status: true, name: strings.ToLower(status.Context)}
		add(status.ObservedIn, job, &ciAttempt{
			id: status.ID, nodeID: status.NodeID, at: cmp.Or(status.CreatedAt, status.UpdatedAt),
			name: status.Context, result: strings.ToLower(status.State),
		})
	}

	// Collection merges copies of a node into one record. It can remain
	// the latest in both repositories, or be superseded in just one.
	seen := make(map[*ciAttempt]bool)
	state := CIState{FailedNames: []string{}}
	var failed []string
	for _, history := range histories {
		latest := latestCI(history)
		if seen[latest] {
			continue
		}
		seen[latest] = true
		switch latest.result {
		case "failure", "error":
			state.Failed++
			if latest.name != "" {
				failed = append(failed, latest.name)
			}
		case "pending":
			state.Pending++
		case "success":
			state.Passed++
		default:
			state.Unknown++
		}
	}
	slices.Sort(failed)
	for _, name := range failed {
		label, _ := findingExcerpt(name, 120)
		if !slices.Contains(state.FailedNames, label) {
			state.FailedNames = append(state.FailedNames, label)
			if len(state.FailedNames) == 5 {
				break
			}
		}
	}
	return state
}

func latestCI(history []*ciAttempt) *ciAttempt {
	// Queued reruns can lack both timestamps. Using IDs for that entire
	// history keeps the ordering consistent across mixtures of dated and
	// undated records. Node IDs only break ties without a numeric ID.
	undated := slices.ContainsFunc(history, func(a *ciAttempt) bool { return a.at.IsZero() })
	return slices.MaxFunc(history, func(a, b *ciAttempt) int {
		if !undated {
			if order := a.at.Compare(b.at); order != 0 {
				return order
			}
		}
		return cmp.Or(cmp.Compare(a.id, b.id), strings.Compare(a.nodeID, b.nodeID))
	})
}

func checkResult(run CheckRun) string {
	switch strings.ToLower(run.Status) {
	case "requested", "queued", "pending", "in_progress", "waiting", "expected":
		return "pending"
	case "completed", "":
		switch strings.ToLower(run.Conclusion) {
		case "success", "skipped", "neutral":
			return "success"
		case "failure", "error", "timed_out", "startup_failure":
			return "failure"
		}
	}
	return "unknown"
}
