# MCPshka 0.9.6 — 2026-11-09

## Брошенный lease больше не держат чужие читатели (MCP-155, владелец 09.11: «критично для всех проектов»)
- Снятие зависшего lease (`project_lease_admin_stale_preview/release`) отказывало, если любой процесс держал открытым файл проекта. Desktop Commander с 05.11 держал прочитанные (и уже удалённые) файлы Lane → ChatGPT 8 часов каждый час писал «нужна админ-сессия».
- Теперь файл, открытый только на чтение, lease не держит (читатель не меняет проект). Держат по-прежнему: рабочая папка процесса внутри проекта, файлы на запись, открытые папки, отображённые в память файлы.
- Отказ называет системную службу-держателя и шаг: `service_restart <служба>`.
- `mission_report`: молчащий >30 мин держатель без заданий → «Project held by · … (silent …, no jobs)» и единственный шаг владельца (Face ID + stale_preview/stale_release) — вместо одинаковых ежечасных проверок.
- `mission_status`: остановленная работа без новостей >72 ч (прогоны roadmap_run 02–04.11) уходит в `archived`, а не держит каждую миссию в degraded.

## Файлы и CI
- `fs_write` в новую папку больше не падает на предпроверке `fs_stat` «resolve workdir» (MCP-156): несуществующие папки под разрешённым корнем — `missing`.
- `forge_ci path=`: подсказка «следующий шаг» — `forge_ci mode=status` (раньше — несуществующий `project_ci_status`).
- Публичный путь `/runner/*` в `packaging/tunnel/mcpshka-faceid.caddy` (на H96 открыт 09.11).

## DIAG traffic-route: жёсткие границы (MCP-153, блокер DIAG P34)
- Захват ≤300 с (было 900), один pcap под лимитом ядра RLIMIT_FSIZE 32 МиБ — без кольца `-C/-W`, ранние пакеты не перезаписываются; упор в лимит — `ended_by: byte_cap`.
- MAC клиента перепроверяется каждые 10 с: ответ с другого устройства → захват остановлен, `FAILED`, `target_identity_mismatch_during_capture`.
- Новый `traffic_route_cancel` (идемпотентный): воркер завершает захват сам; мёртвый или зависший — группы воркера/tcpdump/conntrack добиваются (проверка cmdline против повторного PID). Итог: `CANCELLED`, `ended_by`, `pcap_bytes`, квитанция `cleanup.all_stopped`. Брокер: форма `stop --run … --root … --json`.
- Тесты: `packaging/native/test_diag_traffic_route.py`, `TestDiagTrafficValidation`.
