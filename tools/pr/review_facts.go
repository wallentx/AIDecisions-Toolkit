package pr

import (
	"encoding/json"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"aid/internal/github"
)

// Both lists come from the same GET as the PR identity. Missing lists do not
// establish that nobody has been asked to review.
func (c *collector) readReviewRequests(raw restPullRequest, metadata *Metadata) {
	if len(raw.RequestedReviewers)+len(raw.RequestedTeams) > c.opts.MaxItems {
		c.fail(SourcePullRequest, "item_limit", "review request item limit reached")
		return
	}
	known := raw.RequestedReviewers != nil && raw.RequestedTeams != nil
	for _, reviewer := range raw.RequestedReviewers {
		if strings.TrimSpace(reviewer.Login) == "" {
			known = false
			continue
		}
		metadata.RequestedReviewers = append(metadata.RequestedReviewers, reviewer.Login)
	}
	for _, team := range raw.RequestedTeams {
		if strings.TrimSpace(team.Slug) == "" {
			known = false
			continue
		}
		metadata.RequestedTeams = append(metadata.RequestedTeams, team.Slug)
	}
	slices.Sort(metadata.RequestedReviewers)
	slices.Sort(metadata.RequestedTeams)
	metadata.ReviewRequestsKnown = known
	if !known {
		c.fail(SourcePullRequest, "invalid_response", "pull request omitted review request lists or identities")
	}
}

func changedReviewFields(start, end Metadata, assess bool) []string {
	var changed []string
	if start.Author.ID != end.Author.ID || !strings.EqualFold(start.Author.Login, end.Author.Login) {
		changed = append(changed, "author")
	}
	if start.ReviewRequestsKnown != end.ReviewRequestsKnown {
		changed = append(changed, "review_requests_known")
	}
	if !slices.Equal(start.RequestedReviewers, end.RequestedReviewers) {
		changed = append(changed, "requested_reviewers")
	}
	if !slices.Equal(start.RequestedTeams, end.RequestedTeams) {
		changed = append(changed, "requested_teams")
	}
	// GitHub may finish computing mergeability between the two reads.
	// Only the ownership assessment uses it to decide who needs to act.
	if !assess {
		return changed
	}
	if (start.Mergeable == nil) != (end.Mergeable == nil) ||
		start.Mergeable != nil && end.Mergeable != nil && *start.Mergeable != *end.Mergeable {
		changed = append(changed, "mergeable")
	}
	if start.MergeableState != end.MergeableState {
		changed = append(changed, "mergeable_state")
	}
	return changed
}

// A present null means GitHub has no review decision. An omitted field or an
// unrecognized value cannot establish that fact.
func (c *collector) readReviewDecision(data reviewThreadsData, page int) bool {
	raw := data.Repository.PullRequest.ReviewDecision
	var decision string
	known := json.Unmarshal(raw, &decision) == nil &&
		(string(raw) == "null" || decision == "APPROVED" || decision == "CHANGES_REQUESTED" || decision == "REVIEW_REQUIRED")
	if !known {
		c.fail(SourceReviewThreads, "invalid_response", "review thread response omitted a valid review decision")
		decision = ""
	}

	m := &c.snapshot.PullRequest
	var permission string
	if data.Viewer.Login != "" && strings.EqualFold(data.Viewer.Login, m.Author.Login) {
		permission = repositoryPermission(data.Repository.ViewerPermission)
	}
	if page > 1 {
		if m.ReviewDecision != decision || m.ReviewDecisionKnown != known ||
			!strings.EqualFold(c.viewerLogin, data.Viewer.Login) || permission != m.AuthorPermission {
			c.fail(SourceReviewThreads, "inconsistent_response", "review decision or viewer permission changed between pages")
			m.ReviewDecision, m.ReviewDecisionKnown, m.AuthorPermission = "", false, ""
		}
		return true
	}

	if !c.retain(SourceReviewThreads, map[string]any{
		"review_decision": decision, "review_decision_known": known, "author_permission": permission,
	}) {
		return false
	}
	m.ReviewDecision, m.ReviewDecisionKnown, m.AuthorPermission = decision, known, permission
	c.viewerLogin = data.Viewer.Login
	return true
}

func repositoryPermission(value string) string {
	switch permission := strings.ToUpper(value); permission {
	case "NONE", "READ", "TRIAGE", "MODERATE", "WRITE", "MAINTAIN", "ADMIN":
		return permission
	}
	return ""
}

var permissionLogin = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

// The review query reports the viewer's permission on the base repository.
// Another author's permission requires a separate read, reserved for PRs
// where it determines who can request review.
func (c *collector) collectAuthorPermission(ref github.PullRequest) {
	m := &c.snapshot.PullRequest
	key := SourceAuthorPermission
	if m.AuthorPermission != "" || c.skipForRetention(key) {
		return
	}
	if c.viewerLogin == "" || strings.EqualFold(c.viewerLogin, m.Author.Login) || !permissionLogin.MatchString(m.Author.Login) {
		c.fail(key, "permission_unknown", "the pull request author's repository permission was unavailable")
		return
	}
	var result struct {
		Permission string     `json:"permission"`
		RoleName   string     `json:"role_name"`
		User       *restActor `json:"user"`
	}
	endpoint := repoEndpoint(ref) + "/collaborators/" + url.PathEscape(m.Author.Login) + "/permission"
	if !c.rest(key, endpoint, &result, false) {
		return
	}
	if user := result.User; user != nil && (!strings.EqualFold(user.Login, m.Author.Login) ||
		user.ID != 0 && m.Author.ID != 0 && user.ID != m.Author.ID) {
		c.fail(key, "invalid_response", "repository permission response identified another user")
		return
	}
	permission := repositoryPermission(result.Permission)
	// The REST permission value folds triage into read and maintain into write.
	// A custom role with a read base can grant additional review privileges.
	role := strings.ToUpper(result.RoleName)
	if permission == "READ" {
		switch role {
		case "READ", "TRIAGE", "MODERATE":
			permission = role
		default:
			c.fail(key, "permission_unknown", "the repository role did not establish review request permissions")
			return
		}
	}
	if permission == "WRITE" && role == "MAINTAIN" {
		permission = role
	}
	if permission == "" {
		c.fail(key, "invalid_response", "repository permission response omitted a valid permission")
		return
	}
	if !c.retain(key, map[string]string{"author_permission": permission}) {
		return
	}
	m.AuthorPermission = permission
	c.incrementItems(key, 1)
	c.complete(key)
}
