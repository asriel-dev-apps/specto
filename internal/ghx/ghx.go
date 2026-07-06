package ghx

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/asriel-dev-apps/specto/internal/actions"
	"github.com/cli/go-gh/v2/pkg/api"
)

type Client struct {
	graphQL graphQLClient
	rest    restClient
}

type graphQLClient interface {
	DoWithContext(context.Context, string, map[string]interface{}, interface{}) error
}

type restClient interface {
	RequestWithContext(context.Context, string, string, io.Reader) (*http.Response, error)
}

type PullRequest struct {
	Number      int
	Title       string
	Author      string
	UpdatedAt   int64
	Additions   int
	Deletions   int
	HeadRefOID  string
	IsDraft     bool
	ReviewState string
	CIState     string
}

func New() Client {
	return Client{}
}

func (c Client) ensure() (Client, error) {
	var err error
	if c.graphQL == nil {
		c.graphQL, err = api.DefaultGraphQLClient()
		if err != nil {
			return c, err
		}
	}
	if c.rest == nil {
		c.rest, err = api.DefaultRESTClient()
		if err != nil {
			return c, err
		}
	}
	return c, nil
}

func (c Client) OpenPullRequests(ctx context.Context, owner, name string) ([]PullRequest, error) {
	c, err := c.ensure()
	if err != nil {
		return nil, err
	}
	const query = `
query SpectoOpenPullRequests($owner: String!, $name: String!) {
  repository(owner: $owner, name: $name) {
    pullRequests(states: OPEN, first: 100, orderBy: {field: UPDATED_AT, direction: DESC}) {
      nodes {
        number
        title
        updatedAt
        additions
        deletions
        headRefOid
        isDraft
        reviewDecision
        author { login }
        statusCheckRollup { state }
      }
    }
  }
}`
	var resp struct {
		Repository struct {
			PullRequests struct {
				Nodes []struct {
					Number            int                     `json:"number"`
					Title             string                  `json:"title"`
					UpdatedAt         time.Time               `json:"updatedAt"`
					Additions         int                     `json:"additions"`
					Deletions         int                     `json:"deletions"`
					HeadRefOID        string                  `json:"headRefOid"`
					IsDraft           bool                    `json:"isDraft"`
					ReviewDecision    string                  `json:"reviewDecision"`
					Author            struct{ Login string }  `json:"author"`
					StatusCheckRollup *struct{ State string } `json:"statusCheckRollup"`
				} `json:"nodes"`
			} `json:"pullRequests"`
		} `json:"repository"`
	}
	vars := map[string]interface{}{"owner": owner, "name": name}
	if err := c.graphQL.DoWithContext(ctx, query, vars, &resp); err != nil {
		return nil, err
	}
	prs := make([]PullRequest, 0, len(resp.Repository.PullRequests.Nodes))
	for _, n := range resp.Repository.PullRequests.Nodes {
		ci := ""
		if n.StatusCheckRollup != nil {
			ci = normalizeCI(n.StatusCheckRollup.State)
		}
		prs = append(prs, PullRequest{
			Number:      n.Number,
			Title:       n.Title,
			Author:      n.Author.Login,
			UpdatedAt:   n.UpdatedAt.Unix(),
			Additions:   n.Additions,
			Deletions:   n.Deletions,
			HeadRefOID:  n.HeadRefOID,
			IsDraft:     n.IsDraft,
			ReviewState: normalizeReview(n.ReviewDecision),
			CIState:     ci,
		})
	}
	return prs, nil
}

func (c Client) PullRequestDiff(ctx context.Context, owner, name string, number int) (string, error) {
	c, err := c.ensure()
	if err != nil {
		return "", err
	}
	path := fmt.Sprintf("repos/%s/%s/pulls/%d", owner, name, number)
	resp, err := c.rest.RequestWithContext(ctx, http.MethodGet, path+".diff", nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", actions.DecodeErrorMessage(resp, body)
	}
	return string(body), nil
}

func (c Client) SubmitReview(ctx context.Context, owner, name string, number int, req actions.ReviewRequest) error {
	c, err := c.ensure()
	if err != nil {
		return err
	}
	body, err := actions.EncodeJSON(req)
	if err != nil {
		return err
	}
	path := fmt.Sprintf("repos/%s/%s/pulls/%d/reviews", owner, name, number)
	resp, err := c.rest.RequestWithContext(ctx, http.MethodPost, path, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return actions.DecodeErrorMessage(resp, respBody)
	}
	return nil
}

func (c Client) MergePullRequest(ctx context.Context, owner, name string, number int) error {
	c, err := c.ensure()
	if err != nil {
		return err
	}
	body, err := actions.EncodeJSON(map[string]string{"merge_method": "merge"})
	if err != nil {
		return err
	}
	path := fmt.Sprintf("repos/%s/%s/pulls/%d/merge", owner, name, number)
	resp, err := c.rest.RequestWithContext(ctx, http.MethodPut, path, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return actions.DecodeErrorMessage(resp, respBody)
	}
	return nil
}

func RefNumber(ref string) (int, error) {
	return strconv.Atoi(strings.TrimPrefix(ref, "#"))
}

func normalizeCI(s string) string {
	switch strings.ToUpper(s) {
	case "SUCCESS":
		return "SUCCESS"
	case "FAILURE", "ERROR":
		return "FAILURE"
	case "PENDING", "EXPECTED":
		return "PENDING"
	default:
		if s == "" {
			return ""
		}
		return "PENDING"
	}
}

func normalizeReview(s string) string {
	switch strings.ToUpper(s) {
	case "APPROVED":
		return "approved"
	case "CHANGES_REQUESTED":
		return "changes_requested"
	case "REVIEW_REQUIRED":
		return "open"
	case "":
		return "open"
	default:
		return strings.ToLower(s)
	}
}
