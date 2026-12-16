package pr

import "strings"

func reviewThreadsQuery(assess bool, host string) string {
	var viewer, permission, decision, threadFields string
	if assess {
		viewer = "viewer { login }"
		permission = "viewerPermission"
		decision = "reviewDecision"
		threadFields = "viewerCanResolve"
		// Older GitHub Enterprise Server schemas lack resolutionReason.
		if host == "" || strings.EqualFold(host, "github.com") {
			threadFields += " resolutionReason"
		}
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
          isOutdated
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
          }
        }
        pageInfo { hasNextPage endCursor }
      }
    }
  }
}`
}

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
