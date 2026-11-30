package gitprovider

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	"mcpshka/internal/distributedci"
)

func ciLogHost(site Site, host string) bool {
	if site == GitVerse {
		return strings.HasSuffix(host, ".blob.core.windows.net") || host == "storage.yandexcloud.net" || strings.HasSuffix(host, ".storage.yandexcloud.net") || strings.HasSuffix(host, ".gitverse.ru")
	}
	return strings.HasSuffix(host, ".blob.core.windows.net") || strings.HasSuffix(host, ".actions.githubusercontent.com")
}

func (p *CIProvider) sourceCraftFailure(ctx context.Context, run, workflow, task, cube string) string {
	if run == "" || workflow == "" || task == "" || cube == "" {
		return ""
	}
	path := p.route() + "/cicd/logs/" + url.PathEscape(run) + "/" + url.PathEscape(workflow) + "/" + url.PathEscape(task) + "/" + url.PathEscape(cube)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var log strings.Builder
	for page := 1; page <= 8; page++ {
		var body struct {
			Logs         string `json:"logs"`
			PageComplete bool   `json:"page_complete"`
		}
		if err := p.Client.ciJSON(ctx, "GET", path+"?page="+strconv.Itoa(page), nil, &body); err != nil {
			break
		}
		log.WriteString(body.Logs)
		if failure := distributedci.LogFailure(log.String()); failure != "" {
			return failure
		}
		// A finished cube can still have later pages of stored logs.
		if !body.PageComplete {
			break
		}
	}
	return ""
}
