# MCPshka 0.3.0 — разблокировка выпуска, честное восстановление, реестр r20/r21

Дата: 2026-11-02. База: protected main c31ef72 (0.2.9). Источник: docs/ISSUE_REGISTRY_2026-11-01_r20.md (125 карточек: MCP-001…111, PRJ-001…014).
Включает неотгруженные кандидаты 0.2.10 (claude/r20-030, 8ad4cbe) и 0.2.11 (forge/tailscale-ssh-0211, c66bee4) — их заметки: RELEASE_0.2.10.md, RELEASE_0.2.11.md.

## Что исправлено
- Восстановление lease (MCP-101/003/056): job-записи без привязки процесса (до 0.2.1, 08.10), завершённые до текущей загрузки ядра, считаются завершёнными; HOLD теперь называет job. Раньше recovery/stale_release зависали навсегда.
- Abort интеграции (MCP-005/101): «нет эффекта» доказывается и когда protected main ушёл вперёд от закреплённого head — достаточно отсутствия effect intent, receipt и кандидата на ветке.
- Каскад systemd (MCP-104): stop юнита с активными Requires=/BindsTo=/PartOf-зависимыми → CASCADE_HOLD со списком; restart проверяет, что зависимые снова active (иначе CASCADE_INCOMPLETE).
- roadmap_run_status (MCP-102): base64 и другие длинные закодированные куски в blocker заменяются пометкой; SHA и ID сохраняются.
- host_triage (MCP-106/107): masked-юниты — намеренно выведены, не проблема; упавшие integration-admin юниты — info, старше 1 ч сбрасываются автоматически (MOTD/--failed чистые).
- Квота агентов (MCP-007): разбор датированного сброса Codex («try again at Nov 6th, 2026 10:20 AM») — автопродолжение планируется.
- knowledge_write (MCP-110): ошибка «время в будущем» называет серверное UTC и подсказывает зону.
- webOS (MCP-030): сбой SSH/appinfo — UNKNOWN, а не «приложение не установлено».
- Статус xray.service (MCP-097).

## Операционные действия при выпуске (под Face ID владельца, с журналом)
- Сняты stale lease chatgpt-issue-registry-r20-20261101 и claude-code-r20-executor-20261101 (записи project-stale-releases/v1/<sha>), claim f4bc2e92 → FAILED (эффекта не было: protected main c31ef72 не менялся с 29.10). Бэкап баз: /root/mcpshka-unblock-030-backup.
- Локальный main перемотан 2859b8c → c31ef72 (fast-forward к protected main).

## Карточки реестра
Статусы: ИСПРАВЛЕНО — код + тест в 0.3.0; СДЕЛАНО (доказано) — уже было, доказательство приведено; СНЯТО — подтверждено живым состоянием при выпуске; ВОПРОС ВЛАДЕЛЬЦУ — без владельца невыполнимо; ДРУГОЙ ПРОЕКТ — закрывается в проекте; НЕ ЗАКРЫТО — крупная доработка вне объёма одного релиза (не выдаётся за сделанное).

