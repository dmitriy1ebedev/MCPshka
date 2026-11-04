# MCPshka 0.2.9 — независимый аудит перед общим релизом

**Дата проверки:** 30.10.2026, H96/Armbian, read-only MCPshka через живой MCP-туннель, дополнительная GitVerse CI observation через тот же control plane. Основа сравнения — пользовательский реестр r11, 107 карточек; статус каждого пункта дан ниже. Не проводились меняющие production операции, полноценный sealed тест текущего HEAD или фактическая проверка Astra/игрового устройства.

## Вердикт

**MCPshka 0.2.9 действительно установлена; пакет production controller+broker отвечает 0.2.9, previous 0.2.8 сохранён.** Однако сквозная автономность НЕ ПРИНЯТА: `health_snapshot=degraded`, `executor=unknown`, `jobs_workflow=degraded`, `roadmap_run` blocked, `phase_gate P4=BLOCKED`, source checkout dirty, client schema stale. Массовый rel-замысел на выходных должен стартовать с исправления способности исполнять/восстанавливать jobs, а не с ещё 107 параллельных задач.

### Подтверждённое техническое состояние

| Контроль | Текущее доказательство | Вывод |
|---|---|---|
| Production install | `release_apply_status(0.2.9)=INSTALLED`, unit `mcpshka-release-apply-029 success/inactive` | Версия установлена |
| Production verify | `project_verify(0.2.9)` installed `0.2.9`, rollback `0.2.8`, оба сервиса active, healthz/ready 200, DNS/HTTPS probes OK, `git_clean=false` | 9 проверок: только чистота source checkout FAIL; общий `ok=false` |
| Controller & broker | `health_snapshot broker 0.2.9 / controller 0.2.9` | Версии пары совпадают |
| Git identity | Current HEAD `c31ef720d8ef`, `main=2859b8c42dda`; branch `codex/bug150-029` and dirty `internal/webos/check.go` | Нет подтверждения, что текущая ветка/HEAD равны точному deploy source commit |
| Sealed acceptance | `phase_gate P4=BLOCKED`: dirty Git, no sealed test at `c31ef720`; ROADMAP P4 `15/16` | Нельзя считать P4 завершённой |
| Cloud CI | GitVerse `c31ef720...` status `observed_pass`, remote snapshot `401095da...`; `626c494...` status HOLD/no runs | Есть свидетельство облачного PASS для снимка, но не full release acceptance; требует tree/commit mapping |
| Executor | Permit scan: checked 78, overdue 1, pending 1, interrupted `context deadline exceeded` | Именно оркестрация остаётся ненадёжной |
| Workflow | `capability_preflight(roadmap_run)=blocked` by `jobs_workflow=degraded`; recent roadmap runs stopped | Нельзя давать новой версии 107 заданий на исполнение без unblock |
| Health | `host_triage healthy=true`, `health_snapshot degraded` | Хост исправен не значит исполнитель готов |
| Client | `client_catalog_status` openai-mcp stale, 257/258, missing `project_lease_resume` | Schema sync не закрыт |
| Tool quality | `tool_forge audit`: 134 heuristic flags: 81 no_readiness, 41 unused, 10 overlaps, 2 no_contract | Приоритизация аудита, но не основание удалять tools |
| Repository pressure | ROADMAP 251422/262144=95%; 15.35 GB свободно, memory available ~25–26% | Остановки сегодня не объясняются текущим дефицитом RAM/CPU |
| Agent/worktree | 2 older held/unverified writer leases; quakaII separate held/unverified lease | Нужна законная идентификационная сверка, не принудительный release |
| NFSU2 | P04 3/6, `phase_gate PASS`, sealed PASS on `a1fdb9a` | PASS гейта не равно working game/release |
| quakaII | Local checkout has `No commits yet on master`, untracked `gitverse_known_hosts`; owner lease unknown | Не доказано новое deploy/CI; не трогать чужие файлы |
| Cloud auth | drive/dropbox/yandex needs_owner_auth, icloud UNSUPPORTED | Веб-панель/единый OAuth не приняты |
| Network watch | host_diagnose found three `eth0 Link is Down` kernel messages; 8 SSH drop/timeout entries in 24h; connectivity probe now DNS/HTTPS PASS | Локальная интермиттирующая сеть: проверить LANE/DIAG; причина и связь с MCP timeout не доказаны |

