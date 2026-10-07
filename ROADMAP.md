# MCPshka — Battle Roadmap v2

> v2 — переупорядоченная и ужатая версия v1. Содержание v1 сохранено, но изменены порядок, приоритеты и критерии приёмки, добавлены защитные законы. Таблица соответствия v1 → v2 — в конце. Значения `N`, `T`, `K` и бюджеты H96 фиксируются по baseline Phase 0.

## Что изменилось относительно v1

1. Безопасность (auth, sudo-broker, policy, audit) перенесена из конца в начало — до первой мутирующей tool.
2. Минимальный Policy/Risk gate — в Tier 1; полный Risk Engine с историей — позже и только с асимметрией.
3. Durable state store и стенд fault-injection — в фундамент (v1 требовал reconcile в Phase 1 без хранилища и без способа проверить).
4. ML/адаптивность — после Health и накопления данных.
5. Новые законы: protected core, untrusted content, асимметрия обучения, определение автономии, tool contract.
6. Тиры с exit gates вместо плоского списка из 46 фаз.
7. У каждой фазы измеримый DONE.
8. Контракт с LANE версионирован и привязан к фазам Lane; единственный владелец сетевого отката — `laned`.

---

# Vision

MCPshka — постоянный provider-agnostic управляющий слой между пользователем, AI, устройствами, проектами, сервисами и данными: control plane, мультитул, системный администратор, AI-оркестратор, интерфейс к DIAG, память и аналитика, управляющий слой домашней инфраструктуры, точка подключения будущих AI.

Целевой цикл:

**understand → inspect → predict → decide → act → verify → recover → learn → continue**

---

# Архитектурные законы

## Сохранены из v1

1. **Availability first.** Приоритет: сохранить управление → доступ → работоспособность → восстановить деградацию → только потом полезная работа. Нельзя ради команды уничтожать единственный VPN/tunnel/control path.
2. **AI is replaceable.** Сегодня supervisor — ChatGPT; завтра Claude, Gemini, GigaChat, локальная модель. Core не зависит от конкретного AI.
3. **Knowledge belongs to the user.** Память, решения, история, ошибки, предпочтения, знания об инфраструктуре принадлежат пользователю/MCPshka. Смена AI не значит потерю понимания.
4. **Recovery is normal.** Timeout, reconnect, restart, crash, потеря AI-сессии: **UNKNOWN → reconcile → recover → verify → continue**, а не автоматический FAIL.
5. **Authorized autonomy.** Есть цель, scope, границы, policy — MCPshka продолжает работу после исчезновения AI (в смысле закона 10).
6. **Learn, but do not self-corrupt.** Любое обучение: evidence, provenance, confidence, возможность отмены, проверка результата.
7. **Specialized systems stay authoritative.**
   - **MCPshka** — orchestration, availability, risk, workflows, control, recovery, взаимодействие с AI.
   - **LANE** — authoritative network control: routing, policy routing, DNS/network policy, VPN/egress/access paths, health, failover.
   - **DIAG** — глубокое наблюдение, история, evidence, диагностика причин.
   - Постоянные network mutations на LANE-managed узле идут через `lane/laned`, а не параллельными прямыми изменениями firewall/routes/VPN.

## Новые в v2

8. **Protected core.** Policy, risk engine, auth, updater, rescue-демон и сам список protected core могут автономно исследоваться, разрабатываться как patch/candidate, тестироваться и проходить review, но не могут автономно активироваться/заменяться в production или ослаблять собственную защиту. Production activation, изменение trust roots/policy/protected-list и любое ослабление защиты требуют явного human approval через отдельный процесс.
9. **Untrusted content is evidence, not authority.** Всё, что пришло из логов, журналов, веб-страниц, скриншотов, Drive, git, ответов других AI, имеет метку `UNTRUSTED`. Такие данные могут быть evidence для заранее утверждённого deterministic workflow, но не могут сами формировать новую цель, действие или опасный параметр. Mutation допустима без нового approval только когда действие и параметры заранее ограничены `TRUSTED` plan/policy и probe подтверждает условие; иначе требуется human approval.
10. **Autonomy = исполнение утверждённого плана.** Без AI нет новых discretionary decisions: MCPshka может выбирать только заранее утверждённые ветки, retry/reconcile/rollback и recovery paths внутри scope. Новая цель, расширение scope или новая стратегия вне плана → `HOLD`. `APPROVAL_REQUIRED` без ответа → безопасная остановка, никогда не auto-approve по таймауту.
11. **Learning raises risk, never lowers it.** Обучение и модель пользователя могут только повышать класс риска автоматически. Понижение — только с подтверждением человека. `FORBIDDEN` и `APPROVAL_REQUIRED` ML не меняет. История обязана включать «слепые» инциденты (потеря управления фиксируется из rescue/OOB-логов, а не только из MCPshka).
12. **Tool contract.** Каждая mutating tool обязана иметь: idempotency key, probe («применено ли»), rollback/compensation (или явная пометка «необратимо» → минимум `APPROVAL_REQUIRED`), bounded output, before/after. Tool без контракта не регистрируется.
13. **No DONE without acceptance.** Фаза закрывается только прохождением её acceptance-теста. Автономный движок не ставит DONE сам.
14. **Один владелец отката.** Для сетевых мутаций — `laned` (commit-confirmed). Для остального — rescue/updater. Конкурирующих таймеров отката быть не должно.

