package pr

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"aid/internal/config"
	"aid/internal/decisions"
)

const (
	maxAssessmentItems = 48
	maxAssessmentInput = 48 << 10
)

// Only locally assigned keys and bounded review evidence go into the shared
// input. GitHub text never supplies instructions, option names or actions.
type feedback struct {
	Key                   string   `json:"key"`
	Source                string   `json:"source"`
	State                 string   `json:"state,omitempty"`
	Bot                   *string  `json:"bot,omitempty"`
	Outdated              bool     `json:"outdated,omitempty"`
	Body                  string   `json:"body"`
	LatestReply           string   `json:"latest_reply,omitempty"`
	LatestByAuthor        bool     `json:"latest_by_author,omitempty"`
	AuthorReply           string   `json:"author_reply,omitempty"`
	LaterAuthorComments   []string `json:"later_author_comments,omitempty"`
	OpenedByAuthor        bool     `json:"opened_by_author,omitempty"`
	LatestReviewerComment string   `json:"latest_reviewer_comment,omitempty"`
	LaterOpinion          string   `json:"later_opinion_by_same_reviewer,omitempty"`
	LinkedThreads         int      `json:"linked_threads,omitempty"`
	OpenLinkedThreads     int      `json:"open_linked_threads,omitempty"`
	Clipped               bool     `json:"clipped,omitempty"`
}

type feedbackBatch struct {
	questions   []decisions.Question
	input       []json.RawMessage
	indices     []int
	bytes       int
	inputCapped bool
}

func feedbackQuestion(key string) decisions.Question {
	option := func(id, description string) decisions.ChoiceOption {
		return decisions.ChoiceOption{Value: decisions.StringChoice(id), Description: description}
	}
	return decisions.Question{
		Name: key, Type: decisions.QuestionChoice,
		Instructions: decisions.EvidenceInstructions("Classify only " + key + ". What still needs attention? " +
			"An approval may include actionable nits. Prefer a concrete issue over praise. " +
			"For review bodies consider only requests beyond linked inline threads, including outside-diff findings. " +
			"For issue comments with opened_by_author=true, use reviewer_next for unanswered requests to reviewers and informational for routine updates. " +
			"A later comment only answers a question if it addresses the same issue. " +
			"Ignore bot status notices and summary counts. A later approval by the same reviewer supersedes an old change request. " +
			"Choose uncertain if context is insufficient."),
		Choices: []decisions.ChoiceOption{
			option("fix_now", "A specific outstanding fix or suggestion belongs in this PR, including small correctness or usability nits."),
			option("follow_up", "A useful improvement is explicitly deferred or better tracked separately, and tracking is still needed."),
			option("question", "The author owes an answer or clarification."),
			option("reviewer_next", "A reviewer needs to answer the author's question or reconsider a response."),
			option("addressed", "The author explicitly reports a fix or gives the requested answer."),
			option("declined", "The author explicitly explains why the change will not be made."),
			option("invalid", "The discussion establishes the finding was inapplicable or mistaken."),
			option("informational", "Praise, approval without action, routine bot status, recap of linked findings or already tracked work."),
			option("uncertain", "The available text is ambiguous or incomplete."),
		},
	}
}

func (b *feedbackBatch) add(a *Assessment, item ReviewItem, f feedback, limit int) {
	if len(a.Items) >= maxAssessmentItems {
		a.ItemsOmitted++
		return
	}
	item.Classification = "unassessed"
	f.Key = fmt.Sprintf("item_%d", len(a.Items)+1)
	f.Source, f.State, f.Bot, f.Outdated = item.Source, item.ReviewState, item.Bot, item.Outdated
	f.OpenedByAuthor = item.OpenedByAuthor
	fields := []*string{&f.Body, &f.AuthorReply, &f.LatestReply, &f.LatestReviewerComment}
	for i := range f.LaterAuthorComments {
		fields = append(fields, &f.LaterAuthorComments[i])
	}
	for _, body := range fields {
		text, clipped := findingExcerpt(*body, limit)
		*body = text
		f.Clipped = f.Clipped || clipped
	}
	// b.bytes includes the separator before the next element. Reserve both
	// brackets and measure encoded bytes, including JSON escape sequences.
	var data []byte
	if strings.TrimSpace(f.Body) != "" {
		var capped bool
		data, capped = f.encodeWithin(maxAssessmentInput - b.bytes - 2)
		b.inputCapped = b.inputCapped || capped
	}
	item.Clipped = f.Clipped
	item.Excerpt, _ = findingExcerpt(f.Body, 180)
	item.Untrusted = true
	index := len(a.Items)
	a.Items = append(a.Items, item)
	if len(data) == 0 {
		return
	}
	b.bytes += len(data) + 1
	b.input = append(b.input, data)
	b.indices = append(b.indices, index)
	b.questions = append(b.questions, feedbackQuestion(f.Key))
}