### Что реально добавили релизы 0.2.5–0.2.9

- **0.2.5:** goal-based `roadmap_run`, resume_on_quota, compact `/mcp?tools=core`, улучшенный ответ FAILED unit. Наличие кода не снимает текущие stopped runs.
- **0.2.6:** обновление истёкших Face ID approval, root effect `applied/none/unknown`, webOS reachability first, service status own units, `project_repo_adopt` and module cache fixes; нужны реальные регрессионные испытания каждого пути.
- **0.2.7:** measured `searchindex.Search` benchmark 57.5→2.8 ms в узком тесте (не latency MCP-туннеля).
- **0.2.8:** асинхронная bounded подготовка sealed Go тестов вместо удержания broker RPC; отвергнут cancellation патч с регрессией обычного пути +41.7%.
- **0.2.9:** BUG-150 бюджет исполнения sealed tests, holder admission для `forge_ci`, authenticated UNKNOWN receipt handling, lost test admission, heartbeat/lease recovery, cancellation-aware SQLite init. После установки по-прежнему наблюдаются timeout permit scan и остановки workflow.

## Классификация 107 карточек

- **LIVE_OPEN: 15.** На 30.10 есть подтверждённый незакрытый симптом или непрошедший гейт; это не доказывает наличие всех исторических причин.
- **CODE_PRESENT_NO_ACCEPTANCE: 18.** Исправление описано в Git/release и доступно в 0.2.9 ancestry; необходим независимый целевой тест и сопоставление live binaries/commit.
- **NOT_ACCEPTED_FEATURE: 42.** Продуктовая возможность/архитектурная инициатива или требование без достаточных acceptance evidence в 0.2.9; не объявлять багом без репродукции.
- **HISTORICAL_RETEST: 18.** Исторический инцидент r11, текущий статус не установлен; требуется воспроизведение и/или gate.
- **PROJECT_SEPARATE: 14.** Отдельный проект/устройство; новая версия control plane не закрывает его автоматически.

**Замечание:** закрытие по строгому контракту (`DONE` с новой production-верификацией конкретного исправления, тестами и regression/rollback evidence) здесь ни для одного элемента не выставлено автоматически. Это не означает, что все 107 содержат ошибки: часть — стратегические функции, часть — баги других продуктов, часть — уже исправленные в исходниках без независимой проверки результата.

### Матрица по каждому пункту