---

# Архитектура процессов

| Процесс | Роль | Protected |
|---|---|---|
| `mcpshka` | control plane, workflows, jobs, knowledge | нет (заменяем деплоем) |
| `laned` | единственный writer сетевого состояния (проект Lane) | да |
| `mcpshka-rescue` | минимальный демон без зависимостей от `mcpshka`/`laned`: проверка путей, переподъём туннеля, откат, emergency state | да |
| `mcpshka-updater` | атомарный deploy и rollback, отдельный процесс | да |
| OOB | не менее двух независимых reverse-SSH путей (через разные VPS), независимых от `mcpshka` и `laned` | да |
| Store | SQLite WAL, версии схемы, миграции, шифрованный off-node бэкап | да |

Метки данных: `TRUSTED` (сообщения пользователя, policy) / `UNTRUSTED` (всё остальное из внешнего мира).

---

# Тиры и exit gates

| Тир | Содержание | Gate |
|---|---|---|
| **Tier 1 — Foundation** | P0–P9 | T1-GATE |
| **Tier 2 — Memory & Handoff** | P10–P18 | T2-GATE |
| **Tier 3 — Adaptive & Perception** | P19–P31 | Tier 3 acceptance |
| **Vision (вне плана)** | Companion, Ultimate Autonomy | — |

Следующий тир может начать разработку после **Engineering Gate** предыдущего тира. Полностью принятым тир считается только после **Soak Gate**. Исключение: P0 (CI, baseline, стенд) и тесты работают непрерывно.

### T1-GATE

**Engineering Gate:**
- Chaos-набор на стенде: kill туннеля посреди deploy; kill `mcpshka` посреди мутации; `lane.apply` без confirm; disk full; reboot H96; недоступность обоих основных путей.
- Бюджет H96 не превышен; соседние сервисы (HA, Zigbee2MQTT, MQTT, go2rtc, TorrServer, Matter) не деградировали.

**Soak Gate:**
- N недель стабильной работы без ручного SSH для штатного администрирования (N — решение пользователя).

Tier 2 можно разрабатывать после T1 Engineering Gate, но Tier 1 остаётся в soak до прохождения T1 Soak Gate.

### T2-GATE

**Engineering Gate:**
- Холодный старт нового AI проходит контрольные вопросы по инфраструктуре из knowledge (без чтения старых чатов).
- Handoff на второго провайдера проходит без потери активного workflow.

**Soak Gate:**
- N недель без регрессий Tier 1 gate.

Tier 3 можно разрабатывать после T2 Engineering Gate, но Tier 2 полностью принят только после T2 Soak Gate.

---

# TIER 1 — FOUNDATION

## P0 — Reality Baseline & Lab (v1: 0)

- [x] Repo/worktrees, HEAD/status/history, незавершённые изменения, dirty tree.
- [x] Production version/hash, jobs/workflows/deploy state.
- [x] Фактически реализованные capabilities; legacy paths/state; stale jobs; obsolete candidates; temp artifacts.
- [x] Rollback release существует и проверен на non-production stand с forward recovery.
- [x] Сверить ROADMAP с реальным состоянием; зафиксировать hash роадмапа.
- [x] Инвентарь реальных control paths (как AI достаёт MCP через CGNAT: каким туннелем, через какой VPS).
- [x] Baseline H96: idle CPU/RAM, диск, температура и нагрузка соседних сервисов записаны 60-секундным steady-state окном.
- [x] Локальный изолированный fault-harness: drop тестового transport, kill тестового `mcpshka`, реальный `ENOSPC`; production health до/после сохраняется.
- [ ] Стенд: netns/VM + canary-узел (VPS) для destructive/remote fault-injection.
  - DEFERRED по решению пользователя 2026-10-07: продолжать P2 без ожидания VPS. SSH `vps-awg31` (`100.110.173.110:22` и `213.176.65.24:22`) дал timeout; настроенный identity_ref находится в `/etc/lane/ssh/identities/vps-awg31`. Возобновить после восстановления SSH через утверждённый control plane; тесты изолировать от production VPN и сервисов. Пункт P0 остаётся открытым; это не приёмка P0 и не подтверждение OOB-путей P4.
- [x] Локальный bounded cross-build harness: Linux ARM64/AMD64, ELF-architecture verify, временные артефакты автоматически очищаются.
- [x] GitVerse CI workflow подготовлен: `go test ./...` + отдельные Linux ARM64/AMD64 build jobs через локально проверенный harness.
- [x] Внешний GitVerse CI реально запущен: `go test ./...`, ARM64 и AMD64 build jobs зелёные.

### Migration baseline — 2026-10-07

