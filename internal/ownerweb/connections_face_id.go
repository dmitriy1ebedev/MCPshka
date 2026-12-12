package ownerweb

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"mcpshka/internal/approvallink"
)

type faceIDWindow struct {
	ID             string     `json:"id"`
	Owner          string     `json:"owner"`
	State          string     `json:"state"`
	GrantExpiresAt *time.Time `json:"grant_expires_at,omitempty"`
}

func (p *connPortal) faceIDAPI(ctx context.Context, w http.ResponseWriter, r *http.Request, action string) {
	closing := action == "close-face-id"
	if (closing && r.Method != http.MethodPost) || (!closing && r.Method != http.MethodGet) {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var request struct{ ID string }
	if closing {
		if err := ReadBody(r, &request); err != nil || request.ID == "" {
			jsonErr(w, "Укажите окно Face ID", http.StatusBadRequest)
			return
		}
	}
	raw, err := p.broker(ctx, "admin-session", "window")
	var window faceIDWindow
	if err != nil || json.Unmarshal(raw, &window) != nil {
		jsonErr(w, "Статус окна Face ID недоступен", http.StatusServiceUnavailable)
		return
	}
	if closing {
		if window.State != "active" || request.ID != window.ID {
			jsonErr(w, "Окно Face ID уже изменилось. Обновите статус", http.StatusConflict)
			return
		}
		if _, err := p.broker(ctx, "admin-session", "close", window.ID, window.Owner); err != nil {
			jsonErr(w, "Не удалось закрыть окно Face ID. "+err.Error(), http.StatusConflict)
			return
		}
		JSON(w, map[string]bool{"ok": true}, http.StatusOK)
		return
	}
	var pending []approvallink.AdminChallenge
	raw, err = p.broker(ctx, "admin-session", "pending")
	if err != nil || json.Unmarshal(raw, &pending) != nil {
		jsonErr(w, "Ожидающие подтверждения Face ID недоступны", http.StatusServiceUnavailable)
		return
	}
	JSON(w, map[string]any{"window": window, "pending": pending}, http.StatusOK)
}
