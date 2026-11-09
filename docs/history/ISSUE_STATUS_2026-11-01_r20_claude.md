# r20 — фактический статус после среза Claude Code (01.11.2026)

Источник: `docs/ISSUE_REGISTRY_2026-11-01_r20.md` (корневой репо, под lease ChatGPT — не изменялся).
Ветка `claude/r20-030` (worktree `/root/repos/mcpshka-claude-core`), кандидат **0.2.10** = `8ad4cbe` поверх прод-линии 0.2.9 (`c31ef72`).
Прод: **0.2.9** (не изменён). DONE ни по одному пункту не объявляется до CI → integration → release_apply → project_verify → rollback-проверки.

## Исправлено в кандидате (код + целевые тесты; НЕ в проде)

| ID | Причина (факт) | Исправление | Доказательство |
|---|---|---|---|
| MCP-045/046/051, MCP-002 (часть) | root-broker читал каждый permit отдельным `sqlite3` (нет coprocess у root): 97 записей > 4 с при load 12 → `executor=unknown` | один постраничный `ScanContext` в health и stale preview | `TestHealthScansManyPermitsWithinBrokerBudget`, `TestScanContextHonorsCallerDeadline`; job mvxdjb7r-5m PASS |
| MCP-049, MCP-011 (часть) | `jobs_workflow=degraded` только из-за ROADMAP 95% → блок `exec_start`/`project_run`/`roadmap_run` | предупреждение остаётся в данных, деградация только при превышении лимита | `TestRoadmapWarningDoesNotBlockWorkflow` |
| MCP-053/055, P0 «cancel» | не было штатной отмены `agent_task` | `agent_task_cancel` под Face ID: stop runner+attempt, `cancelled` только после наблюдаемого inactive, иначе UNKNOWN без изменений | `internal/agents/cancel_test.go`; job mvxdvcni-5n PASS |
| MCP-092, MCP-028 | `approved_task e3af7683`: systemd NAMESPACE 226 — `ReadWritePaths` на несуществующий каталог; воркер не стартовал, а статус давал effect=unknown | отказ на prepare/execute при отсутствующем write path; метка старта воркера → effect `none` доказуем | `approved_worker_start_test.go`; журнал unit `mcpshka-approved-e3af7683668046e3` 05:54:46 |
| MCP-097 (часть) | `service_status(openvpn@mandatory)` POLICY_DENIED | статус (без логов и действий) для `openvpn*`, `wg-quick@*`, `xray*`, `lane-*`, `laned`, `tailscaled` | `network_status_test.go` |
| (клиент) | `job_wait` ≥60 с теряет ответ по тайм-ауту MCP-клиента | одно ожидание ≤45 с | наблюдение 01.11: 60/90/120 с → timeout |

## Сверка UNKNOWN (без повторов)
- `approved_task e3af7683…`: postcondition проверен — каталог `/root/repos/lane-canary-lab-20261101` не существует, команда не запускалась (журнал 226/NAMESPACE). Фактический эффект: **none**. Повтор не выполнялся.
- `agent_task 1d2d642b261e0879`: не трогался; после релиза — `agent_task_cancel` как штатный reconcile.
- Зависший permit `3a6de2bb…` (overdue): превью отказано OWNER_BUSY (корневой lease ChatGPT).

## BLOCKED (внешнее)
- **Корневой lease** `/root/repos/mcpshka` у `chatgpt-issue-registry-r20-20261101` (с 05:03Z без heartbeat, `reconciliation_required`): блокирует `forge_ci`, integration, правку ROADMAP/реестра, stale-permit reconcile. Нужен Face ID владельца для штатного stale-release.
- **VPS** (MCP-080/081/082/083, standby tunnel r15): нет доступа после смены IP (владелец, 01.11).
- **OAuth провайдеров** (MCP-073/075/077): нужна авторизация владельца.
- **Схема ChatGPT** (MCP-009/064): обновить коннектор в ChatGPT может только владелец.

## Не начато / открыто в этом срезе
Все остальные пункты r20 (MCP-001, 003–008, 010, 012–027, 029–044, 047, 048, 050, 052, 054, 056–063, 065–072, 074, 076, 078, 079, 084–091, 093–096, 098–100; PRJ-001…014) сохраняют статус из матрицы r20. PRJ-* — отдельные проекты, релиз MCPshka их не закрывает.