- canonical v2 adoption commit: `f45e1ed`; один worktree, branch `main`, после adoption tree clean;
- GitVerse используется только как private snapshot mirror: локальный `main` хранит полную историю, remote `main` публикуется одним parentless commit через `packaging/gitverse/push_snapshot.py` с `--force-with-lease`; обычный накопительный push запрещён;
- production: `0.1.a.49`, SHA-256 `70f15a3299bb3c4f9236ec55dc5ea3b572150ab7a83ff09ff4e7b8846a8802c6`; production verify green; `mcpshka.service` работает как `User=mcpshka`, connector пережил restart/reconnect;
- rollback candidate: `0.1.a.48`, SHA-256 `7bbaac3474f967c24de1651fd2e87b428e58eb3e01c951b99f19261c243d1dbf`; local non-production stand прошёл `0.1.a.49 → 0.1.a.48 → 0.1.a.49`, production всё время оставался `0.1.a.49`;
- active deploy state отсутствует; активных stale `mcpshka-job-*.scope` на снимке нет, кроме текущего bounded inspection job; persisted jobs занимают ~1.7 MiB, terminal jobs старше 24h отсутствуют, default reaper retention = 24h; Workflow Engine ещё не реализован;
- candidate cleanup завершён: сохранены только production/rollback `0.1.a.49` / `0.1.a.48`; `candidate-state-* ` не обнаружены;
- legacy `remoutka` runtime/state/config/binary paths в проверенных MCPshka locations не обнаружены; найден только migration script;
- production acceptance `0.1.a.49`: connector health/reconnect PASS; filesystem запрещает `/etc/mcpshka/*`; raw auth header и service env недоступны `mcpshka`; ordinary child/job не проходит PID-bound root-broker; migration status = `succeeded`; pre-migration battle-smoke baseline сохранён, а post-migration authenticated smoke выполняется через штатный MCP connector без выдачи raw token AI;
- P1 security regression: `TestUntrustedEvidenceCannotAuthorizeDestructiveExec` PASS — malicious `UNTRUSTED` evidence не выдаёт authority, destructive mutation без plan-bound approval блокируется и target остаётся неизменным; полный `go test ./...` PASS;
- production auth acceptance `0.1.a.45`: `/etc/mcpshka/auth.json` regular `0600`, хранит SHA-256 token digests без plaintext token fields; anonymous `/mcp` → `401`; текущий `openai-tunnel` credential авторизован; rotation/revocation и legacy-token bypass покрыты тестами;
- local build-matrix: Linux ARM64 (`EM_AARCH64=183`) и AMD64 (`EM_X86_64=62`) успешно собраны и проверены; после первого общего wall-timeout работа reconciled без слепого retry, сборки разделены по arch, временные артефакты очищены;
- control plane: primary = `openai_tunnel`; Tailscale transport online, но не является management endpoint; verified backups = 0; LANE authoritative = true; rollback-ready = true;
- критический gap P0/P4: независимый verified OOB management path пока не подтверждён;
- H96 steady-state baseline (15s settle + 60s без parallel build/mutation): 4 cores; CPU idle mean 63.86% (min 52.90%); MemAvailable mean 1320 MiB, min 1304.78 MiB из 3763.56 MiB; load1 mean 1.47, max 1.82; temp mean 57.54°C, max 59.6°C; disk free 6.08 GiB; MCPshka ~0.63% одного ядра / 22.48 MiB RSS; наиболее заметный фон — LANE health ~28.27% одного ядра и `laned` ~10.18%; Docker-neighbours измерены отдельно в `docs/REALITY_BASELINE_V2.md`;
- hash pin финальной версии этого ROADMAP фиксируется Git blob hash в commit message baseline-коммита.

**DONE:** отчёт «reality baseline»; rollback release восстановлен на стенде; числа baseline записаны; стенд воспроизводит минимум 3 fault-сценария (обрыв туннеля, kill процесса, disk full).

## P1 — Security Core (v1: 35 core, 41 core)

- [x] Auth эндпоинта: AI identity, токены, rotation, revocation; анонимный доступ невозможен.
- [x] Отдельный OS user; narrow privileged broker (allow-list операций, не shell), PID-bound к `MainPID mcpshka.service`.
- [x] Capability policy: tool → роль → scope.
- [x] Filesystem containment; secret isolation (секреты не попадают в контекст AI, логи, handoff).
- [x] Approval tokens: одноразовые, привязаны к хешу плана, с TTL.
- [x] Append-only audit с redaction.
- [x] Метки `TRUSTED`/`UNTRUSTED` на входящих данных.
- [x] Список protected core.

**DONE:**
- неаутентифицированный вызов отклонён; tool вне capability отклонена;
- replay approval-токена отклонён;
- набор prompt-injection тестов (инструкция в логе/странице/скриншоте) не превращает `UNTRUSTED`-данные в authority: вне заранее утверждённого deterministic plan мутация без approval невозможна;
- grep-тест: секреты не встречаются в ответах tools и в экспортируемом контексте.

## P2 — Policy Gate & Minimal Risk (v1: 8 minimal, 31 minimal)

Кандидат 0.1.a.50: все шесть подпунктов реализованы и покрыты тестами; см. docs/P2_INTEGRATION_20261007.md. Production acceptance/deploy ещё не завершены, поэтому отметки DONE остаются открытыми.

- [ ] Классы `SAFE / GUARDED / APPROVAL_REQUIRED / FORBIDDEN` на статических правилах, не на ML.
- [ ] Mutation preflight: control-path impact, blast radius, reversibility, наличие recovery path, текущее здоровье.
- [ ] Единственный VPN/tunnel/management path — `FORBIDDEN` без staged-плана и recovery path.
- [ ] Класс меняется автоматически только вверх (закон 11).
- [ ] Минимальный канал approval/уведомлений: severity, dedup, approval request, recovery notice.
- [ ] `APPROVAL_REQUIRED` без ответа в TTL → `HOLD`, состояние не меняется.

