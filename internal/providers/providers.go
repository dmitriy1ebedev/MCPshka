// Package providers holds the owner's rules for external build and CI sites
// and a bounded live view of them. The rules live in MCPshka, not in any AI
// agent's memory: an adapter must ask Allow before it spends a site's quota.
package providers

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// Policy is one site's standing rule from the owner.
type Policy struct {
	Name        string `json:"name"`
	Role        string `json:"role"`
	FreeQuota   string `json:"free_quota"`
	PaidAllowed bool   `json:"paid_allowed"`
	Dispatch    string `json:"dispatch"`
	Rule        string `json:"rule"`
}

// Status is a policy with a bounded live probe.
type Status struct {
	Policy
	Reachable string `json:"reachable"` // yes, no, unknown
	Detail    string `json:"detail,omitempty"`
}

// Policies are the owner decisions recorded on 2026-10-21.
var Policies = []Policy{
	{Name: "github", Role: "основной CI и сборка ARM64-релиза", FreeQuota: "2000 мин Actions/мес (сброс 1-го числа)", PaidAllowed: false, Dispatch: "PR в main (черновики CI не запускают)", Rule: "карта не привязана — при нуле CI просто останавливается; переходить на gitverse/module"},
	{Name: "gitverse", Role: "второй CI: release-suite на неизменяемом снимке", FreeQuota: "по тарифу GitVerse", PaidAllowed: false, Dispatch: "forge_ci provider=gitverse mode=publish → forge_ci mode=status → integration_test_prepare evidence=gitverse", Rule: "доказательство принимается только для пересчитанного снимка точного дерева"},
	{Name: "moshub", Role: "третья независимая площадка CI", FreeQuota: "по тарифу MosHub", PaidAllowed: false, Dispatch: "forge_ci provider=moshub mode=publish/status (раннер без интернета: образ packaging/moshub/ci-image)", Rule: "SSH не доверяем: ключи хоста не совпадают с опубликованными"},
	{Name: "gigaide", Role: "разовые тяжёлые прогоны в облачном пространстве", FreeQuota: "~60 ч/нед бесплатно", PaidAllowed: false, Dispatch: "пространство запускает владелец в браузере; результат — через git GitVerse", Rule: "только бесплатная квота; платное запрещено владельцем — MCPshka откажет"},
	{Name: "vps", Role: "внешняя проверка доступности H96, лёгкие задачи", FreeQuota: "1 vCPU / 1 ГБ", PaidAllowed: false, Dispatch: "ssh mcpshka-build@195.133.66.248 (ключ MCPshka)", Rule: "не для тестов MCPshka (мало памяти)"},
	{Name: "h96", Role: "деплой, verify, изолированные тесты проектов", FreeQuota: "прод-хост", PaidAllowed: false, Dispatch: "project_test / integration evidence=module", Rule: "тяжёлое — по одному, с низким приоритетом"},
}

// ErrPaidForbidden is returned when a request would leave the free quota.
var ErrPaidForbidden = errors.New("owner forbids paid usage of this provider: HOLD")

// Usage is what an adapter knows before dispatching: remaining free units
// and whether the site would bill beyond them.
type Usage struct {
	FreeRemaining float64
	Needed        float64
}

// Allow is the single gate every dispatching adapter must pass.
func Allow(name string, u Usage) error {
	for _, p := range Policies {
		if p.Name != name {
			continue
		}
		if !p.PaidAllowed && (u.FreeRemaining <= 0 || u.Needed > u.FreeRemaining) {
			return fmt.Errorf("%w: %s free remaining %.1f, needed %.1f", ErrPaidForbidden, name, u.FreeRemaining, u.Needed)
		}
		return nil
	}
	return fmt.Errorf("unknown provider %q: HOLD", name)
}

type probe func(ctx context.Context) (string, string)

func httpProbe(url, header, tokenFile string) probe {
	return func(ctx context.Context) (string, string) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return "unknown", err.Error()
		}
		if tokenFile != "" {
			raw, err := os.ReadFile(tokenFile)
			if err != nil {
				return "unknown", "token unavailable to the service"
			}
			value := strings.TrimSpace(string(raw))
			if header == "Authorization" {
				value = "Bearer " + value
			}
			req.Header.Set(header, value)
		}
		if strings.Contains(url, "gitverse.ru") {
			req.Header.Set("Accept", "application/vnd.gitverse.object+json;version=1") // BUG-20261021-32
		}
		resp, err := (&http.Client{Timeout: 8 * time.Second}).Do(req)
		if err != nil {
			return "no", err.Error()
		}
		resp.Body.Close()
		if resp.StatusCode/100 == 2 {
			return "yes", fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return "no", fmt.Sprintf("HTTP %d", resp.StatusCode)
	}
}

func tcpProbe(addr string) probe {
	return func(ctx context.Context) (string, string) {
		d := net.Dialer{Timeout: 5 * time.Second}
		c, err := d.DialContext(ctx, "tcp", addr)
		if err != nil {
			return "no", err.Error()
		}
		c.Close()
		return "yes", "tcp " + addr
	}
}

var probes = map[string]probe{
	"gitverse": httpProbe("https://api.gitverse.ru/repos/dmitriy_1ebedev/mcpshka", "Authorization", "/var/lib/mcpshka/gitverse/api_token"),
	"moshub":   httpProbe("https://hub.mos.ru/api/v4/projects/87912", "PRIVATE-TOKEN", "/var/lib/mcpshka/moshub/api_token"),
	"github":   httpProbe("https://api.github.com/zen", "", ""),
	"vps":      tcpProbe("195.133.66.248:22"),
}

// Snapshot probes every reachable site concurrently within ctx.
func Snapshot(ctx context.Context) []Status {
	out := make([]Status, len(Policies))
	var wg sync.WaitGroup
	for i, p := range Policies {
		out[i] = Status{Policy: p, Reachable: "unknown"}
		pr, ok := probes[p.Name]
		if !ok {
			if p.Name == "h96" {
				out[i].Reachable = "yes"
			}
			continue
		}
		wg.Add(1)
		go func(i int, pr probe) {
			defer wg.Done()
			out[i].Reachable, out[i].Detail = pr(ctx)
		}(i, pr)
	}
	wg.Wait()
	return out
}