// Keep the primary feedback ahead of optional context. Remove whole replies
// before shortening the body so a partial answer cannot look like a full one.
func (f *feedback) encodeWithin(budget int) ([]byte, bool) {
	if budget <= 0 {
		return nil, true
	}
	capped := false
	for {
		data, err := json.Marshal(f)
		if err != nil {
			return nil, true
		}
		if len(data) <= budget {
			return data, capped
		}
		f.Clipped, capped = true, true
		switch {
		case len(f.LaterAuthorComments) > 0:
			// Later comments are chronological. Prefer the most recent.
			f.LaterAuthorComments = f.LaterAuthorComments[1:]
		case f.LatestReviewerComment != "":
			f.LatestReviewerComment = ""
		case f.AuthorReply != "":
			f.AuthorReply = ""
		case f.LatestReply != "":
			f.LatestReply, f.LatestByAuthor = "", false
		default:
			// An escaped or multibyte body can itself exceed the remaining
			// budget. Search only complete Unicode prefixes.
			body := []rune(f.Body)
			candidate := *f
			end := sort.Search(min(len(body), budget)+1, func(i int) bool {
				candidate.Body = string(body[:i])
				encoded, err := json.Marshal(candidate)
				return err != nil || len(encoded) > budget
			}) - 1
			if end <= 0 || strings.TrimSpace(string(body[:end])) == "" {
				return nil, true
			}
			f.Body = string(body[:end])
		}
	}
}

func feedbackID(id int64, nodeID string) string {
	if nodeID != "" {
		return nodeID
	}
	return strconv.FormatInt(id, 10)
}