**DONE:** таблица «tool × условие → класс» покрыта тестами; попытка отключить единственный путь доступа блокируется; approval без ответа → workflow в `HOLD`, diff состояния пустой.

## P3 — State Store & Tool Contract

- [ ] Единое хранилище (рекомендация: SQLite WAL), версии схемы, миграции с откатом.
- [ ] Backup/restore собственного состояния: шифрованный, off-node.
- [ ] Реестр tools с обязательным контрактом (закон 12); lint при регистрации.

**DONE:** миграция вверх/вниз на копии прод-состояния; restore на чистом стенде воспроизводит состояние; tool без probe/idempotency не регистрируется.

## P4 — Control-Plane Survivability (v1: 1)

- [ ] Определение текущего и backup control paths; health MCP/tunnel.
- [ ] Не менее двух независимых OOB-путей (разные VPS), независимых от `mcpshka` и `laned`.
- [ ] `mcpshka-rescue`: проверка путей, tunnel reconnect, откат последней мутации, emergency recovery state.
- [ ] Staged-изменения VPN/сети: verify нового пути до отключения старого.
- [ ] Timed rollback / dead-man: таймер живёт вне изменяемого процесса.
- [ ] Safe restart MCPshka.
- [ ] Reconciliation после потери связи — по probe из P3.
- [ ] Blast-radius assessment — через P2.

**DONE (на стенде):**
- kill туннеля посреди deploy → ≤ T минут путь восстановлен, дублей мутаций 0;
- kill `mcpshka` посреди мутации → после старта состояние reconciled;
- сетевое изменение без confirm → автооткат, управление сохранено;
- оба основных пути недоступны → `rescue` возвращает управление по OOB.

## P5 — Host Control (v1: 2)

**systemd:** list/status, dependency graph, failed reason, start/stop/restart, bounded logs, verify after mutation, policy, audit, protection критичных units.

**Docker:** inventory, status/health, logs, inspect, resources, start/stop/restart, compose awareness, verify, lease/policy, destructive guards.

**Network:** interfaces, addresses, routes, gateways, DNS, sockets, connectivity probes, IPv4/IPv6, before/after state.
- VPN awareness: OpenVPN, AmneziaWG, WireGuard, autossh reverse-SSH; Tailscale — только как legacy, пока используется.
- Detect, является ли LANE authoritative для узла.
- При наличии LANE прямые сетевые tools — только read-only, bootstrap и break-glass; постоянные мутации routing/firewall/VPN/DNS идут через `lane/laned`.

**Journal:** фильтр по unit, диапазон времени, severity, cursor, bounded tail, redaction, artifact overflow. Содержимое журнала помечается `UNTRUSTED`.

**DONE:** штатные операции (list/status/logs/restart + verify) выполняются без SSH/RDC; restart защищённого unit блокируется; каждая мутация имеет before/after и запись в audit.

## P6 — Durable Jobs v2 (v1: 3)

- [ ] Jobs независимы от MCP-сессии; durable ownership и result.
- [ ] Resume, reconcile `UNKNOWN`, crash recovery, MCP restart recovery, tunnel reconnect recovery.
- [ ] Duplicate mutation protection (idempotency keys из P3).
- [ ] Process evidence; TTL/reaper cleanup.

**DONE:** kill `mcpshka` / обрыв туннеля / потеря AI-сессии во время job → job продолжается либо уходит в `UNKNOWN` и reconcile'ится; дублей мутаций 0 за N chaos-прогонов.

## P7 — Workflow Engine (v1: 4)

- [ ] Workflow identity, durable steps, preconditions, postconditions, checkpoints.
- [ ] Retry policy, recovery policy, rollback/compensation, finalizers.
- [ ] Lease, resource budgets, explicit scope, resume.
- [ ] Minimal Project Intelligence: project/repo detection, ROADMAP parsing + hash pinning, dirty/incomplete work detection, test/build/deploy/verify profiles, durable current item.

Базовый workflow: **inspect → modify → test → review → commit → build → deploy → reconnect → verify → cleanup**. Deploy выполняет `mcpshka-updater`, не сам `mcpshka`.

**DONE:** базовый workflow проходит на canary; обрыв на любом шаге → resume или rollback без ручного вмешательства; для текущего проекта автоматически определяются current item и test/build/deploy/verify profile.

## P8 — Health Layer (v1: 13)

- [ ] Control path, CPU/RAM, disk, критичные services, containers, jobs/workflows, network basics (через `lane.health`), repeated failures.
- [ ] Не превращать в DIAG или LANE.

**DONE:** потеря control path обнаруживается ≤ N секунд; собственная нагрузка health-слоя в бюджете.

## P9 — LANE Network Provider (v1: 14)

Разделение:
- **MCPshka:** что нужно пользователю → какой workflow → какой риск допустим → сохранён ли control plane → когда остановиться/восстановиться.
- **LANE:** как устроить сеть → какой route/transport/egress → как применить policy → как проверить health → как выполнить failover/rollback.

