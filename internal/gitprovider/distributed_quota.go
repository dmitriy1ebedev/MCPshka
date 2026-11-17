package gitprovider

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

func (c *Client) freeCIMinutes(ctx context.Context) (int, error) {
	var legacy struct {
		Included int `json:"included_minutes"`
		Used     int `json:"total_minutes_used"`
	}
	if e := c.ciJSON(ctx, "GET", "/users/dmitriy1ebedev/settings/billing/actions", nil, &legacy); e == nil && legacy.Included > 0 && legacy.Used >= 0 {
		return legacy.Included - legacy.Used, nil
	}
	now := time.Now().UTC()
	route := fmt.Sprintf("/users/dmitriy1ebedev/settings/billing/usage/summary?year=%d&month=%d&product=Actions", now.Year(), now.Month())
	var report struct {
		Items []struct {
			Product  string   `json:"product"`
			SKU      string   `json:"sku"`
			Unit     string   `json:"unitType"`
			Gross    *float64 `json:"grossQuantity"`
			Quantity *float64 `json:"quantity"`
		} `json:"usageItems"`
	}
	if e := c.ciJSON(ctx, "GET", route, nil, &report); e != nil || report.Items == nil {
		return 0, errors.New("GitHub free quota unavailable")
	}
	used := 0.0
	for _, item := range report.Items {
		if item.Product != "Actions" || item.Unit != "minutes" {
			continue
		}
		quantity := item.Gross
		if quantity == nil {
			quantity = item.Quantity
		}
		if quantity == nil || *quantity < 0 || math.IsInf(*quantity, 0) || math.IsNaN(*quantity) {
			return 0, errors.New("GitHub usage quantity invalid")
		}
		multiplier := 0.0
		switch strings.ReplaceAll(strings.ToLower(item.SKU), " ", "_") {
		case "actions_linux":
			multiplier = 1
		case "actions_windows":
			multiplier = 2
		case "actions_macos":
			multiplier = 10
		default:
			return 0, errors.New("GitHub Actions SKU outside free runner policy")
		}
		used += *quantity * multiplier
	}
	// shortcut: conservative 2000-minute personal free/pro floor, extend before using organization quotas or larger runners.
	if used > 2000 {
		return 0, nil
	}
	return 2000 - int(math.Ceil(used)), nil
}
