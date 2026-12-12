package lanetools

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"regexp"
	"strings"
	"time"
)

type complaintClient struct {
	Name string `json:"name"`
	IP   string `json:"ip"`
	MAC  string `json:"mac"`
}

type channelChange struct {
	At    string   `json:"at"`
	Form  string   `json:"form"`
	State string   `json:"state"`
	Keys  []string `json:"keys"`
}

type routerEvent struct {
	RouterTime string `json:"router_time"`
	Kind       string `json:"kind"`
}

var routerEventPrefix = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2})\s+(WLAN|WIFI|WIRELESS|AP)\b`)
var wifiAction = regexp.MustCompile(`^(?:info|notice)\s+(?:\[[0-9]+\]\s+)?(?:(?:sta|station|client)\s+)?(disassoc(?:iated|iation)?|deauth(?:enticated|entication)?|disconnect(?:ed)?|assoc(?:iated|iation)?|connect(?:ed)?)\s+([0-9a-f]{2}(?:[:-][0-9a-f]{2}){5})(?:\s|$|[:,;])`)
var failedAction = regexp.MustCompile(`\b(failed|failure|refused|denied|trying|retry|not|cannot|timeout|pending)\b`)

func readComplaint(ctx context.Context, target string, read func(context.Context, Input) (json.RawMessage, error)) (json.RawMessage, error) {
	clients, clientErr := read(ctx, Input{Action: "router clients"})
	history, historyErr := read(ctx, Input{Action: "router history"})
	if clientErr != nil && historyErr != nil {
		return nil, errors.New("LANE_COMPLAINT_UNAVAILABLE: router reads failed")
	}
	return complaintEvidence(target, clients, history)
}

func complaintEvidence(target string, clientsRaw, historyRaw json.RawMessage) (json.RawMessage, error) {
	report := struct {
		OK            bool            `json:"ok"`
		Association   string          `json:"association"`
		RouterLog     string          `json:"router_log_state"`
		Events        []routerEvent   `json:"router_events"`
		ChannelState  string          `json:"channel_history_state"`
		HistoryTruncated bool            `json:"channel_history_truncated"`
		ChannelChanges []channelChange `json:"verified_channel_changes"`
	}{OK: true, Association: "UNKNOWN", RouterLog: "UNAVAILABLE", ChannelState: "UNAVAILABLE",
		Events: []routerEvent{}, ChannelChanges: []channelChange{}}

	queryMAC, _ := net.ParseMAC(target)
	queryIP := net.ParseIP(target)
	var clients struct {
		OK     bool              `json:"ok"`
		Result []complaintClient `json:"result"`
	}
	if json.Unmarshal(clientsRaw, &clients) == nil && clients.OK && clients.Result != nil {
		matches := []complaintClient{}
		for _, c := range clients.Result {
			address, _ := net.ParseMAC(c.MAC)
			if (queryMAC != nil && address != nil && queryMAC.String() == address.String()) ||
				(queryIP != nil && queryIP.Equal(net.ParseIP(c.IP))) ||
				(queryMAC == nil && queryIP == nil && strings.EqualFold(target, c.Name)) {
				matches = append(matches, c)
			}
		}
		switch len(matches) {
		case 0:
			report.Association = "NOT_OBSERVED"
		case 1:
			report.Association = "OBSERVED"
			queryMAC, _ = net.ParseMAC(matches[0].MAC)
		default:
			report.Association = "AMBIGUOUS"
			queryMAC = nil
		}
	}

	var history struct {
		OK        bool            `json:"ok"`
		Truncated bool            `json:"truncated"`
		LogState  string          `json:"router_log_state"`
		Lines     []string        `json:"router_log"`
		Result    []channelChange `json:"result"`
	}
	if json.Unmarshal(historyRaw, &history) == nil && history.OK {
		report.HistoryTruncated = history.Truncated
		if history.Result != nil {
			report.ChannelState = "NO_VERIFIED_CHANGES_IN_RETURNED_WINDOW"
			for _, event := range history.Result {
				if event.State != "VERIFIED" || !identifier.MatchString(event.Form) {
					continue
				}
				if _, err := time.Parse(time.RFC3339, event.At); err != nil {
					continue
				}
				for _, key := range event.Keys {
					if key == "channel" {
						event.Keys = []string{"channel"}
						report.ChannelChanges = append(report.ChannelChanges, event)
						report.ChannelState = "VERIFIED_CHANGES_OBSERVED"
						break
					}
				}
				if len(report.ChannelChanges) == 10 {
					break
				}
			}
		}
		if history.LogState == "OK" {
			report.RouterLog = "NO_DEVICE_EVENT_IN_RETURNED_WINDOW"
			if len(queryMAC) != 6 {
				report.RouterLog = "DEVICE_MAC_UNCONFIRMED"
			} else {
				for _, raw := range history.Lines {
					if event, ok := wifiEvent(raw, queryMAC.String()); ok {
						report.Events = append(report.Events, event)
						report.RouterLog = "DEVICE_EVENT_OBSERVED"
						if len(report.Events) == 8 {
							break
						}
					}
				}
			}
		}
	}
	return json.Marshal(report)
}

func wifiEvent(raw, mac string) (routerEvent, bool) {
	prefix := routerEventPrefix.FindStringSubmatch(raw)
	if prefix == nil || len(raw) > 1024 {
		return routerEvent{}, false
	}
	body := strings.ToLower(strings.TrimSpace(raw[len(prefix[0]):]))
	action := wifiAction.FindStringSubmatch(body)
	if action == nil || failedAction.MatchString(body) {
		return routerEvent{}, false
	}
	address, err := net.ParseMAC(action[2])
	if err != nil || address.String() != mac {
		return routerEvent{}, false
	}
	kind := "CONNECTED"
	if strings.HasPrefix(action[1], "dis") || strings.HasPrefix(action[1], "deauth") {
		kind = "DISCONNECTED"
	}
	return routerEvent{RouterTime: prefix[1], Kind: kind}, true
}
