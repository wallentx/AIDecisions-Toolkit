package pr

import "strings"

func reviewThreadsQuery(opts Options, host string) string {
	var viewer, permission, decision, threadFields string
	if opts.Assess || opts.FindingsOnly {
		decision = "reviewDecision"
	}
	if opts.Assess {
		viewer = "viewer { login }"
		permission = "viewerPermission"
		threadFields = "viewerCanResolve"
		// Older GitHub Enterprise Server schemas lack resolutionReason.
		if host == "" || strings.EqualFold(host, "github.com") {
			threadFields += " resolutionReason"
		}
	}
	details := reviewThreadDetails
	if opts.HasFindings {
		details = "comments(first: 1) { nodes { id pullRequestReview { id } } }"
	}
	return `query($owner: String!, $name: String!, $number: Int!, $cursor: String, $pageSize: Int!) {
  ` + viewer + `
  repository(owner: $owner, name: $name) {
    ` + permission + `
    pullRequest(number: $number) {
      ` + decision + `
      reviewThreads(first: $pageSize, after: $cursor) {
        totalCount
        nodes {
          id
          isResolved
          ` + threadFields + `
          ` + details + `
        }
        pageInfo { hasNextPage endCursor }
      }
    }
  }
}`
}

const reviewThreadDetails = `isOutdated
          diffSide
          path
          line
          originalLine
          comments(first: $pageSize) {
            totalCount
            nodes {
              id
              fullDatabaseId
              url
              author { login type: __typename }
              authorAssociation
              body
              createdAt
              updatedAt
              path
              line
              originalLine
              diffHunk
              outdated
              commit { oid }
              originalCommit { oid }
              pullRequestReview { id }
            }
            pageInfo { hasNextPage endCursor }
          }`

const reviewThreadCommentsQuery = `query($threadID: ID!, $cursor: String, $pageSize: Int!) {
  node(id: $threadID) {
    ... on PullRequestReviewThread {
		comments(first: $pageSize, after: $cursor) {
		  totalCount
        nodes {
          id
		  fullDatabaseId
          url
          author { login type: __typename }
          authorAssociation
          body
          createdAt
          updatedAt
          path
          line
          originalLine
          diffHunk
          outdated
          commit { oid }
          originalCommit { oid }
          pullRequestReview { id }
        }
        pageInfo { hasNextPage endCursor }
      }
    }
  }
}`
