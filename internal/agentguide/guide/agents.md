
# Агенты MCPshka

- **Статус:** `agent_task_status id=<id>` (running / done / failed / quota с reset_at / interrupted). Прогресс проекта: `git -c safe.directory='*' -C /root/repos/<проект> log --oneline -8`, `roadmap_next path=/root/repos/<проект>`.
- **Брошенный lease** (агент убит лимитом или ребутом): `project_lease_status` → если heartbeat старше 2 ч (с 0.1.172 — 20 мин после загрузки) — `project_lease_admin_stale_preview` → `project_lease_admin_stale_release` с тем же планом. Моложе — ждать, не ломать.
- **Только с согласия владельца** (правило 12): предложи агента и жди «да», если он не назван в сообщении владельца.
- **Запуск:** `agent_task agent=codex|claude path=/root/repos/<проект> admin_session_id=<Face ID> prompt=…`. Выбор: Claude делит лимит с основной сессией — при своей тяжёлой работе брать Codex. Прерванную ребутом задачу продолжать `resume_of=<id>`.
- **Промпт агенту** (самодостаточный, ≤ 1 экрана): проект и путь; «сначала mcpshka_guide topic=rules и topic=roadmap»; что закрыто (последняя фаза с коммитом и PASS); текущая фаза и незакоммиченный WIP, если есть; критерий — `project_test` на чистом HEAD + `phase_gate PASS` + запись приёмки в ROADMAP по образцу прошлых фаз; затем следующие фазы при load < 6; стоп только на настоящем блокере; в конце отчёт.
- DIAG: фазы P01…, приёмка — блок «**Приёмка ГГГГ-ММ-ДД:**» под фазой.