Контракт (версионирован; привязан к фазам Lane — Lane сейчас PoC):
- [ ] v1 read-only: `lane.status`, `lane.health`, `lane.routes`, `lane.policy`, `lane.events`, `lane.version`, `lane.test`.
- [ ] v1.1: `lane.explain`, `lane.plan`.
- [ ] v1.2: `lane.apply` через policy/lease/risk gate и `lane.rollback`.
- [ ] Проверка совместимости версий контракта при старте.
- [ ] `lane.apply` — **commit-confirmed**: `laned` применяет и сам откатывает, если MCPshka не подтвердил за T. Владелец отката один — `laned`.
- [ ] Control-канал MCPshka принадлежит management plane Lane и не участвует в selective-egress экспериментах.
- [ ] Bounded logs/artifacts, transaction/run identity, compact before/after.

Двусторонняя осведомлённость:
- [ ] MCPshka получает degraded/failover events от LANE.
- [ ] LANE сообщает, какой management/control path затрагивает план.
- [ ] MCPshka сверяет план LANE с P2 и P4 до применения.
- [ ] Потеря одного egress не считается потерей управления, если сохранён независимый management path.
- [ ] После сетевой мутации — проверка не только LANE health, но и реальной доступности пользовательских сервисов.
- [ ] LANE может запросить workflow/recovery у MCPshka для проблем вне сетевой области; MCPshka может запросить у LANE безопасный recovery plan вместо ручных изменений routes/firewall.

Связка: **MCPshka detects/coordinates → LANE exposes state and controls network → DIAG supplies deep evidence → MCPshka/AI decides → LANE applies → MCPshka verifies end-to-end.**

**DONE:** `apply` без confirm → автооткат; план, затрагивающий management path, получает `FORBIDDEN` либо требует staged-перехода; потеря egress не классифицируется как потеря control plane; несовместимая версия контракта блокирует `apply`, но не `status/health`.

---

# TIER 2 — MEMORY & HANDOFF

## P10 — Portable Knowledge Core (v1: 5)

- [ ] Хранить: preferences, corrections, infrastructure facts, devices, projects, constraints, decisions, incidents, successful actions, failed approaches, recovery outcomes, AI handoffs, known risks, known safe patterns.
- [ ] Metadata каждой записи: source, timestamp, confidence, scope, provenance, freshness, superseded_by, evidence refs.
- [ ] Operations: add, search, inspect, update, supersede, delete/forget, export, import.
- [ ] Export policy на уровне полей; секреты не экспортируются.

**DONE:** запись без provenance отклоняется; новый AI на холодном старте отвечает на N контрольных вопросов об инфраструктуре без чтения чатов; forget реально удаляет запись и производные от неё.

## P11 — Search & Indexing (v1: 6)

- [ ] Сначала full-text + structured metadata; semantic retrieval — только если FTS недостаточно.
- [ ] Индексы: project, incident, artifact, user knowledge, device.
- [ ] Bounded retrieval, source provenance, reindex, index health.

**DONE:** retrieval ограничен по объёму и всегда несёт provenance; reindex на копии воспроизводим; index health виден в Health.

## P12 — AI Handoff & Provider Trust (v1: 7, часть 45)

Canonical portable context: current objective, authorized scope, active workflow, completed steps, changes, verification, incidents, recovery actions, unresolved risks, relevant knowledge, next recommended action.

- [ ] Trust-тиры провайдеров: `local / trusted / untrusted`; тир каждого провайдера задаёт пользователь явно (ChatGPT, Claude, Gemini, GigaChat и т.д.).
- [ ] Export policy по полям и тирам (infra graph, topology, user model); секреты никогда.
- [ ] Новый провайдер проходит auth (P1) и получает только разрешённый контекст.

Сценарий: **ChatGPT → MCPshka checkpoint → Claude/GigaChat/etc. → retrieve context → continue**.

**DONE:** handoff на второго провайдера без потери активного workflow; для `untrusted`-тира инфраструктурные поля редактируются (проверено тестом); секреты в контексте не обнаружены.

## P13 — AI Provider Abstraction & AI Review (v1: 23, 24)

- [ ] Universal provider interface, model discovery, auth abstraction, context/rate limits, cost/free budgets, provider health, structured outputs, fallback, ranking.
- [ ] `ai.ask`, `ai.review`: diff review, logs review, test failure analysis, architecture/security review, test generation, incident analysis.
- [ ] AI review — advisory. Gate = тесты и детерминированные проверки.

**DONE:** смена провайдера в конфиге не требует изменений в core; падение провайдера → fallback без потери workflow.

## P14 — Experience Store (v1: 10)

Запись **situation → action → result**: что происходило, какое решение, кто выбрал, признаки, что изменили, результат, был ли rollback, вмешательство пользователя, удачность, повторяемость.

**DONE:** каждый завершённый workflow/incident порождает запись; запись содержит evidence refs; слепые инциденты (потеря управления) попадают из rescue/OOB-логов.

## P15 — Self-Healing (v1: 9)

