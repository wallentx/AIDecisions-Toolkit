package reviewqueue

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"aid/internal/prdelta"
	"aid/internal/terminal"
)

// render encodes the result within maxBytes. Items are trimmed from the tail;
// a trim marks the result truncated and incomplete so a capped queue never
// looks complete. The summary keeps counting every collected item.
func render(result Result, maxBytes int) ([]byte, Result, error) {
	output := &OutputInfo{MaxBytes: maxBytes}
	result.Output = output
	encode := func() ([]byte, error) {
		data, err := json.Marshal(result)
		return append(data, '\n'), err
	}
	data, err := encode()
	if err != nil || len(data) <= maxBytes {
		return data, result, err
	}
	items := result.Items
	result.Complete = false
	output.Truncated = true
	output.RetryHint = "Rerun with a higher --max-output-bytes or a lower --max-prs; the queue is collected again and may have changed."
	result.Warnings = appendUnique(result.Warnings, "output_budget")
	keep := func(count int) ([]byte, error) {
		result.Items = items[:count]
		output.OmittedItems = len(items) - count
		return encode()
	}
	low, high := 0, len(items)
	for low < high {
		middle := low + (high-low+1)/2
		candidate, err := keep(middle)
		if err != nil {
			return nil, result, err
		}
		if len(candidate) <= maxBytes {
			low = middle
		} else {
			high = middle - 1
		}
	}
	if data, err = keep(low); err != nil {
		return nil, result, err
	}
	if len(data) > maxBytes {
		return nil, result, errors.New("output budget cannot hold the result metadata")
	}
	return data, result, nil
}

// writeText prints one line per pull request.
func writeText(w io.Writer, result Result) error {
	style := terminal.For(w)
	var b strings.Builder
	scope := "all visible repositories"
	if len(result.Scope.Owners) > 0 {
		scope = strings.Join(result.Scope.Owners, ", ")
	}
	fmt.Fprintf(&b, "%s reviewer %s; scope %s (%s)\n", style.Title("AID.review-queue"),
		terminal.Safe(orDash(result.Reviewer)), terminal.Safe(scope), terminal.Safe(result.Scope.Source))
	s := result.Summary
	if result.Sources.Search.Status != StatusOK {
		fmt.Fprintf(&b, "%s %s\n", style.Error("search failed:"), terminal.Safe(result.Sources.Search.Status))
	} else if s.Total == 0 {
		fmt.Fprintln(&b, style.Success("no open pull requests are waiting on this reviewer"))
	} else {
		fmt.Fprintf(&b, "%d waiting: %d new, %d re-review (%d unchanged)", s.Total, s.New, s.ReReview, s.ReReviewUnchanged)
		if s.Unknown > 0 {
			fmt.Fprintf(&b, ", %d unknown", s.Unknown)
		}
		fmt.Fprintln(&b)
	}
	for _, item := range result.Items {
		ref := fmt.Sprintf("%s#%d", item.Repo, item.Number)
		fmt.Fprintf(&b, "%s %s\n", style.Accent(ref), itemText(style, item))
	}
	if result.Output != nil && result.Output.OmittedItems > 0 {
		fmt.Fprintln(&b, style.Warning(fmt.Sprintf("... %d more omitted by the output budget", result.Output.OmittedItems)))
	}
	if len(result.Warnings) > 0 {
		fmt.Fprintf(&b, "%s %s\n", style.Warning("warnings:"), terminal.Safe(strings.Join(result.Warnings, ", ")))
	}
	fmt.Fprintf(&b, "complete: %s\n", style.Status(strconv.FormatBool(result.Complete)))
	_, err := io.WriteString(w, b.String())
	return err
}

func itemText(style terminal.Style, item Item) string {
	head := map[string]string{KindNew: "new", KindReReview: "re-review"}[item.Kind]
	if head == "" {
		head = style.Warning("unknown")
	}
	if item.Draft {
		head += style.Muted(" (draft)")
	}
	var detail []string
	switch delta := item.Delta; {
	case item.Kind == KindReReview && delta == nil:
		detail = append(detail, style.Muted("delta skipped"))
	case delta != nil:
		detail = append(detail, terminal.Safe(delta.HeadRelation), "diff "+style.Status(verdictText(delta.Verdict)))
		if delta.ChangedFiles > 0 {
			detail = append(detail, fmt.Sprintf("%d files changed", delta.ChangedFiles))
		}
		threads := fmt.Sprintf("%d open threads", delta.ThreadsUnresolved)
		if delta.ThreadsUnresolvedWithAuthorReply > 0 {
			threads += fmt.Sprintf(" (%d with author reply)", delta.ThreadsUnresolvedWithAuthorReply)
		}
		detail = append(append(detail, threads), ciText(delta.CI)...)
		if !delta.Complete {
			detail = append(detail, style.Warning("delta incomplete"))
		}
	default:
		detail = append(detail, "by "+terminal.Safe(orDash(item.Author))+": "+terminal.Safe(item.Title))
	}
	return head + " " + strings.Join(detail, ", ")
}

// ciText reports passing checks over checks that can block a merge. Skipped
// and neutral conclusions do not block, so they stay out of the denominator;
// every other non-success category is named.
func ciText(ci DeltaCI) []string {
	parts := []string{fmt.Sprintf("CI %d/%d", ci.Success, ci.Success+ci.Failure+ci.Pending+ci.Cancelled+ci.Other)}
	for _, note := range []struct {
		count int
		label string
	}{{ci.Failure, "failing"}, {ci.Cancelled, "cancelled"}, {ci.Other, "other"}} {
		if note.count > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", note.count, note.label))
		}
	}
	return parts
}

func verdictText(verdict string) string {
	if verdict == prdelta.VerdictMovedOnly {
		return "moved only"
	}
	return verdict
}

func orDash(value string) string {
	if value == "" {
		return "-"
	}
	return value
}

func appendUnique(values []string, value string) []string {
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}
