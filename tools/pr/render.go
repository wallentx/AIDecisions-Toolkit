package pr

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"aid/internal/terminal"
)

// render applies presentation limits without making partial evidence look
// complete. API collection has its own aggregate retention and request limits.
func render(snapshot Snapshot, maxBytes, textLimit int) ([]byte, bool, error) {
	findings, findingsSource := deriveOpenFindings(snapshot, textLimit, maxBytes)
	snapshot.OpenFindings = &findings
	snapshot.Sources = maps.Clone(snapshot.Sources)
	if snapshot.Sources == nil {
		return nil, false, errors.New("missing source metadata")
	}
	snapshot.Sources[SourceOpenFindings] = findingsSource
	snapshot.Complete = snapshot.Complete && findings.Complete
	if snapshot.Scope == "findings" {
		// Review headers retain the decision history. The derived view owns
		// excerpts, so raw comments and duplicate bodies need no output budget.
		snapshot.ReviewThreads = nil
		snapshot.Reviews = append([]Review{}, snapshot.Reviews...)
		for i := range snapshot.Reviews {
			snapshot.Reviews[i].Body = ""
		}
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, false, err
	}
	var document map[string]any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber() // GitHub identities must not pass through float64.
	if err := decoder.Decode(&document); err != nil {
		return nil, false, err
	}
	if snapshot.Scope == "findings" {
		for _, key := range []string{"files", "checks", "statuses", "issue_comments", "review_threads"} {
			delete(document, key)
		}
		delete(document["pull_request"].(map[string]any), "body")
		for _, review := range document["reviews"].([]any) {
			delete(review.(map[string]any), "body")
		}
	}
	omitted := make(map[string]any)
	output := map[string]any{"max_bytes": maxBytes, "text_limit": textLimit, "truncated": false,
		"omitted_items": omitted, "truncated_bodies": 0}
	document["output"] = output
	sources, ok := document["sources"].(map[string]any)
	if !ok {
		return nil, false, errors.New("missing source metadata")
	}
	findingsDocument, _ := document[SourceOpenFindings].(map[string]any)
	assessment, _ := document[sourceAssessment].(map[string]any)
	mark := func(name string, status map[string]any, code string) {
		if name == sourceAssessment {
			assessment["complete"] = false
		}
		for _, dependency := range append([]string{SourceOpenFindings}, findingSources...) {
			if name == dependency {
				findingsDocument["complete"] = false
				derived, _ := sources[SourceOpenFindings].(map[string]any)
				derived["complete"] = false
				limitations, _ := derived["limitations"].([]any)
				found := false
				for _, limitation := range limitations {
					if limitation == "presentation_incomplete" {
						found = true
					}
				}
				if !found {
					derived["limitations"] = append(limitations, "presentation_incomplete")
				}
				break
			}
		}
		document["complete"] = false
		output["truncated"] = true
		output["retry_hint"] = "Rerun with higher --text-limit and/or --max-output-bytes; evidence is collected again and may have changed."
		if status == nil {
			status, _ = sources[name].(map[string]any)
		}
		if status == nil {
			status = make(map[string]any)
			sources[name] = status
		}
		status["complete"] = false
		limitations, _ := status["limitations"].([]any)
		found := false
		for _, existing := range limitations {
			if existing == code {
				found = true
			}
		}
		if !found {
			status["limitations"] = append(limitations, code)
		}
	}
	truncationField := "body_truncated"
	if snapshot.Scope == "findings" {
		truncationField = "excerpt_clipped"
		if countTruncated(findingsDocument, truncationField) > 0 {
			mark(SourceOpenFindings, nil, "body_text_limit")
		}
	}
	for _, name := range []string{"pull_request", "issue_comments", "reviews"} {
		if count := clipBodies(document[name], textLimit); count > 0 {
			output["truncated_bodies"] = output["truncated_bodies"].(int) + count
			mark(name, nil, "body_text_limit")
		}
	}
	threads, _ := document["review_threads"].([]any)
	for _, item := range threads {
		thread, _ := item.(map[string]any)
		if count := clipBodies(thread["comments"], textLimit); count > 0 {
			output["truncated_bodies"] = output["truncated_bodies"].(int) + count
			status, _ := thread["comments_source"].(map[string]any)
			if status == nil {
				status = make(map[string]any)
				thread["comments_source"] = status
			}
			mark("review_threads", status, "body_text_limit")
			mark("review_threads", nil, "body_text_limit")
		}
	}
	encode := func() ([]byte, error) {
		output["truncated_bodies"] = countTruncated(document, truncationField)
		encoded, err := json.Marshal(document)
		if err != nil {
			return nil, err
		}
		return append(encoded, '\n'), nil
	}
	data, err = encode()
	if err != nil {
		return nil, false, err
	}
	// Trim deterministic tails, with a binary search for the largest prefix that
	// fits. This avoids repeated single-item removal and quadratic encoding cost.
	reduce := func(container map[string]any, field, source, counter string, status map[string]any) error {
		items, _ := container[field].([]any)
		if len(data) <= maxBytes || len(items) == 0 {
			return nil
		}
		mark(source, nil, "output_budget")
		if status != nil {
			mark(source, status, "output_budget")
		}
		previous, _ := omitted[counter].(int)
		set := func(keep int) {
			container[field] = items[:keep]
			omitted[counter] = previous + len(items) - keep
		}
		set(0)
		var err error
		data, err = encode()
		if err != nil || len(data) > maxBytes {
			return err
		}
		low, high := 0, len(items)-1
		for low < high {
			middle := low + (high-low+1)/2
			set(middle)
			candidate, err := encode()
			if err != nil {
				return err
			}
			if len(candidate) <= maxBytes {
				low = middle
			} else {
				high = middle - 1
			}
		}
		set(low)
		data, err = encode()
		return err
	}
	// Optional label hints yield to the review evidence they describe.
	if err := reduce(document[SourcePullRequest].(map[string]any), "labels", SourcePullRequest, "pull_request.labels", nil); err != nil {
		return nil, false, err
	}
	// Peer IDs repeat information already present on the findings. If the
	// packet is too large, discard peer lists together in one encoding pass.
	if len(data) > maxBytes {
		items, _ := findingsDocument["unresolved_threads"].([]any)
		dropped := 0
		for _, item := range items {
			finding := item.(map[string]any)
			peers, _ := finding["same_location_as"].([]any)
			if len(peers) > 0 {
				dropped += len(peers)
				finding["same_location_as"] = []any{}
				finding["same_location_truncated"] = true
			}
		}
		if dropped > 0 {
			mark(SourceOpenFindings, nil, "output_budget")
			omitted["open_findings.same_location_as"] = dropped
			data, err = encode()
			if err != nil {
				return nil, false, err
			}
		}
	}
	if snapshot.Scope == "findings" {
		if err := reduce(document, "reviews", SourceReviews, "reviews", nil); err != nil {
			return nil, false, err
		}
	}
	// Remove derived rows before reducing any of their original sources.
	for _, field := range []string{"matched_review_bodies", "unthreaded_review_bodies", "unresolved_threads"} {
		if err := reduce(findingsDocument, field, SourceOpenFindings, "open_findings."+field, nil); err != nil {
			return nil, false, err
		}
	}
	if assessment != nil {
		if err := reduce(assessment, "items", sourceAssessment, "assessment.items", nil); err != nil {
			return nil, false, err
		}
	}
	for _, name := range []string{"files", "statuses", "checks", "issue_comments", "reviews"} {
		if err := reduce(document, name, name, name, nil); err != nil {
			return nil, false, err
		}
	}
	for index := len(threads) - 1; index >= 0 && len(data) > maxBytes; index-- {
		thread, _ := threads[index].(map[string]any)
		status, _ := thread["comments_source"].(map[string]any)
		if err := reduce(thread, "comments", "review_threads", "review_comments", status); err != nil {
			return nil, false, err
		}
	}
	if err := reduce(document, "review_threads", "review_threads", "review_threads", nil); err != nil {
		return nil, false, err
	}
	if len(data) > maxBytes {
		if count := clipBodies(document["pull_request"], 0); count > 0 {
			output["truncated_bodies"] = output["truncated_bodies"].(int) + count
			mark("pull_request", nil, "output_budget")
			data, err = encode()
		}
	}
	if err != nil || len(data) > maxBytes {
		return nil, false, errors.New("output budget cannot hold source metadata")
	}
	complete, _ := document["complete"].(bool)
	return data, complete, nil
}