| ID | P | Состояние аудита | Почему / следующий тест |
|---|---|---|---|
| MCP-001 | P0 | LIVE_OPEN | Latest roadmap runs are stopped; full end-to-end owner DONE still not observed. |
| MCP-002 | P0 | LIVE_OPEN | Latest runs stopped; live executor permit scan interrupted by deadline, despite heartbeat recovery code in 0.2.9. |
| MCP-003 | P0 | LIVE_OPEN | Two held/unverified leases for mcpshka-claude-197 and mcpshka-codex-186, zero jobs; do not forcibly release. |
| MCP-004 | P1 | HISTORICAL_RETEST | P4 phase gate blocked and 15/16 ROADMAP items; phase_gate PASS is not phase completion. |
| MCP-005 | P0 | CODE_PRESENT_NO_ACCEPTANCE | 0.2.9 includes forge receipt reconciliation, but integration queue pending=1; verify exact receipt before closure. |
| MCP-006 | P1 | HISTORICAL_RETEST | Not independently reproduced or accepted against installed 0.2.9; preserve prior source facts, verify with a targeted regression and acceptance criteria. |
| MCP-007 | P1 | CODE_PRESENT_NO_ACCEPTANCE | 0.2.5 RELEASE notes claim quota auto-resume (8 h, 3 continuations); current end-to-end quota recovery not retested. |
| MCP-008 | P1 | HISTORICAL_RETEST | Not independently reproduced or accepted against installed 0.2.9; preserve prior source facts, verify with a targeted regression and acceptance criteria. |
| MCP-009 | P1 | LIVE_OPEN | client_catalog_status: ChatGPT/openai-mcp stale 257/258, missing project_lease_resume. |
| MCP-010 | P0 | HISTORICAL_RETEST | Not independently reproduced or accepted against installed 0.2.9; preserve prior source facts, verify with a targeted regression and acceptance criteria. |
| MCP-011 | P1 | LIVE_OPEN | health_snapshot: ROADMAP 251422/262144 bytes (95%), jobs_workflow degraded. |
| MCP-012 | P1 | CODE_PRESENT_NO_ACCEPTANCE | 0.2.9 BUG-150 code preserves sealed execution budget; current HEAD has no exact-HEAD sealed PASS. |
| MCP-013 | P1 | CODE_PRESENT_NO_ACCEPTANCE | 0.2.6 bound trusted module cache; no isolated new acceptance on current HEAD. |
| MCP-014 | P1 | CODE_PRESENT_NO_ACCEPTANCE | 0.2.8 switched preparation to async detached worker; broker timeout in executor permit scan still exists. |
| MCP-015 | P1 | HISTORICAL_RETEST | Not independently reproduced or accepted against installed 0.2.9; preserve prior source facts, verify with a targeted regression and acceptance criteria. |
| MCP-016 | P1 | HISTORICAL_RETEST | Not independently reproduced or accepted against installed 0.2.9; preserve prior source facts, verify with a targeted regression and acceptance criteria. |
| MCP-017 | P1 | HISTORICAL_RETEST | Not independently reproduced or accepted against installed 0.2.9; preserve prior source facts, verify with a targeted regression and acceptance criteria. |
| MCP-018 | P1 | CODE_PRESENT_NO_ACCEPTANCE | 0.2.6 repaired project_repo_adopt probe arguments; no fresh real adoption test. |
| MCP-019 | P1 | HISTORICAL_RETEST | Not independently reproduced or accepted against installed 0.2.9; preserve prior source facts, verify with a targeted regression and acceptance criteria. |
| MCP-020 | P1 | CODE_PRESENT_NO_ACCEPTANCE | 0.2.5 release guide replaced collecting route; not directly retested. |
| MCP-021 | P1 | HISTORICAL_RETEST | Not independently reproduced or accepted against installed 0.2.9; preserve prior source facts, verify with a targeted regression and acceptance criteria. |
| MCP-022 | P1 | HISTORICAL_RETEST | Not independently reproduced or accepted against installed 0.2.9; preserve prior source facts, verify with a targeted regression and acceptance criteria. |
| MCP-023 | P0 | HISTORICAL_RETEST | Not independently reproduced or accepted against installed 0.2.9; preserve prior source facts, verify with a targeted regression and acceptance criteria. |
| MCP-024 | P1 | HISTORICAL_RETEST | Not independently reproduced or accepted against installed 0.2.9; preserve prior source facts, verify with a targeted regression and acceptance criteria. |
| MCP-025 | P1 | CODE_PRESENT_NO_ACCEPTANCE | 0.2.6 claims lapsed approval renewal; live Face ID expiry test not executed. |
| MCP-026 | P1 | CODE_PRESENT_NO_ACCEPTANCE | 0.2.6 claims per-plan approved-task authorization; no live Face ID test. |
| MCP-027 | P1 | CODE_PRESENT_NO_ACCEPTANCE | 0.2.6 claims admin_coverage now routes correctly; no live approval run. |
| MCP-028 | P0 | CODE_PRESENT_NO_ACCEPTANCE | 0.2.6 distinguishes applied/none/unknown effect; external effect reconcile acceptance unverified. |
| MCP-029 | P1 | CODE_PRESENT_NO_ACCEPTANCE | 0.2.6 claims status for owned units; no separate readback test. |
| MCP-030 | P1 | CODE_PRESENT_NO_ACCEPTANCE | 0.2.6 claims webOS preflight before approval; current WIP internal/webos/check.go belongs to unknown author and remains dirty. |
| MCP-031 | P1 | CODE_PRESENT_NO_ACCEPTANCE | 0.2.6 provides NO_CHANGES/staging hint; no current HA mutation test. |
| MCP-032 | P1 | HISTORICAL_RETEST | Not independently reproduced or accepted against installed 0.2.9; preserve prior source facts, verify with a targeted regression and acceptance criteria. |
| MCP-033 | P1 | HISTORICAL_RETEST | Not independently reproduced or accepted against installed 0.2.9; preserve prior source facts, verify with a targeted regression and acceptance criteria. |
| MCP-034 | P2 | CODE_PRESENT_NO_ACCEPTANCE | 0.2.6 adds project_test/build hint for interpreter denial; no route acceptance. |
| MCP-035 | P1 | NOT_ACCEPTED_FEATURE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-036 | P2 | NOT_ACCEPTED_FEATURE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-037 | P1 | HISTORICAL_RETEST | Not independently reproduced or accepted against installed 0.2.9; preserve prior source facts, verify with a targeted regression and acceptance criteria. |
| MCP-038 | P2 | HISTORICAL_RETEST | Not independently reproduced or accepted against installed 0.2.9; preserve prior source facts, verify with a targeted regression and acceptance criteria. |
| MCP-039 | P2 | HISTORICAL_RETEST | Not independently reproduced or accepted against installed 0.2.9; preserve prior source facts, verify with a targeted regression and acceptance criteria. |
| MCP-040 | P1 | CODE_PRESENT_NO_ACCEPTANCE | Rollback binary 0.2.8 exists and release_apply status INSTALLED, but no controlled rollback drill this audit. |
| MCP-041 | P0 | NOT_ACCEPTED_FEATURE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-042 | P0 | NOT_ACCEPTED_FEATURE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-043 | P0 | NOT_ACCEPTED_FEATURE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-044 | P1 | CODE_PRESENT_NO_ACCEPTANCE | 0.2.5 offers /mcp?tools=core, still 258 registered tools and ChatGPT stale schema; usability not accepted. |
| MCP-045 | P0 | LIVE_OPEN | Executor permit scan 78 checked, 1 overdue, 1 pending, scan context deadline exceeded; old exact permits not reconciled. |
| MCP-046 | P0 | LIVE_OPEN | host_triage healthy=true yet health_snapshot state=degraded, jobs_workflow degraded, executor unknown. |
| MCP-047 | P1 | HISTORICAL_RETEST | Not independently reproduced or accepted against installed 0.2.9; preserve prior source facts, verify with a targeted regression and acceptance criteria. |
| MCP-048 | P0 | NOT_ACCEPTED_FEATURE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-049 | P0 | LIVE_OPEN | capability_preflight explicitly blocked roadmap_run on required degraded jobs_workflow; multiple runs stopped. |
| MCP-050 | P0 | NOT_ACCEPTED_FEATURE | 0.2.7 measured searchindex optimization, NOT end-to-end tunnel streaming/throughput. |
| MCP-051 | P0 | LIVE_OPEN | live permit scan still times out; H96 load/memory/disk normal now, so do not attribute to current pressure. |
| MCP-052 | P0 | NOT_ACCEPTED_FEATURE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-053 | P0 | LIVE_OPEN | Codex sessions and roadmap status visible separately; no proven unified cross-provider agent registry. |
| MCP-054 | P0 | NOT_ACCEPTED_FEATURE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-055 | P1 | NOT_ACCEPTED_FEATURE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-056 | P1 | LIVE_OPEN | Two old held writer leases still liveness unverified; coexist with quakaII stale lease. |
| MCP-057 | P1 | LIVE_OPEN | Full agent_task/Claude combined list not verified. |
| MCP-058 | P0 | NOT_ACCEPTED_FEATURE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-059 | P1 | NOT_ACCEPTED_FEATURE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-060 | P1 | NOT_ACCEPTED_FEATURE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-061 | P2 | NOT_ACCEPTED_FEATURE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-062 | P0 | CODE_PRESENT_NO_ACCEPTANCE | 0.2.9 improves durable heartbeat / lost-response; full crash replay not accepted. |
| MCP-063 | P0 | NOT_ACCEPTED_FEATURE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-064 | P0 | LIVE_OPEN | CLIENT_SCHEMA_STALE remains for openai-mcp; provider schema version mismatch. |
| MCP-065 | P0 | NOT_ACCEPTED_FEATURE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-066 | P1 | NOT_ACCEPTED_FEATURE | Only existing 16 MiB-file/24 KiB-chunk artifact ingress reported; no proven large throughput improvement. |
| MCP-067 | P1 | NOT_ACCEPTED_FEATURE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-068 | P1 | NOT_ACCEPTED_FEATURE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-069 | P1 | NOT_ACCEPTED_FEATURE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-070 | P1 | NOT_ACCEPTED_FEATURE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-071 | P1 | NOT_ACCEPTED_FEATURE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-072 | P0 | NOT_ACCEPTED_FEATURE | No functioning owner mobile one-page portal demonstrated in this audit; product requirement, not 0.2.9 release fix. |
| MCP-073 | P0 | NOT_ACCEPTED_FEATURE | Drive/Yandex/Dropbox need owner auth; iCloud unsupported. Other provider login not audited. |
| MCP-074 | P0 | NOT_ACCEPTED_FEATURE | Shared root vault exists for bounded storage, but common all-agent authorization and provider use not accepted. |
| MCP-075 | P1 | NOT_ACCEPTED_FEATURE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-076 | P1 | NOT_ACCEPTED_FEATURE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-077 | P1 | NOT_ACCEPTED_FEATURE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-078 | P0 | NOT_ACCEPTED_FEATURE | No verified mobile portal URL returned via MCPshka during this audit. |
| MCP-079 | P1 | NOT_ACCEPTED_FEATURE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-080 | P0 | NOT_ACCEPTED_FEATURE | MCPshka can probe existing VPS; no verified one-click VPS enrollment/mesh. |
| MCP-081 | P0 | NOT_ACCEPTED_FEATURE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-082 | P1 | NOT_ACCEPTED_FEATURE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-083 | P1 | NOT_ACCEPTED_FEATURE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-084 | P0 | LIVE_OPEN | 258 registered; tool_forge found 41 unused IN AUDIT WINDOW, not lifetime counts. |
| MCP-085 | P0 | NOT_ACCEPTED_FEATURE | Prior review showed tool resolver poor VPS routing; live intent-to-action benchmark not run. |
| MCP-086 | P1 | LIVE_OPEN | 134 heuristic audit findings (81 readiness, 41 unused, 10 overlaps, 2 no_contract); not validated against invocations. |
| MCP-087 | P1 | NOT_ACCEPTED_FEATURE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-088 | P0 | NOT_ACCEPTED_FEATURE | NFSU2 sealed tests PASS, gameplay/browser/pass not demonstrated. |
| MCP-089 | P1 | NOT_ACCEPTED_FEATURE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| MCP-090 | P0 | NOT_ACCEPTED_FEATURE | No live Chromium/gameplay E2E on Astra performed in this audit. |
| MCP-091 | P1 | NOT_ACCEPTED_FEATURE | Existing forge_ci is MCPshka-only; independent quakaII CI not proven. |
| MCP-092 | P0 | NOT_ACCEPTED_FEATURE | Prior quakaII worker ended without result; no fresh worker reproduction, no verified root-cause. |
| MCP-093 | P0 | NOT_ACCEPTED_FEATURE | No complete authorized third-party app deploy workflow verified. |
| PRJ-001 | P1 | PROJECT_SEPARATE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| PRJ-002 | P1 | PROJECT_SEPARATE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| PRJ-003 | P1 | PROJECT_SEPARATE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| PRJ-004 | P1 | PROJECT_SEPARATE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| PRJ-005 | P1 | PROJECT_SEPARATE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| PRJ-006 | P1 | PROJECT_SEPARATE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| PRJ-007 | P1 | PROJECT_SEPARATE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| PRJ-008 | P2 | PROJECT_SEPARATE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| PRJ-009 | P0 | PROJECT_SEPARATE | NFSU2 P04 3/6; phase_gate PASS and sealed test PASS on a1fdb9a, but no verified working release. |
| PRJ-010 | P0 | PROJECT_SEPARATE | 73 s SPEED2.EXE historical observation; runtime not rerun. |
| PRJ-011 | P1 | PROJECT_SEPARATE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| PRJ-012 | P1 | PROJECT_SEPARATE | Published 1.0.7 historical report not disproved; CI/Astra target smoke not verified. |
| PRJ-013 | P1 | PROJECT_SEPARATE | Not demonstrated as complete against deployed 0.2.9; requires its own acceptance evidence. |
| PRJ-014 | P0 | PROJECT_SEPARATE | quakaII local repo reports No commits yet on master, untracked gitverse_known_hosts and held/unverified lease, NOT proof remote app absent; needs live device readback. |

