package client

import (
	"net/url"

	"github.com/vaibhavkaul/lasagna/internal/work"
)

// ReposForWork lists shared checkouts available to this work's lead.
func (c *Client) ReposForWork(id string) ([]work.RepoRef, error) {
	var repos []work.RepoRef
	err := c.do("GET", "/repos?"+url.Values{"work": {id}}.Encode(), nil, &repos)
	return repos, err
}