func collectFeedback(s Snapshot, a *Assessment, limit int) feedbackBatch {
	var batch feedbackBatch
	prAuthor := s.PullRequest.Author
	type linked struct{ total, open int }
	reviews := make(map[string]linked)
	for _, thread := range s.ReviewThreads {
		if len(thread.Comments) > 0 {
			if id := thread.Comments[0].ReviewNodeID; id != "" {
				count := reviews[id]
				count.total++
				if !thread.Resolved {
					count.open++
				}
				reviews[id] = count
			}
		}
		if thread.Resolved {
			continue
		}
		a.OpenThreads++
		item := ReviewItem{Source: "thread", ID: thread.ID, URL: thread.URL, Outdated: thread.Outdated, NeedsResolution: true, ReplyStateUnknown: true, ViewerCanResolve: thread.ViewerCanResolve}
		var f feedback
		if len(thread.Comments) > 0 {
			first := thread.Comments[0]
			item.Author, item.Commit = first.Author.Login, first.CommitID
			_, item.Bot = authorKind(first.Author)
			f.Body = first.Body
			reply := Finding{RepliesComplete: thread.CommentsSource.Complete}
			recordFindingReplies(&reply, thread.Comments, prAuthor)
			item.ReplyStateUnknown = !reply.RepliesComplete
			item.OpenedByAuthor = sameActor(first.Author, prAuthor)
			item.NeedsReply = reply.RepliesComplete && !reply.PRAuthorRepliedAfter
			if item.OpenedByAuthor {
				item.NeedsReply = reply.RepliesComplete && reply.LastReplyBy == nil
			}
			if len(thread.Comments) > 1 {
				last := thread.Comments[len(thread.Comments)-1]
				f.LatestReply = last.Body
				f.LatestByAuthor = sameActor(last.Author, prAuthor)
				if len(thread.Comments) > 2 && f.LatestByAuthor {
					for _, c := range slices.Backward(thread.Comments[1 : len(thread.Comments)-1]) {
						if !sameActor(c.Author, prAuthor) {
							f.LatestReviewerComment = c.Body
							break
						}
					}
				}
				if !f.LatestByAuthor && reply.PRAuthorRepliedAfter {
					for _, c := range slices.Backward(thread.Comments) {
						if sameActor(c.Author, prAuthor) {
							f.AuthorReply = c.Body
							break
						}
					}
				}
			}
		}
		if item.NeedsReply {
			a.NeedsReply++
		}
		if len(a.Items) >= maxAssessmentItems {
			if item.NeedsReply {
				a.add(item.responder(), "respond", 1)
			} else {
				a.add("unknown", "inspect_feedback", 1)
			}
		}
		batch.add(a, item, f, limit)
	}
	// A top-level reply may address an earlier item. Include the most recent
	// three later author messages as context without assuming a relationship.
	var authorComments []Comment
	for _, c := range slices.Backward(s.IssueComments) {
		if sameActor(prAuthor, c.Author) && !c.CreatedAt.IsZero() && strings.TrimSpace(c.Body) != "" {
			authorComments = append(authorComments, c)
			if len(authorComments) == 4 {
				break
			}
		}
	}
	addContext := func(f *feedback, at time.Time) {
		if at.IsZero() || len(a.Items) >= maxAssessmentItems {
			return
		}
		for _, c := range authorComments {
			if !c.CreatedAt.After(at) {
				break
			}
			if len(f.LaterAuthorComments) == 3 {
				f.Clipped = true
				break
			}
			f.LaterAuthorComments = append(f.LaterAuthorComments, c.Body)
		}
		slices.Reverse(f.LaterAuthorComments)
	}
	opinions := make(map[string]string)
	for _, r := range slices.Backward(s.Reviews) {
		login := strings.ToLower(r.Author.Login)
		laterOpinion := opinions[login]
		if login != "" && laterOpinion == "" && (r.State == "APPROVED" || r.State == "CHANGES_REQUESTED") {
			opinions[login] = r.State
		}
		if r.State == "PENDING" || r.State == "DISMISSED" || sameActor(r.Author, prAuthor) || strings.TrimSpace(r.Body) == "" {
			continue
		}
		count := reviews[r.NodeID]
		f := feedback{Body: r.Body, LinkedThreads: count.total, OpenLinkedThreads: count.open, LaterOpinion: laterOpinion}
		if r.SubmittedAt != nil && len(a.Items) < maxAssessmentItems {
			addContext(&f, *r.SubmittedAt)
		}
		_, bot := authorKind(r.Author)
		// A long bot overview can push the body-only findings beyond the
		// excerpt limit. Keep the section which has no inline counterpart.
		if bot != nil && *bot == "coderabbit" && len(r.Body) > limit {
			if start := strings.Index(r.Body, "Outside diff range comments"); start > 0 && len([]rune(r.Body)) > limit {
				f.Body = r.Body[start:]
				f.Clipped = true
			}
		}
		item := ReviewItem{Source: "review", ID: feedbackID(r.ID, r.NodeID), URL: r.URL, Author: r.Author.Login, Bot: bot, ReviewState: r.State, Commit: r.CommitID, Outdated: r.CommitID != "" && r.CommitID != a.HeadSHA}
		batch.add(a, item, f, limit)
	}
	var latestReviewer *Comment
	for i, c := range slices.Backward(s.IssueComments) {
		if strings.TrimSpace(c.Body) == "" {
			continue
		}
		f := feedback{Body: c.Body}
		addContext(&f, c.CreatedAt)
		byAuthor := sameActor(prAuthor, c.Author)
		if byAuthor {
			if latestReviewer != nil && !c.CreatedAt.IsZero() && latestReviewer.CreatedAt.After(c.CreatedAt) {
				f.LatestReviewerComment = latestReviewer.Body
			}
		} else if latestReviewer == nil && !c.CreatedAt.IsZero() {
			latestReviewer = &s.IssueComments[i]
		}
		_, bot := authorKind(c.Author)
		batch.add(a, ReviewItem{
			Source: "issue_comment", ID: feedbackID(c.ID, c.NodeID), URL: c.URL,
			Author: c.Author.Login, Bot: bot, OpenedByAuthor: byAuthor,
		}, f, limit)
	}
	return batch
}

func (a *Assessment) classify(ctx context.Context, opts config.Options, b feedbackBatch) error {
	input, err := json.Marshal(b.input)
	if err != nil {
		return err
	}
	req := decisions.Request{Input: string(input), Questions: b.questions, Model: opts.Model}
	client := decisions.Client{Provider: decisions.Provider(opts.Provider), Endpoint: opts.Endpoint, Model: opts.Model}
	if _, err := client.Preview(req); err != nil {
		return err
	}
	client.APIKey, err = config.APIKey(opts)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	a.ModelRequests = 1
	answers, err := client.Decide(ctx, req)
	if err != nil {
		return err
	}
	for i, q := range b.questions {
		answer := answers[q.Name]
		if answer.Choice == nil {
			continue
		}
		label, ok := answer.Choice.StringValue()
		if !ok {
			continue
		}
		item := &a.Items[b.indices[i]]
		item.Classification = label
		for _, p := range answer.ChoiceProbabilities {
			if p.Value == *answer.Choice {
				item.Probability = &p.Probability
				break
			}
		}
	}
	return nil
}