## Что разработчику закрывать в первую очередь

1. **Release truth & source authority.** Проверить установленный controller/broker SHA, commit/tree основной защиты и целостность rollback 0.2.8; сохранить чужой webOS WIP. Свести `main`, кандидат `c31ef720` и GitVerse immutable snapshot через review/receipts. Никаких слепых rebase/force-push/нового deploy по факту одного HTTP 200.
2. **Разблокировать executor прежде остальных 107.** Адресно разбирать pending/overdue permit и `context deadline exceeded`; установить виновника (SQLite копроцесс, broker budget, deadlock, auth, unit). Выяснить состояние старых операций по оригинальному op_id/receipt; ни отмены, ни новое выполнение неизвестного эффекта без evidence. Исправить связь `host_triage`/`health_snapshot`/`capability_preflight`.
3. **Обеспечить crash-safe end-to-end.** Одно поручение → typed workflow → bounded job → checkpoints/leases/receipts → full sealed → cloud CI → protected integration → paired build/deploy → version/hash verification и rollback. E2E chaos: потеря ответа до/после эффекта, 503/504 туннеля, stale lease, reboot, quota, cancelled SQL init; zero duplicated side effects.
4. **Проверить точную версию в клиенте.** Refresh ChatGPT tool schema; assert 258/258, actual `project_lease_resume` callable, compare schema auth and read-only probes across Claude/Codex/ChatGPT. Уменьшить число видимых низкоуровневых инструментов через проверенные composites вместо просто удаления.
5. **Снять технический долг ROADMAP и Git.** Безопасно архивировать закрытую историю с сохранением SHA, checkpoints и ссылок; не редактировать чужой WIP. Переиспользовать прошлые Codex/Claude результаты с equivalence proof. Каждый новый source HEAD требует свой sealed acceptance.
6. **Performance evidence.** Измерить локальный и удалённый MCP путь отдельными p50/p95/p99, TTFB, throughput для 1KiB/64KiB/1MiB/16MiB, cancellation CPU/RSS/PIDs, backpressure и деградацию под отказами. Только реальные улучшения с тестами безопасности.
7. **Внешние проекты как отдельные acceptance lanes.** NFSU2 требует gameplay/браузер/архив/доставку, quakaII — GitVerse mapping, Astra/Armbian deployment and version readback, LANE — диагностику линка. Не помечать их DONE после обновления MCPshka.
8. **Панель/VPS/OAuth и tool inventory.** Они в r11 преимущественно продуктовые инициативы и не помещаются «автоматически в 0.2.9». Планировать новый скоуп со специальными security gates; secrets never in shared agent context. Проверить 41 unused, 81 readiness, 10 overlaps как эвристики по 7/30-дневным реальным вызовам.

## Критерии единого следующего выпуска

Принимать выпуск только при **clean pinned source**, zero unowned writer collisions, no unreconciled dangerous UNKNOWN, exact HEAD full sealed PASS, reviewed CI immutable source tree mapping, protected integration+artifact pair, guarded apply with live/rollback hashes, production smoke incl tunnel, `roadmap_run` READY and a real interruption/recovery scenario. Зелёные `host_triage`, HTTP 200, тест одного пакета, `phase_gate PASS` или GitVerse `observed_pass` изолированно недостаточны.

**Ограничения проверки:** прод не изменялся; никаких Face ID/SSH/OAuth подтверждений не запрашивалось; отдельный полноценный нагрузочный/хаос-тест не запускался; зарубежные и частные CI/облачные платформы оценивались по MCPshka-источникам и GitVerse status для двух SHA, не через полный независимый git remote clone. Нет доказательства, что 107 пунктов можно реалистично закрыть одним безопасным выпуском.