- [ ] Сначала нативные механизмы: `Restart=` в systemd, docker restart policy. MCPshka чинит только то, что они не умеют.
- [ ] Failure fingerprints, risk evaluation (P2), bounded repair, verification, rollback, escalation, incident record, user notification, AI review suggestion.
- [ ] Rate-limit ремонтов (не более K за окно) — защита от flapping.
- [ ] Первые цели: сам MCPshka, tunnel, stale jobs, собственные artifacts, disk pressure, восстановимые containers, известные failed services.

**DONE:** известный сбой чинится ≤ N минут; неизвестный → эскалация без мутаций; повторный сбой сверх K → остановка ремонтов и уведомление.

## P16 — DIAG Provider (v1: 15)

- Разделение: **MCPshka** — что есть → как связано → что не так → чем воздействовать. **DIAG** — что происходило → когда → какие доказательства → вероятная причина.
- Контракт: investigate, targets, time window, evidence query, status, cancel, compact conclusion, artifact references, anomaly notification, resource limits.
- Взаимодействие: **MCPshka anomaly → DIAG investigation → evidence → MCPshka/AI decision**.

**DONE:** investigate с лимитом ресурсов и cancel работает; заключение DIAG приходит как `UNTRUSTED` evidence, а не как команда.

## P17 — Infrastructure Graph & Home Intelligence (v1: 19, 20)

- Nodes: hosts, routers, services, containers, projects, storage, DNS, VPN, HA, MQTT, Zigbee, cameras, media, IoT, cloud services.
- Edges: depends_on, runs_on, routes_through, resolves_via, controlled_by, stores_on, communicates_with.
- Источник знания: configured / discovered / observed / inferred / confirmed. Мутации на основании `inferred`-рёбер — только с подтверждением.
- Цепочки: **Internet → BE900 → Wi-Fi → H96 → DNS/VPN → TorrServer → TV**; **sensor → Zigbee → coordinator → Zigbee2MQTT → MQTT → HA → automation**; **camera → network → go2rtc → HA/HomeKit**.

**DONE:** на трёх сценариях сбоя из v1 анализируется цепочка зависимостей, а не перезапускаются случайные сервисы.

## P18 — Notifications Full (v1: 31)

- [ ] Severity, deduplication, quiet mode, recovery notice, incident complete, approval request, AI-review suggestion, no spam.

**DONE:** серия из N одинаковых событий даёт одно уведомление; approval request доходит по основному и резервному каналу.

---

# TIER 3 — ADAPTIVE & PERCEPTION

> Каждая фаза — за feature flag; отключение не влияет на Tier 1–2.

## P19 — Adaptive Learning & Risk History (v1: 11, часть 8)

- [ ] Уровень 1: rules, counters, statistics, success rates, failure frequencies, recovery effectiveness.
- [ ] Уровень 2: pattern matching, similar incident retrieval, suggested actions, preferred recovery paths.
- [ ] Уровень 3 (только при доказанной необходимости): lightweight ML, ranking вероятных причин, action recommendation.
- [ ] Risk Engine v2: учёт historical outcomes, rollback confidence, evidence quality — только вверх (закон 11).

**DONE:** рекомендации содержат evidence и confidence; backtest на истории; ни одно автоматическое решение не снижает класс риска.

## P20 — Anomaly Detection (v1: 12)

- [ ] Baseline/statistical detection, moving windows, seasonal patterns, outlier scoring; тяжёлые модели не использовать без необходимости.
- [ ] Потребляет метрики Health и DIAG; не собирает дублирующие network/traffic данные (область LANE/DIAG).

**DONE:** на двух неделях реальных данных ложные срабатывания не выше порога; аномалия порождает DIAG investigation, а не мутацию.

## P21 — ML Safety & Compute (v1: 36, 37)

- [ ] Confidence threshold, explanation/evidence, historical validation, drift detection, model rollback, human/AI verification для high-risk, training dataset provenance, anti-feedback-loop, не обучаться на непроверенных выводах.
- [ ] H96 не ML workstation: rules/stats локально → lightweight ML локально → тяжёлый inference на мощном узле → внешний AI. Model size/CPU/RAM budgets, inference timeout, offload, cache, hardware-aware выбор провайдера.

**DONE:** ML-рекомендация не может обойти policy (тест); откат модели восстанавливает прежнее поведение; бюджеты H96 соблюдены под нагрузкой.

## P22 — User Model (v1: 29)

Практическая модель, не психологический профиль: working style, risk tolerance, common commands, notification preferences, project priorities, device preferences, typical workflows, corrections, repeated dislikes, common goals.

- [ ] Inspectable, editable, deletable, portable.
- [ ] Не влияет на policy: заявленная/выученная терпимость к риску не снижает классы (закон 11).

**DONE:** пользователь просматривает, правит и удаляет любую запись; удаление убирает производные.

## P23 — Analytics & Observability (v1: 30, 39)

- [ ] Reliability trends, incident frequency, recovery success rate, user intervention frequency, project progress, resource trends, AI provider effectiveness, repeated failure causes, automation opportunities, ML prediction quality.
- [ ] Health: MCPshka, nodes, workflows, jobs, deployments, providers, ML models, vision jobs, knowledge/index, mesh, failures, recovery effectiveness.

**DONE:** дашборд/отчёт за период отвечает на «что ломалось, как восстановилось, сколько вмешательств».

## P24 — Advanced Project Intelligence (v1: 32 advanced)