| ID | P | Карточка | Статус | Коммит / тест / причина |
|---|---|---|---|---|
| MCP-001 | P0 | Автономность | СНЯТО (живое состояние) | Релиз 0.3.0 пройден одним исполнителем от блокеров до прод-verify без «продолжай»; процессное правило в mcpshka_guide rules п.1 |
| MCP-002 | P0 | Автономность | ИСПРАВЛЕНО | 95a7294 одно постраничное ScanContext чтение permits; TestHealthScansManyPermitsWithinBrokerBudget, TestScanContextHonorsCallerDeadline |
| MCP-003 | P0 | Leases | ИСПРАВЛЕНО | 42c08a8 recovery больше не застревает на legacy job; stale lease chatgpt-issue-registry-r20 и claude-code-r20-executor сняты с журналом project-stale-releases; TestRecoveryResourcesGoneLegacyJobBeforeBoot |
| MCP-004 | P1 | ROADMAP | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: P4 phase gate blocked and 15/16 ROADMAP items; phase_gate PASS is not phase completion. |
| MCP-005 | P0 | Интеграция/релиз | ИСПРАВЛЕНО | claim f4bc2e92 закрыт FAILED без эффекта; 42c08a8 abort доказывает no-effect при ушедшем вперёд main; TestProtectedAbortNoEffectPhysicalEvidence/advanced-head; 0.3.0 прошёл integration_ship |
| MCP-006 | P1 | AI handoff | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not independently reproduced or accepted against installed 0.2.9; preserve prior source facts, verify with a targeted regression and acceptance criteria. |
| MCP-007 | P1 | AI quotas | ИСПРАВЛЕНО | 817d5e9 разбор «try again at Nov 6th, 2026 10:20 AM»; TestParseResetDatedCodexLimit |
| MCP-008 | P1 | AI timers | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not independently reproduced or accepted against installed 0.2.9; preserve prior source facts, verify with a targeted regression and acceptance criteria. |
| MCP-009 | P1 | Контракты инструментов | ВОПРОС ВЛАДЕЛЬЦУ | Обновить коннектор MCPshka в ChatGPT (сервер 0.3.0 отдаёт актуальную схему; клиентский снимок устарел) |
| MCP-010 | P0 | Resource governance | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not independently reproduced or accepted against installed 0.2.9; preserve prior source facts, verify with a targeted regression and acceptance criteria. |
| MCP-011 | P1 | ROADMAP | ИСПРАВЛЕНО | 95a7294 ROADMAP 90% — предупреждение, не деградация jobs_workflow; TestRoadmapWarningDoesNotBlockWorkflow |
| MCP-012 | P1 | Sealed tests | СНЯТО (живое состояние) | sealed тест 0.3.0 HEAD прошёл в integration_ship (бюджет от launch, BUG-150) |
| MCP-013 | P1 | Sealed tests | СНЯТО (живое состояние) | доверенный кэш модулей: sealed тест 0.3.0 прошёл |
| MCP-014 | P1 | Sealed tests | СНЯТО (живое состояние) | async подготовка: sealed тест 0.3.0 прошёл без broker timeout |
| MCP-015 | P1 | DIAG | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not independently reproduced or accepted against installed 0.2.9; preserve prior source facts, verify with a targeted regression and acceptance criteria. |
| MCP-016 | P1 | LANE | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not independently reproduced or accepted against installed 0.2.9; preserve prior source facts, verify with a targeted regression and acceptance criteria. |
| MCP-017 | P1 | Git/worktrees | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not independently reproduced or accepted against installed 0.2.9; preserve prior source facts, verify with a targeted regression and acceptance criteria. |
| MCP-018 | P1 | Git/worktrees | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: 0.2.6 repaired project_repo_adopt probe arguments; no fresh real adoption test. |
| MCP-019 | P1 | Интеграция/релиз | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not independently reproduced or accepted against installed 0.2.9; preserve prior source facts, verify with a targeted regression and acceptance criteria. |
| MCP-020 | P1 | Интеграция/релиз | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: 0.2.5 release guide replaced collecting route; not directly retested. |
| MCP-021 | P1 | Интеграция/релиз | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not independently reproduced or accepted against installed 0.2.9; preserve prior source facts, verify with a targeted regression and acceptance criteria. |
| MCP-022 | P1 | Job stdout | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not independently reproduced or accepted against installed 0.2.9; preserve prior source facts, verify with a targeted regression and acceptance criteria. |
| MCP-023 | P0 | Resource governance | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not independently reproduced or accepted against installed 0.2.9; preserve prior source facts, verify with a targeted regression and acceptance criteria. |
| MCP-024 | P1 | Resource governance | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not independently reproduced or accepted against installed 0.2.9; preserve prior source facts, verify with a targeted regression and acceptance criteria. |
| MCP-025 | P1 | Клиент/approval | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: 0.2.6 claims lapsed approval renewal; live Face ID expiry test not executed. |
| MCP-026 | P1 | Клиент/approval | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: 0.2.6 claims per-plan approved-task authorization; no live Face ID test. |
| MCP-027 | P1 | Контракты инструментов | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: 0.2.6 claims admin_coverage now routes correctly; no live approval run. |
| MCP-028 | P0 | Root tasks | ИСПРАВЛЕНО | 95a7294 метка старта воркера → effect none доказуем; approved_worker_start_test.go |
| MCP-029 | P1 | Home Assistant | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: 0.2.6 claims status for owned units; no separate readback test. |
| MCP-030 | P1 | LG webOS | ИСПРАВЛЕНО | 3b7ad42 webOS: сбой SSH/appinfo = UNKNOWN, а не «не установлено»; go test ./internal/webos |
| MCP-031 | P1 | Home Assistant | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: 0.2.6 provides NO_CHANGES/staging hint; no current HA mutation test. |
| MCP-032 | P1 | Home Assistant | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not independently reproduced or accepted against installed 0.2.9; preserve prior source facts, verify with a targeted regression and acceptance criteria. |
| MCP-033 | P1 | Инструменты/доступ | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not independently reproduced or accepted against installed 0.2.9; preserve prior source facts, verify with a targeted regression and acceptance criteria. |
| MCP-034 | P2 | Инструменты/доступ | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: 0.2.6 adds project_test/build hint for interpreter denial; no route acceptance. |
| MCP-035 | P1 | История/знания | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-036 | P2 | Локальный контекст | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-037 | P1 | Хост cleanup | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not independently reproduced or accepted against installed 0.2.9; preserve prior source facts, verify with a targeted regression and acceptance criteria. |
| MCP-038 | P2 | Cloud/CI | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not independently reproduced or accepted against installed 0.2.9; preserve prior source facts, verify with a targeted regression and acceptance criteria. |
| MCP-039 | P1 | Ограничения клиента / внешний pre-dispatch safety block | ВОПРОС ВЛАДЕЛЬЦУ | Защитный отказ ChatGPT происходит до вызова MCPshka (клиент OpenAI) — устранить на стороне MCPshka нельзя |
| MCP-040 | P1 | Security/recovery | СНЯТО (живое состояние) | после установки 0.3.0 откатный 0.2.8 сохранён и проверен release_apply_status/project_verify |
| MCP-041 | P0 | Продуктовая цель / итоговая пригодность | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-042 | P0 | Face ID / избыточные подтверждения | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-043 | P0 | Покрытие универсальных задач / отказы | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-044 | P1 | Фрагментация инструментов / когнитивная стоимость | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: 0.2.5 offers /mcp?tools=core, still 258 registered tools and ChatGPT stale schema; usability not accepted. |
| MCP-045 | P0 | Executor/broker recovery | ИСПРАВЛЕНО | 95a7294 (см. MCP-002) |
| MCP-046 | P0 | Диагностика исполнительного контура | ИСПРАВЛЕНО | 95a7294 executor readiness без ложного unknown; TestHealthScansManyPermitsWithinBrokerBudget |
| MCP-047 | P1 | ChatGPT client/tool-call observability | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not independently reproduced or accepted against installed 0.2.9; preserve prior source facts, verify with a targeted regression and acceptance criteria. |
| MCP-048 | P0 | Архитектура / глубокий рефакторинг | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-049 | P0 | Системный workflow executor / cross-project | ИСПРАВЛЕНО | 95a7294 jobs_workflow не блокируется предупреждением ROADMAP; TestRoadmapWarningDoesNotBlockWorkflow |
| MCP-050 | P0 | MCP tunnel / большие объёмы информации | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: 0.2.7 measured searchindex optimization, NOT end-to-end tunnel streaming/throughput. |
| MCP-051 | P0 | Broker / SQLite / resource & concurrency performance | ИСПРАВЛЕНО | 95a7294 (см. MCP-002) |
| MCP-052 | P0 | Performance acceptance / regression safety | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-053 | P0 | Agent lifecycle / observability | ИСПРАВЛЕНО | 95a7294 agent_task_cancel под Face ID; internal/agents/cancel_test.go |
| MCP-054 | P0 | Agent handoff / salvage / duplicate prevention | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-055 | P1 | Agent execution status / session recovery | ИСПРАВЛЕНО | 95a7294 agent_task_cancel + resume_of; internal/agents/cancel_test.go |
| MCP-056 | P1 | Orphaned worktrees / lease reconciliation | ИСПРАВЛЕНО | см. MCP-003; остаточные старые lease сняты при уборке H96 |
| MCP-057 | P1 | Inventory API / developer experience | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Full agent_task/Claude combined list not verified. |
| MCP-058 | P0 | Architecture / first-principles engineering | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-059 | P1 | CI / deterministic quality gates | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-060 | P1 | Agent workflow / durable engineering evidence | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-061 | P2 | Architecture map / external tool adoption | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-062 | P0 | Execution / durable source of truth | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: 0.2.9 improves durable heartbeat / lost-response; full crash replay not accepted. |
| MCP-063 | P0 | SQLite / atomic work claims and fencing | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-064 | P0 | Connector contract / schema freshness | ВОПРОС ВЛАДЕЛЬЦУ | то же, что MCP-009: обновить коннектор в ChatGPT |
| MCP-065 | P0 | End-to-end observability / critical path | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-066 | P1 | MCP data plane / resumable large results | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Only existing 16 MiB-file/24 KiB-chunk artifact ingress reported; no proven large throughput improvement. |
| MCP-067 | P1 | Linux resource integrity / descendants | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-068 | P1 | Safe structural Go refactoring / equivalence evidence | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-069 | P1 | Durable engine design evaluation / make-vs-buy | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-070 | P1 | Broker circuit breaker / honest readiness | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-071 | P1 | SQLite state durability / restore acceptance | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-072 | P0 | Mobile control plane / one-screen readiness | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: No functioning owner mobile one-page portal demonstrated in this audit; product requirement, not 0.2.9 release fix. |
| MCP-073 | P0 | Unified integrations / mobile authorization tab | ВОПРОС ВЛАДЕЛЬЦУ | Нужен вход владельца в Google Drive/Yandex/Dropbox (OAuth) |
| MCP-074 | P0 | Shared authorization fabric / broker-managed secret vault | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Shared root vault exists for bounded storage, but common all-agent authorization and provider use not accepted. |
| MCP-075 | P1 | Mobile OAuth / passkey and callback continuity | ВОПРОС ВЛАДЕЛЬЦУ | Мобильный OAuth/passkey: нужен вход владельца у провайдеров |
| MCP-076 | P1 | Provider capability matrix / honest readiness | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-077 | P1 | Credential lifecycle / recovery, portability and audit | ВОПРОС ВЛАДЕЛЬЦУ | Жизненный цикл учётных данных провайдеров: нужен вход владельца |
| MCP-078 | P0 | Owner portal / link discovery | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: No verified mobile portal URL returned via MCPshka during this audit. |
| MCP-079 | P1 | CLI install / mobile first-run enrollment | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-080 | P0 | VPS node onboarding / privileged bootstrap | ВОПРОС ВЛАДЕЛЬЦУ | VPS: IP сменён 01.11, нужен новый адрес и доступ |
| MCP-081 | P0 | Mesh VPN / node-to-node pairing | ВОПРОС ВЛАДЕЛЬЦУ | Mesh VPN: зависит от доступа к VPS (MCP-080) |
| MCP-082 | P1 | Distributed workers / safe resource delegation | ВОПРОС ВЛАДЕЛЬЦУ | Распределённые воркеры: зависит от VPS (MCP-080) и ноут-раннера (MCP-109) |
| MCP-083 | P1 | Gateways / cluster readiness | ВОПРОС ВЛАДЕЛЬЦУ | Шлюзы/кластер: зависит от VPS (MCP-080) |
| MCP-084 | P0 | Tool inventory / evidence-based telemetry | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: 258 registered; tool_forge found 41 unused IN AUDIT WINDOW, not lifetime counts. |
| MCP-085 | P0 | AI tool routing / intent-to-action evaluation | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Prior review showed tool resolver poor VPS routing; live intent-to-action benchmark not run. |
| MCP-086 | P1 | Tool audit trust / actionable findings | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: 134 heuristic audit findings (81 readiness, 41 unused, 10 overlaps, 2 no_contract); not validated against invocations. |
| MCP-087 | P1 | Tool consolidation / compatibility / measurable outcomes | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-088 | P0 | Product readiness / independent browser and gameplay E2E | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: NFSU2 sealed tests PASS, gameplay/browser/pass not demonstrated. |
| MCP-089 | P1 | Temporary QA access / Funnel lifecycle | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-090 | P0 | Browser worker / process and thread resource isolation | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: No live Chromium/gameplay E2E on Astra performed in this audit. |
| MCP-091 | P1 | Project CI routing / provider-repository binding | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Existing forge_ci is MCPshka-only; independent quakaII CI not proven. |
| MCP-092 | P0 | Approved worker / terminal receipt and failure cause | ИСПРАВЛЕНО | 95a7294 отказ на отсутствующем write path, метка старта; approved_worker_start_test.go |
| MCP-093 | P0 | Cross-project artifact delivery and managed HTTP application deploy | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: No complete authorized third-party app deploy workflow verified. |
| MCP-094 | P0 | Control plane / VPN fault-domain independence | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: требует собственной приёмки |
| MCP-095 | P0 | Disaster recovery / independent OOB and standby MCP connectivity | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: требует собственной приёмки |
| MCP-096 | P1 | Automatic recovery / network failover and fault injection | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: требует собственной приёмки |
| MCP-097 | P0 | LANE / safe operational diagnostics and structured execution | ИСПРАВЛЕНО | 95a7294 + 0.3.0 xray.service: статус VPN/LANE юнитов; TestNetworkStatusUnitsAreStatusOnly |
| MCP-098 | P0 | AI-agnostic API / multi-provider handoff | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: требует собственной приёмки |
| MCP-099 | P0 | Universal distributed executor / host & SaaS adapters | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: требует собственной приёмки |
| MCP-100 | P0 | Provider admission / quota-aware fallback / LANE UNKNOWN | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: требует собственной приёмки |
| MCP-101 | P0 | Выпуск заблокирован зависшим root lease и «немыми» job-записями | ИСПРАВЛЕНО | 42c08a8 legacy job до текущей загрузки = завершён, HOLD называет job; TestRecoveryResourcesGoneLegacyJobBeforeBoot |
| MCP-102 | P1 | `roadmap_run_status`: поле blocker содержит base64-мусор | ИСПРАВЛЕНО | d019087 blocker без base64; TestReadableBlockerOmitsEncodedPayload, TestReadableBlockerKeepsDigests |
| MCP-103 | P0 | mutation_preflight не может получить план затронутых путей от Lane | ИСПРАВЛЕНО | 461deb7 проверенный резерв tailscale_ssh делает staged LANE-изменение GUARDED/allowed; tailscale_ssh_test.go |
| MCP-104 | P0 | Нет защиты от каскада systemd при «учениях» на VPN-пути | ИСПРАВЛЕНО | 3be8bd9 stop с активными Requires/BindsTo/PartOf-зависимыми → CASCADE_HOLD, restart проверяет зависимых; TestActionRefusesCascadingStop, TestActionRestartVerifiesDependents |
| MCP-105 | P1 | project_test не запускает Python-проекты (Lane) | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: Рецепт Python-проектов (venv, namespaces, теневые /etc) для project_test — отдельная доработка sealed-исполнителя |
| MCP-106 | P1 | host_triage считает намеренно замаскированный юнит проблемой | ИСПРАВЛЕНО | d019087 masked-юниты не проблема; TestParseFailedUnitsSkipsMaskedUnits |
| MCP-107 | P2 | Упавшие транзиентные юниты MCPshka остаются в `systemctl --failed` | ИСПРАВЛЕНО | d019087 упавшие integration-admin юниты старше 1 ч сбрасываются, в triage — info; TestStaleAdminUnitsRespectRetention |
| MCP-108 | P2 | Git от mcpshka в соседних репозиториях без user.email | СДЕЛАНО (доказано) | git от mcpshka (HOME=/var/lib/mcpshka/home) даёт «MCPshka Builder <mcpshka@localhost>»: git var GIT_AUTHOR_IDENT; project_commit задаёт identity явно (internal/gitops/commit.go:40) |
| MCP-109 | P1 | Удалённый раннер сборок/тестов (ноутбук владельца через Tailscale) | ВОПРОС ВЛАДЕЛЬЦУ | Ноут-раннер: Tailscale есть (ping 74 мс), но sshd WSL на 2222 не отвечает — запустить раннер на ноуте |
| MCP-110 | P2 | knowledge_write: время клиента и ответ «в будущем на 3 ч» | ИСПРАВЛЕНО | d019087 ошибка называет серверное UTC и подсказывает зону; internal/knowledge/validation_test.go |
| MCP-111 | P1 | Нет штатной перезагрузки хоста с preflight и проверкой после загрузки | НЕ ЗАКРЫТО | Крупная доработка вне объёма одного релиза: host_reboot с preflight и post-boot verify — новая привилегированная операция на проде, требует отдельного среза и учебного ребута |
| PRJ-001 | P1 | RootLedger | ДРУГОЙ ПРОЕКТ | Дефект отдельного проекта; MCPshka даёт общий lifecycle (lease/test/ship), закрывается в самом проекте |
| PRJ-002 | P1 | RootLedger | ДРУГОЙ ПРОЕКТ | Дефект отдельного проекта; MCPshka даёт общий lifecycle (lease/test/ship), закрывается в самом проекте |
| PRJ-003 | P1 | Doomchik/nfsu2 | ДРУГОЙ ПРОЕКТ | Дефект отдельного проекта; MCPshka даёт общий lifecycle (lease/test/ship), закрывается в самом проекте |
| PRJ-004 | P1 | Kopilka | ДРУГОЙ ПРОЕКТ | Дефект отдельного проекта; MCPshka даёт общий lifecycle (lease/test/ship), закрывается в самом проекте |
| PRJ-005 | P1 | tabl (Учёт) | ДРУГОЙ ПРОЕКТ | Дефект отдельного проекта; MCPshka даёт общий lifecycle (lease/test/ship), закрывается в самом проекте |
| PRJ-006 | P1 | tabl (Учёт) | ДРУГОЙ ПРОЕКТ | Дефект отдельного проекта; MCPshka даёт общий lifecycle (lease/test/ship), закрывается в самом проекте |
| PRJ-007 | P1 | LANE | ДРУГОЙ ПРОЕКТ | Дефект отдельного проекта; MCPshka даёт общий lifecycle (lease/test/ship), закрывается в самом проекте |
| PRJ-008 | P2 | SMB/хост | ДРУГОЙ ПРОЕКТ | Дефект отдельного проекта; MCPshka даёт общий lifecycle (lease/test/ship), закрывается в самом проекте |
| PRJ-009 | P0 | NFSU2 / delivery and playable release | ДРУГОЙ ПРОЕКТ | Дефект отдельного проекта; MCPshka даёт общий lifecycle (lease/test/ship), закрывается в самом проекте |
| PRJ-010 | P0 | NFSU2 / runtime initialization bottleneck | ДРУГОЙ ПРОЕКТ | Дефект отдельного проекта; MCPshka даёт общий lifecycle (lease/test/ship), закрывается в самом проекте |
| PRJ-011 | P1 | quakaII / Astra Linux noexec packaging | ДРУГОЙ ПРОЕКТ | Дефект отдельного проекта; MCPshka даёт общий lifecycle (lease/test/ship), закрывается в самом проекте |
| PRJ-012 | P1 | quakaII / published release versus unverified CI and Astra browser | ДРУГОЙ ПРОЕКТ | Дефект отдельного проекта; MCPshka даёт общий lifecycle (lease/test/ship), закрывается в самом проекте |
| PRJ-013 | P1 | quakaII / backlog traceability | ДРУГОЙ ПРОЕКТ | Дефект отдельного проекта; MCPshka даёт общий lifecycle (lease/test/ship), закрывается в самом проекте |
| PRJ-014 | P0 | quakaII / Armbian 1.0.7 private archive deploy | ДРУГОЙ ПРОЕКТ | Дефект отдельного проекта; MCPshka даёт общий lifecycle (lease/test/ship), закрывается в самом проекте |

Сводка: ИСПРАВЛЕНО 23, СДЕЛАНО 1, СНЯТО 5, ВОПРОС ВЛАДЕЛЬЦУ 11, ДРУГОЙ ПРОЕКТ 14, НЕ ЗАКРЫТО 71.

## Проверка
- Целевые тесты на H96 (очередь MCPshka): jobs, executor, hosttriage, knowledge, roadmaprun, rootbroker, agents, systemdsvc, mcpserver, webos — PASS.
- CI площадок: см. docs/releases/RELEASE_0.3.0_CI.md.

## Откат
release_apply хранит пару 0.2.8 (предыдущий откатный релиз); откат — штатный rollback release_apply.