func clipBodies(value any, limit int) int {
	count := 0
	switch value := value.(type) {
	case []any:
		for _, item := range value {
			count += clipBodies(item, limit)
		}
	case map[string]any:
		if body, ok := value["body"].(string); ok {
			length := utf8.RuneCountInString(body)
			if length > limit {
				value["body"] = string([]rune(body)[:limit])
				if _, exists := value["body_chars"]; !exists {
					value["body_chars"] = length
				}
				value["body_truncated"] = true
				count++
			}
		}
	}
	return count
}

func countTruncated(value any, field string) int {
	count := 0
	switch value := value.(type) {
	case []any:
		for _, item := range value {
			count += countTruncated(item, field)
		}
	case map[string]any:
		if value[field] == true {
			count++
		}
		for _, item := range value {
			count += countTruncated(item, field)
		}
	}
	return count
}

func writeText(w io.Writer, encoded []byte, verbose bool) error {
	// Decode the bounded packet so that omitted items stay omitted in text.
	var result Snapshot
	if err := json.Unmarshal(encoded, &result); err != nil {
		return err
	}
	style := terminal.For(w)
	var out strings.Builder
	pr := result.PullRequest
	head := pr.Head.SHA
	if len(head) > 12 {
		head = head[:12]
	}
	fmt.Fprintf(&out, "%s  %s  %s\n", style.Title("AID.pr"), style.Accent(fmt.Sprintf("%s/%s#%d", result.Reference.Owner, result.Reference.Name, result.Reference.Number)), style.Muted(head))
	fmt.Fprintf(&out, "%q\n", pr.Title)
	if len(pr.Labels) > 0 {
		fmt.Fprintf(&out, "%s %q\n", style.Muted("Labels (hints):"), pr.Labels)
	}
	if !result.Complete {
		fmt.Fprintln(&out, style.Warning("Evidence is incomplete. Check the source details before approving."))
	}
	if result.OpenFindings != nil {
		writeFindings(&out, style, result)
	}
	if result.Assessment != nil {
		writeAssessment(&out, style, *result.Assessment, pr, verbose)
	}
	if result.Scope != "findings" || !result.Complete {
		keys := make([]string, 0, len(result.Sources))
		for key := range result.Sources {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		fmt.Fprintln(&out, "\n"+style.Title("SOURCE             COMPLETE   ITEMS   ERROR"))
		for _, key := range keys {
			source := result.Sources[key]
			code := "-"
			if source.Error != nil {
				code = style.Error(strconv.QuoteToASCII(source.Error.Code))
			} else if !source.Complete {
				code = style.Warning(strings.Join(source.Limitations, ", "))
			}
			fmt.Fprintf(&out, "%-18s %s %6d   %s\n", key, style.Status(fmt.Sprintf("%-8t", source.Complete)), source.Items, code)
		}
		if !result.Complete {
			fmt.Fprintln(&out, "Exit 3 means incomplete, capped, or changed evidence. Use --json to inspect sources and output.retry_hint.")
		}
	}
	_, err := io.WriteString(w, out.String())
	return err
}

func writeFindings(out *strings.Builder, style terminal.Style, s Snapshot) {
	findings := s.OpenFindings
	counts := findings.Counts
	fmt.Fprintln(out)
	count := fmt.Sprintf("%d unresolved", counts.Unresolved)
	switch {
	case counts.Unresolved > 0:
		count = style.Warning(count)
	case findings.Complete:
		count = style.Success(count)
	default:
		count = style.Warning("Unresolved count unknown")
	}
	fmt.Fprintf(out, "%s  %s (%d bot, %d human, %d unknown, %d outdated)\n", style.Title("Review threads"), count, counts.Bot, counts.Human, counts.Unknown, counts.Outdated)
	if decision := s.PullRequest.ReviewDecision; decision != "" && s.Assessment == nil {
		status := style.Status(decision)
		if decision == "APPROVED" && counts.Unresolved > 0 {
			status = style.Warning("APPROVED with unresolved conversations")
		}
		fmt.Fprintln(out, "GitHub review decision:", status)
	}
	if s.Scope != "findings" {
		if counts.Unresolved > 0 && s.Assessment == nil {
			fmt.Fprintln(out, "Use "+style.Flag("--findings --text")+" to inspect the threads before approval.")
		}
		fmt.Fprintf(out, "Unthreaded review bodies: %d (counted separately).\n", counts.UnthreadedBodies)
		return
	}
	for _, review := range s.Reviews {
		if review.State != "APPROVED" && review.State != "CHANGES_REQUESTED" && review.State != "DISMISSED" {
			continue
		}
		stamp := ""
		if review.SubmittedAt != nil {
			stamp = review.SubmittedAt.UTC().Format("2006-01-02 15:04:05Z")
		}
		fmt.Fprintf(out, "  %s  %s  %s  %s\n", style.Muted(stamp), style.Accent(review.Author.Login), style.Status(review.State), style.Muted(revisionText(review.CommitID, s.PullRequest.Head.SHA)))
	}
	if omitted := s.Sources[SourceReviews].Items - len(s.Reviews); omitted > 0 {
		fmt.Fprintf(out, "%d review records were omitted. Increase --max-output-bytes.\n", omitted)
	}
	for i, f := range findings.UnresolvedThreads {
		location := f.Path
		if f.Line != nil {
			location += ":" + strconv.Itoa(*f.Line)
		}
		author := f.Author
		if f.Bot != nil {
			author = *f.Bot
		}
		if author == "" {
			author = "unknown author"
		}
		if f.Severity != nil {
			author += " " + *f.Severity
		}
		reply := style.Warning("no later reply from the PR author")
		if !f.RepliesComplete {
			reply = style.Warning("reply history incomplete")
		} else if f.PRAuthorRepliedAfter {
			reply = "PR author replied"
		}
		if f.Outdated {
			reply += "  (outdated)"
		}
		fmt.Fprintf(out, "\n  %d. %s  %s", i+1, style.Accent(author), reply)
		if !f.CreatedAt.IsZero() {
			fmt.Fprint(out, "  "+style.Muted(f.CreatedAt.UTC().Format("2006-01-02 15:04:05Z")))
		}
		fmt.Fprintln(out, "\n     "+style.Flag(location))
		writeFindingExcerpt(out, f.Excerpt, f.ExcerptClipped)
		if f.URL != "" {
			fmt.Fprintf(out, "     %s\n", terminal.Safe(f.URL))
		}
	}
	if counts.Unresolved > len(findings.UnresolvedThreads) {
		fmt.Fprintf(out, "\n%d thread rows were omitted. Increase --max-output-bytes.\n", counts.Unresolved-len(findings.UnresolvedThreads))
	}
	writeBodies := func(title string, count int, bodies []ReviewBody) {
		if count == 0 {
			return
		}
		fmt.Fprintf(out, "\n%s  %d (inspect separately)\n", style.Title(title), count)
		for _, b := range bodies {
			revision := revisionText(b.Commit, s.PullRequest.Head.SHA)
			fmt.Fprintf(out, "  %s  %s  %s\n", style.Accent(b.Author), style.Status(b.State), style.Muted(revision))
			writeFindingExcerpt(out, b.Excerpt, b.ExcerptClipped)
			if b.URL != "" {
				fmt.Fprintf(out, "     %s\n", terminal.Safe(b.URL))
			}
		}
		if count > len(bodies) {
			fmt.Fprintf(out, "%d review bodies were omitted. Increase --max-output-bytes.\n", count-len(bodies))
		}
	}
	writeBodies("Unthreaded review bodies and outside-diff feedback", counts.UnthreadedBodies, findings.UnthreadedReviewBodies)
	writeBodies("Review bodies with inline matches", counts.MatchedBodies, findings.MatchedReviewBodies)
}

func writeFindingExcerpt(out *strings.Builder, body string, clipped bool) {
	if body == "" {
		return
	}
	excerpt, shortened := findingExcerpt(strings.Join(strings.Fields(body), " "), 180)
	if shortened || clipped {
		excerpt += "..."
	}
	fmt.Fprintf(out, "     %q\n", excerpt)
}

func revisionText(commit, head string) string {
	if commit == "" {
		return "unknown commit"
	}
	if commit == head {
		return "current head"
	}
	return "other commit"
}

func writeAssessment(out *strings.Builder, style terminal.Style, a Assessment, pr Metadata, verbose bool) {
	fmt.Fprintf(out, "\n%s %s (complete: %s, model requests: %d)\n", style.Title("Assessment:"), style.Accent(a.State), style.Status(strconv.FormatBool(a.Complete)), a.ModelRequests)
	if len(a.WaitingOn) > 0 {
		fmt.Fprintf(out, "Waiting on: %s\n", style.Warning(strings.Join(a.WaitingOn, ", ")))
	}
	fmt.Fprintf(out, "Author: %q   Requested reviewers: %q   Teams: %q\n", pr.Author.Login, pr.RequestedReviewers, pr.RequestedTeams)
	if a.ReviewDecision != "" {
		fmt.Fprintf(out, "GitHub review decision: %q\n", a.ReviewDecision)
	}
	for _, action := range a.Actions {
		fmt.Fprintf(out, "  %s %s (%d)\n", style.Flag(fmt.Sprintf("%-11s", action.Owner)), strings.ReplaceAll(action.Action, "_", " "), action.Count)
	}
	if len(a.CI.FailedNames) > 0 {
		fmt.Fprintf(out, "%s %q\n", style.Error("Failed checks:"), a.CI.FailedNames)
	}
	if a.OpenThreads > 0 {
		fmt.Fprintf(out, "Conversations: %d need resolution, %d need a reply.\n", a.OpenThreads, a.NeedsReply)
	}
	for _, item := range a.Items {
		if item.Action == "" && !verbose {
			continue
		}
		fmt.Fprintf(out, "  %s %q", item.Source, item.Author)
		if item.Action != "" {
			fmt.Fprintf(out, "  %s: %s", item.Owner, strings.ReplaceAll(item.Action, "_", " "))
		}
		if item.NeedsReply && item.Action != "respond" {
			fmt.Fprint(out, ", reply")
		}
		if item.NeedsResolution && item.Action != "verify_then_resolve" {
			fmt.Fprint(out, ", resolve after verification")
		}
		if item.SuggestedResolutionReason != "" {
			fmt.Fprintf(out, " (%s)", item.SuggestedResolutionReason)
		}
		if item.URL != "" {
			fmt.Fprintf(out, "  %q", item.URL)
		} else {
			fmt.Fprintf(out, "  %q", item.ID)
		}
		fmt.Fprintln(out)
		if verbose {
			fmt.Fprint(out, "    ", style.Accent(strings.ReplaceAll(item.Classification, "_", " ")))
			if item.Outdated {
				fmt.Fprint(out, "  ", style.Muted("(outdated)"))
			}
			if item.Clipped {
				fmt.Fprint(out, "  ", style.Warning("(model input clipped)"))
			}
			if item.Excerpt != "" {
				fmt.Fprintf(out, "  %q", strings.Join(strings.Fields(item.Excerpt), " "))
			}
			fmt.Fprintln(out)
		}
	}
}