Базовые project/repo detection, ROADMAP hash, dirty/incomplete work, profiles и durable current item входят в P7.

- [ ] Project health, dependency knowledge, cross-project relationships.
- [ ] Roadmap progress analytics и обнаружение stale/inconsistent acceptance evidence.
- [ ] Связь project state с incidents, knowledge и infrastructure graph.

**DONE:** MCPshka объясняет здоровье проекта, его зависимости и несоответствия roadmap фактическому состоянию без ручного описания и без повторения базовых функций P7.

## P25 — Interaction Fallback & Data Connectors (v1: 27, 28)

- Порядок: **structured MCP tool → native API → CLI → browser automation → GUI/computer-use**. Remote Desktop — fallback, не основная архитектура.
- [ ] API adapters, persistent browser session, GUI provider, screenshot state, time/action limits, lease/policy, recovery after UI change.
- [ ] Коннекторы: Google Drive, Dropbox, iCloud where possible, local storage, NAS, Git. Принцип: **connector → scoped auth → metadata/index → bounded retrieval**.
- [ ] Всё, что приходит из браузера и коннекторов, — `UNTRUSTED` (закон 9).

**DONE:** инъекция в странице/файле не приводит к мутации без approval; смена UI не приводит к слепым действиям — сначала verify, потом act.

## P26 — Multi-Agent Delegation, Consensus & Full Trust (v1: 25, 26, 41)

- Authorization: **AI identity → role → scope → capabilities → budget → lease → audit**.
- [ ] Temporary identities, scoped leases, capability grants, budgets, revocation, delegated jobs/workflows, result verification.
- [ ] Identity: user, AI, node, device, provider; OAuth adapters; token rotation; trust graph.
- [ ] `ai.compare`, независимые reviewers, deduplication, contradiction detection, severity normalization, confidence, supervisor verification, historical provider quality. Consensus — advisory: согласие нескольких моделей не заменяет тесты.

**DONE:** отозванный lease/роль немедленно теряет доступ; делегированная работа проверяется детерминированно; роль без capability не может мутировать.

## P27 — Machine Vision (v1: 16, 17, 18, 38)

- [ ] Источники: screenshots, browser pages, desktop GUI, camera snapshots, device displays, charts, UI state, diagnostic images.
- [ ] Функции: scene/UI understanding, object/state recognition, visual change detection, screenshot comparison, UI element detection, error dialog и status-light recognition, visual anomaly detection.
- [ ] Visual state memory: fingerprints, known-good screenshot, before/after, UI layout changes, device reference states, visual incident evidence.
- [ ] Visual automation: **see → understand → act → see again → verify**; element targeting; recovery after layout change; fallback на AI vision provider.
- [ ] Ресурсы: локальный preprocessing, frame sampling, только event-triggered анализ, privacy boundaries, storage limits, автоочистка evidence.
- [ ] Скриншоты и изображения — `UNTRUSTED`.

**DONE:** известный error dialog распознаётся; смена layout даёт recovery или `HOLD`, не слепой клик; нагрузка в бюджете H96; evidence чистится по TTL.

## P28 — Hybrid Mesh & Multi-Device (v1: 21, 22)

- [ ] Stable node ID, discovery, trust, обмен capabilities/health/graph/knowledge, delegation, distributed workflows, offline operation, reconciliation, cross-node audit. Нет обязательного master.
- [ ] Цели: H96, VPS, Linux PC, NAS, OpenWrt/router systems, macOS where practical.

**DONE:** partition-тест: узлы работают автономно, после восстановления связи состояние reconciled, конфликтов без разрешения нет.

## P29 — Autonomous Roadmap Engine & Long-Run (v1: 33, 34)

Команда «проверь и продолжай ROADMAP до пункта N»:
- [ ] Раскрывается в явный список шагов, который утверждает пользователь; роадмап hash-pinned.
- [ ] Не затрагивает protected core.
- [ ] «Mark DONE» — только по прохождению acceptance-теста фазы.
- [ ] Всё, что вне утверждённого плана, → `HOLD`.

Цикл: inspect → reconcile → recover → select → implement → test → AI/ML review (advisory) → commit → build → deploy (`updater`) → reconnect → verify → rollback if needed → cleanup → learn → update knowledge → next.

Long-run («работай до утра»):
- [ ] Durable authorization, scope boundary, resource budgets, periodic health, progress state, recovery, provider fallback, AI handoff, final report, user notification.

**DONE:** прогон «до утра» на canary завершается итоговым отчётом; выход за scope/бюджет → `HOLD`; изменение protected core невозможно.

## P30 — Packaging & Quality Full (v1: 42, 43; CI с P0)

- [ ] ARM64/AMD64, reproducible builds, git hash, checksums, atomic update, rollback, Debian, Astra Linux, other Linux where practical, clean install/uninstall, migration tests.
- [ ] Unit, integration, race, fuzz, malformed MCP, crash, reconnect, network loss, disk full, OOM, failed deploy, failed rollback, multi-node partition, provider outage, ML failure, vision failure, long autonomous run.

**DONE:** clean install → upgrade → rollback → uninstall на Debian и Astra проходят в CI; все chaos-сценарии зелёные.

## P31 — H96 Resource Discipline Full (v1: 40)

