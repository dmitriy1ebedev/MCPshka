package gitprovider

import (
	"context"
	"errors"
)

// RequirePrivateCI fails closed on missing, public or contradictory visibility.
func (c *Client) RequirePrivateCI(ctx context.Context, route string) error {
	var info struct {
		Private    *bool  `json:"private"`
		Visibility string `json:"visibility"`
	}
	if err := c.ciJSON(ctx, "GET", route, nil, &info); err == nil {
		if info.Visibility == "private" && (info.Private == nil || *info.Private) ||
			info.Visibility == "" && info.Private != nil && *info.Private {
			return nil
		}
	}
	return errors.New("repository_not_private")
}
