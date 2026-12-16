package pr

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestAssessCILatestHead(t *testing.T) {
	first, last := time.Unix(1, 0), time.Unix(2, 0)
	s := Snapshot{
		PullRequest: Metadata{Head: Branch{SHA: "current"}},
		Checks: []CheckRun{
			{ID: 1, Name: "unit", HeadSHA: "current", StartedAt: &last, Status: "completed", Conclusion: "success"},
			{ID: 2, Name: "unit", HeadSHA: "current", StartedAt: &first, Status: "completed", Conclusion: "failure"},
			{ID: 3, Name: "old", HeadSHA: "previous", Status: "completed", Conclusion: "failure"},
			{ID: 4, Name: "lint", CompletedAt: &first, Status: "completed", Conclusion: "failure"},
			{ID: 5, Name: "lint", Status: "queued"},
		},
		Statuses: []CommitStatus{
			{ID: 10, Context: "CI", State: "error", CreatedAt: first},
			{ID: 9, Context: "ci", State: "success", CreatedAt: last},
			{ID: 11, Context: "unit", State: "pending", CreatedAt: last},
			{ID: 12, Context: "unit", State: "error", CreatedAt: last},
		},
	}
	want := CIState{Failed: 1, Pending: 1, Passed: 2, FailedNames: []string{"unit"}}
	for range 2 {
		if got := assessCI(s); !reflect.DeepEqual(got, want) {
			t.Fatalf("assessCI() = %+v, want %+v", got, want)
		}
		slices.Reverse(s.Checks)
		slices.Reverse(s.Statuses)
	}
}

func TestAssessCIScopedHistories(t *testing.T) {
	base := RepositoryScope{Owner: "base", Name: "repo"}
	fork := RepositoryScope{Owner: "fork", Name: "repo"}
	both := []RepositoryScope{base, fork}
	s := Snapshot{
		Checks: []CheckRun{
			{ID: 1, NodeID: "shared", ObservedIn: both, Name: "build", Status: "completed", Conclusion: "failure"},
			{ID: 2, ObservedIn: []RepositoryScope{fork}, Name: "build", Status: "completed", Conclusion: "success"},
			{ID: 3, NodeID: "pending", ObservedIn: both, Name: "test", Status: "in_progress"},
		},
		Statuses: []CommitStatus{
			{ID: 4, ObservedIn: []RepositoryScope{base}, Context: "lint", State: "success"},
			{ID: 4, ObservedIn: []RepositoryScope{fork}, Context: "lint", State: "failure"},
			{ID: 5, NodeID: "shared-status", ObservedIn: both, Context: "coverage", State: "error"},
			{ID: 6, NodeID: "rerun", ObservedIn: both, Context: "coverage", State: "success"},
		},
	}
	want := CIState{Failed: 2, Pending: 1, Passed: 3, FailedNames: []string{"build", "lint"}}
	if got := assessCI(s); !reflect.DeepEqual(got, want) {
		t.Fatalf("assessCI() = %+v, want %+v", got, want)
	}
}

func TestAssessCIDistinctAppsSuitesAndWorkflows(t *testing.T) {
	s := Snapshot{Checks: []CheckRun{
		{ID: 1, Name: "test", App: App{ID: 1}, CheckSuite: CheckSuite{ID: 1}, Status: "completed", Conclusion: "failure"},
		{ID: 2, Name: "test", App: App{ID: 1}, CheckSuite: CheckSuite{ID: 1}, Status: "completed", Conclusion: "success"},
		{ID: 3, Name: "test", App: App{ID: 1}, CheckSuite: CheckSuite{ID: 2}, Status: "queued"},
		{ID: 4, Name: "test", App: App{ID: 2}, CheckSuite: CheckSuite{ID: 2}, Status: "completed", Conclusion: "failure"},
		{ID: 5, Name: "build", DetailsURL: "https://github.com/o/r/actions/runs/9/job/5", Status: "completed", Conclusion: "failure"},
		{ID: 6, Name: "build", DetailsURL: "https://github.com/o/r/actions/runs/9/job/6", Status: "completed", Conclusion: "success"},
		{ID: 7, Name: "build", DetailsURL: "https://github.com/o/r/actions/runs/10/job/7", Status: "queued"},
	}}
	want := CIState{Failed: 1, Pending: 2, Passed: 2, FailedNames: []string{"test"}}
	if got := assessCI(s); !reflect.DeepEqual(got, want) {
		t.Fatalf("assessCI() = %+v, want %+v", got, want)
	}
}

func TestAssessCIOutcomes(t *testing.T) {
	s := Snapshot{
		Checks: []CheckRun{
			{Name: "unknown", Status: "completed", Conclusion: "new_conclusion"},
			{Name: "missing", Status: "completed"},
			{Name: "empty"},
			{Name: "future", Status: "future_status"},
			{Name: "cancel", Status: "completed", Conclusion: "cancelled"},
			{Name: "stale", Status: "completed", Conclusion: "stale"},
			{Name: "action", Status: "completed", Conclusion: "action_required"},
			{Name: "wait", Status: "waiting"},
			{Name: "skip", Status: "completed", Conclusion: "skipped"},
			{Name: "neutral", Status: "completed", Conclusion: "neutral"},
			{Name: "timeout", Status: "completed", Conclusion: "timed_out"},
		},
		Statuses: []CommitStatus{
			{Context: "missing"},
			{Context: "other", State: "other"},
			{Context: "running", State: "pending"},
			{Context: "failed", State: "failure"},
		},
	}
	want := CIState{Failed: 2, Pending: 2, Unknown: 9, Passed: 2, FailedNames: []string{"failed", "timeout"}}
	if got := assessCI(s); !reflect.DeepEqual(got, want) {
		t.Fatalf("assessCI() = %+v, want %+v", got, want)
	}
	if got := assessCI(Snapshot{}); !reflect.DeepEqual(got, CIState{FailedNames: []string{}}) {
		t.Fatalf("empty snapshot returned %+v", got)
	}
}

func TestAssessCIBoundsFailureNames(t *testing.T) {
	s := Snapshot{Checks: []CheckRun{{Name: "c", Status: "completed", Conclusion: "failure"}}}
	for _, name := range []string{"f", "c", "b", "a" + strings.Repeat("界", 200), "e", "d"} {
		s.Statuses = append(s.Statuses, CommitStatus{Context: name, State: "error"})
	}
	want := CIState{Failed: 7, FailedNames: []string{"a" + strings.Repeat("界", 119), "b", "c", "d", "e"}}
	if got := assessCI(s); !reflect.DeepEqual(got, want) {
		t.Fatalf("assessCI() = %+v, want %+v", got, want)
	}
}