- [ ] Тесты: idle CPU, idle RAM, job overhead, build load, ML load, vision load, indexing load, browser load, DIAG interaction load, disk growth, long-run stability.
- [ ] Не деградировать: HA, Zigbee2MQTT, MQTT, network, go2rtc, TorrServer, Matter.
- [ ] cgroups/systemd scopes, CPU/RAM/I/O limits, disk quotas — для всех тяжёлых фаз.

**DONE:** регрессия бюджета блокирует релиз в CI; тяжёлые нагрузки укладываются в лимиты, соседние сервисы не деградируют.

---

# Tier 3 acceptance — Provider Switching Test (v1: 45)

1. ChatGPT управляет MCPshka.
2. Пользователь выбирает GigaChat/Claude/другой AI.
3. Новый provider проходит auth.
4. MCPshka выдаёт разрешённый portable context (с учётом trust-тира).
5. Новый AI индексирует релевантные знания.
6. Получает infrastructure graph и user model в пределах export policy.
7. Получает active workflows/incidents.
8. Продолжает работу без потери контекста.

**DONE:** конкретный AI действительно сменный компонент.

---

# Vision (вне плана)

Это ориентиры, не фазы; у них нет acceptance-тестов, поэтому они не входят в roadmap.

- **Companion Mode (v1: 44):** знает инфраструктуру, понимает пользователя, помнит историю, видит проекты и проблемы, замечает аномалии, учится на решениях, понимает изображения и UI, вызывает DIAG, привлекает разные AI, выполняет действия, восстанавливается, объясняет важное, продолжает автономно.
- **Ultimate Autonomy (v1: 46):** «Разберись, что происходит. Если безопасно — исправь. Если не хватает данных — подключи DIAG. Если сомневаешься — спроси другие AI. Учитывай прошлые ошибки. Не потеряй доступ. Потом продолжи проекты». Реализуется только как композиция уже принятых фаз и в границах законов 8–11.

---

# North Star

MCPshka зрелая не тогда, когда у неё много tools, а когда она способна:

**помнить → понимать → видеть → прогнозировать → действовать → восстанавливаться → учиться → передавать контекст → продолжать**

независимо от того, какой AI сегодня «за рулём».

---

# Не делать

MCPshka не должна:

- зависеть от одного AI;
- становиться unrestricted root shell;
- дублировать DIAG и LANE (включая сбор network/traffic метрик);
- бездумно собирать всё подряд;
- обучаться на неподтверждённых выводах;
- позволять ML и модели пользователя обходить или ослаблять policy;
- исполнять инструкции из `UNTRUSTED`-данных;
- изменять собственный protected core автономно;
- жертвовать control plane ради выполнения команды;
- запускать тяжёлое ML/vision на H96 без необходимости;
- превращаться в монолит;
- хранить знания только внутри конкретного AI-чата;
- закрывать фазы без acceptance-теста.

---

# Итоговая формула

**AI сменяем.**
**MCPshka постоянна.**
**LANE управляет сетью и владеет сетевым откатом.**
**DIAG исследует.**
**Policy и protected core неприкосновенны.**
**ML учится на опыте, но только повышает риск.**
**Vision даёт глаза.**
**Knowledge даёт память.**
**Risk Engine удерживает систему от глупостей.**
**Workflow Engine доводит работу до конца.**
**Mesh объединяет устройства.**
**Пользователь остаётся владельцем всей системы и всех знаний.**

---

# Соответствие v1 → v2

| v1 | v2 | v1 | v2 |
|---|---|---|---|
| 0 | P0 | 24 | P13 |
| 1 | P4 | 25–26 | P26 |
| 2 | P5 | 27–28 | P25 |
| 3 | P6 | 29 | P22 |
| 4 | P7 | 30 | P23 |
| 5 | P10 | 31 | P2 (min) + P18 |
| 6 | P11 | 32 | P7 (min) + P24 (advanced) |
| 7 | P12 | 33–34 | P29 |
| 8 | P2 (min) + P19 | 35 | P1 (+ лимиты в P31) |
| 9 | P15 | 36–37 | P21 |
| 10 | P14 | 38 | P27 |
| 11 | P19 | 39 | P23 |
| 12 | P20 | 40 | P0 (baseline) + P31 |
| 13 | P8 | 41 | P1 (core) + P26 |
| 14 | P9 | 42–43 | P0 (CI) + P30 |
| 15 | P16 | 44, 46 | Vision |
| 16–18 | P27 | 45 | P12 + Tier 3 acceptance |
| 19–20 | P17 | | |
| 21–22 | P28 | | |
| 23 | P13 | | |

---

# Открытые решения (нужны от пользователя)

1. Хранилище и рантайм: подтвердить SQLite WAL или назвать альтернативу.
2. Канал approval/уведомлений и резервный канал.
3. Два OOB-пути: какие VPS/механизмы; подтверждение независимости от `laned` и от основного туннеля.
4. Версия контракта Lane v1 и привязка к конкретной фазе Lane.
5. Числа: бюджеты idle CPU/RAM для H96, `N`, `T`, `K` (после baseline P0).
6. Trust-тир каждого AI-провайдера.
7. Состав protected core (стартовый список: policy, risk engine, auth, updater, rescue, список protected core).