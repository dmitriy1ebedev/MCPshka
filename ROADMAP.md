# MCPshka — Battle Roadmap

## Vision

MCPshka — постоянный provider-agnostic управляющий слой между пользователем, AI, устройствами, проектами, сервисами и данными.

Она должна быть одновременно:

- control plane;
- мультитулом;
- автономным помощником;
- системным администратором;
- AI-оркестратором;
- интерфейсом к DIAG;
- памятью и аналитическим слоем;
- обучаемой системой;
- управляющим слоем домашней инфраструктуры;
- точкой подключения будущих AI.

Целевой цикл:

**understand → inspect → predict → decide → act → verify → recover → learn → continue**

---

# Архитектурные законы

## 1. Availability first

Порядок приоритетов:

1. сохранить управление;
2. сохранить доступ;
3. сохранить работоспособность;
4. восстановить деградацию;
5. только потом продолжать полезную работу.

Нельзя ради выполнения команды уничтожать единственный VPN, tunnel, сеть или другой control path.

---

## 2. AI is replaceable

Сегодня supervisor — ChatGPT.

Завтра им может быть:

- Claude;
- Gemini;
- GigaChat;
- локальная модель;
- будущая система.

Core MCPshka не зависит от конкретного AI.

---

## 3. Knowledge belongs to the user

Память, решения, история, проекты, ошибки, предпочтения и знания об инфраструктуре принадлежат пользователю/MCPshka.

Смена AI не должна означать потерю понимания пользователя.

---

## 4. Recovery is normal

Timeout, reconnect, restart, crash, потеря AI-сессии:

**UNKNOWN → reconcile → recover → verify → continue**

а не автоматический FAIL.

---

## 5. Authorized autonomy

Если пользователь дал:

- цель;
- scope;
- границы;
- policy;

MCPshka продолжает работу самостоятельно даже после исчезновения текущего AI.

---

## 6. Learn, but do not self-corrupt

Обучаемость не означает неконтролируемое изменение собственного кода.

Любое обучение должно иметь:

- evidence;
- provenance;
- confidence;
- возможность отмены;
- проверку результата.

---

## 7. Specialized systems stay authoritative

MCPshka объединяет специализированные проекты, но не отбирает у них их область ответственности.

- **MCPshka** — orchestration, availability, risk, workflows, control, recovery и взаимодействие с AI.
- **LANE** — authoritative network control: routing, policy routing, DNS/network policy, VPN/egress/access paths, health и failover.
- **DIAG** — глубокое наблюдение, история, evidence и диагностика причин.

Если LANE управляет узлом, постоянные network mutations должны идти через `lane/laned`, а не через параллельные прямые изменения firewall/routes/VPN со стороны MCPshka.

---

# PHASE 0 — REALITY BASELINE

Перед развитием:

- [x] Проверить repo/worktrees.
- [x] HEAD/status/history.
- [x] Незавершённые изменения.
- [x] Production version/hash.
- [x] Jobs/workflows/deploy state.
- [x] Фактически реализованные capabilities.
- [x] Rollback release.
- [x] Legacy paths/state.
- [x] Stale jobs.
- [x] Obsolete candidates.
- [x] Temp artifacts.
- [x] Сверить ROADMAP с реальным состоянием.

### Reality baseline — 2026-10-07

- repo/worktree: `/root/repos/mcpshka`, branch `main`, один worktree, clean;
- reality baseline проверен через implementation HEAD `5252314`;
- production: `0.1.a.38`; rollback: `0.1.a.37`;
- MCPshka service и outbound tunnel проверены production verify;
- legacy `remoutka` repo/state/config/binary paths не обнаружены;
- finished jobs находятся внутри действующего TTL/reaper окна;
- obsolete candidate chain и `candidate-state-*` очищены; сохранены только production/rollback candidates;
- дальнейшая работа ведётся по этому Battle Roadmap.

### DONE

Есть подтверждённая точка продолжения и чистое понимание production.

---

# PHASE 1 — CONTROL-PLANE SURVIVABILITY

Критический фундамент.

- [x] Определять текущий control path.
- [x] Определять backup paths.
- [x] Проверять MCP/tunnel health.
- [x] Blast-radius assessment.
- [x] Mutation preflight.
- [x] Не трогать единственный путь доступа без recovery path.
- [ ] Staged VPN/network changes.
- [ ] Timed rollback.
- [x] Verify нового path до отключения старого.
- [x] Safe MCPshka restart.
- [x] Tunnel reconnect.
- [x] Emergency recovery state.
- [x] Reconciliation после потери связи.

### DONE

MCPshka может безопасно менять собственную инфраструктуру управления.

---

# PHASE 2 — HOST CONTROL

## systemd

- [ ] list/status.
- [ ] dependency graph.
- [ ] failed reason.
- [ ] start/stop/restart.
- [x] bounded logs.
- [x] verify after mutation.
- [x] policy.
- [ ] audit.
- [x] protection критичных units.

## Docker

- [x] inventory.
- [x] status/health.
- [x] logs.
- [ ] inspect.
- [ ] resources.
- [ ] start/stop/restart.
- [ ] compose awareness.
- [x] verify.
- [ ] lease/policy.
- [x] destructive guards.

## Network

- [x] interfaces.
- [x] addresses.
- [x] routes.
- [x] gateways.
- [x] DNS.
- [x] sockets.
- [ ] connectivity probes.
- [x] IPv4/IPv6.
- [ ] VPN awareness.
- [ ] Tailscale.
- [ ] WireGuard.
- [ ] before/after state.
- [ ] Detect whether LANE is authoritative for this node.
- [ ] When LANE is present, use direct network tools primarily for read-only inspection, bootstrap and break-glass recovery.
- [ ] Persistent routing/firewall/VPN/DNS mutations on LANE-managed nodes go through `lane/laned`.

## Journal

- [x] unit filter.
- [x] time range.
- [ ] severity.
- [x] cursor.
- [x] bounded tail.
- [ ] redaction.
- [ ] artifact overflow.

### DONE

Нормальное системное администрирование выполняется без SSH/RDC.

---

# PHASE 3 — DURABLE JOBS v2

- [x] Jobs независимы от MCP session.
- [ ] Durable ownership.
- [x] Durable result.
- [ ] Resume.
- [x] Reconcile UNKNOWN.
- [x] Crash recovery.
- [ ] MCP restart recovery.
- [x] Tunnel reconnect recovery.
- [x] Duplicate mutation protection.
- [x] Process evidence.
- [x] TTL/reaper cleanup.

### DONE

Исчезновение ChatGPT или tunnel не уничтожает выполняемую работу.

---

# PHASE 4 — WORKFLOW ENGINE

Минимальный устойчивый orchestration слой.

- [ ] Workflow identity.
- [ ] Durable steps.
- [ ] Preconditions.
- [ ] Postconditions.
- [ ] Checkpoints.
- [ ] Retry policy.
- [ ] Recovery policy.
- [ ] Rollback/compensation.
- [ ] Finalizers.
- [ ] Lease.
- [ ] Resource budgets.
- [ ] Explicit scope.
- [ ] Resume.

Базовый workflow:

**inspect → modify → test → review → commit → build → deploy → reconnect → verify → cleanup**

---

# PHASE 5 — PORTABLE KNOWLEDGE CORE

Один из главных компонентов системы.

## Что хранить

- [ ] User preferences.
- [ ] User corrections.
- [ ] Infrastructure facts.
- [ ] Devices.
- [ ] Projects.
- [ ] Constraints.
- [ ] Decisions.
- [ ] Incidents.
- [ ] Successful actions.
- [ ] Failed approaches.
- [ ] Recovery outcomes.
- [ ] AI handoffs.
- [ ] Known risks.
- [ ] Known safe patterns.

## Metadata

Каждая запись:

- source;
- timestamp;
- confidence;
- scope;
- provenance;
- freshness;
- superseded_by;
- evidence refs.

## Operations

- [ ] add.
- [ ] search.
- [ ] inspect.
- [ ] update.
- [ ] supersede.
- [ ] delete/forget.
- [ ] export.
- [ ] import.

### DONE

Новый AI понимает систему без перечитывания старых чатов.

---

# PHASE 6 — SEARCH & INDEXING

- [ ] Full-text search.
- [ ] Structured metadata search.
- [ ] Project index.
- [ ] Incident index.
- [ ] Artifact index.
- [ ] User knowledge index.
- [ ] Device index.
- [ ] Semantic retrieval where useful.
- [ ] Bounded retrieval.
- [ ] Source provenance.
- [ ] Reindex.
- [ ] Index health.

---

# PHASE 7 — AI HANDOFF

Канонический portable context:

- [ ] current objective;
- [ ] authorized scope;
- [ ] active workflow;
- [ ] completed steps;
- [ ] changes;
- [ ] verification;
- [ ] incidents;
- [ ] recovery actions;
- [ ] unresolved risks;
- [ ] relevant knowledge;
- [ ] next recommended action.

Сценарий:

**ChatGPT → MCPshka checkpoint → Claude/GigaChat/etc. → retrieve context → continue**

---

# PHASE 8 — RISK ENGINE

Учитывать:

- [ ] control-plane impact.
- [ ] service impact.
- [ ] user impact.
- [ ] dependency impact.
- [ ] blast radius.
- [ ] reversibility.
- [ ] rollback confidence.
- [ ] evidence quality.
- [ ] current health.
- [ ] alternative access.
- [ ] historical outcomes.

Результаты:

- SAFE
- GUARDED
- APPROVAL_REQUIRED
- FORBIDDEN

---

# PHASE 9 — SELF-HEALING

- [ ] Detect obvious failures.
- [ ] Failure fingerprints.
- [ ] Risk evaluation.
- [ ] Bounded repair.
- [ ] Verification.
- [ ] Rollback.
- [ ] Escalation.
- [ ] Incident record.
- [ ] User notification.
- [ ] AI review suggestion.

Первые цели:

- MCPshka service;
- tunnel;
- stale jobs;
- own artifacts;
- disk pressure;
- recoverable containers;
- known failed services.

---

# PHASE 10 — EXPERIENCE STORE

Основа настоящей обучаемости.

Записывать:

**situation → action → result**

- [ ] Что происходило.
- [ ] Какое решение выбрано.
- [ ] Кто его выбрал.
- [ ] Какие были признаки.
- [ ] Что изменили.
- [ ] Результат.
- [ ] Был ли rollback.
- [ ] Было ли вмешательство пользователя.
- [ ] Было ли решение удачным.
- [ ] Повторялось ли событие.

---

# PHASE 11 — ADAPTIVE LEARNING CORE

MCPshka начинает использовать прошлый опыт.

Уровень 1:

- [ ] Rules.
- [ ] Counters.
- [ ] Statistics.
- [ ] Success rates.
- [ ] Failure frequencies.
- [ ] Recovery effectiveness.

Уровень 2:

- [ ] Pattern matching.
- [ ] Similar incident retrieval.
- [ ] Risk adjustment from history.
- [ ] Suggested actions.
- [ ] Preferred recovery paths.

Уровень 3:

- [ ] Lightweight ML where justified.
- [ ] Prediction scoring.
- [ ] Ranking of probable causes.
- [ ] Action recommendation models.

### Пример

MCPshka должна со временем понимать:

> «Этот restart в 9 из 10 случаев помогает и имеет низкий риск».

или:

> «Этот тип DNS mutation дважды приводил к потере доступа — risk повышается».

---

# PHASE 12 — ML ANOMALY DETECTION

Не только пороги, но и понимание обычного состояния конкретного хоста.

Изучать:

- [ ] CPU patterns.
- [ ] RAM patterns.
- [ ] Disk growth.
- [ ] Network latency.
- [ ] DNS latency.
- [ ] Service restart frequency.
- [ ] Container RSS.
- [ ] Job duration.
- [ ] Error frequency.
- [ ] Traffic patterns.
- [ ] Device availability.

Модели:

- [ ] Baseline/statistical detection.
- [ ] Moving windows.
- [ ] Seasonal patterns.
- [ ] Outlier scoring.
- [ ] Lightweight unsupervised ML.

Не использовать тяжёлые модели без необходимости.

### DONE

MCPshka замечает:

> «Это не критический threshold, но для этой системы такое поведение необычно».

---

# PHASE 13 — MCPshka HEALTH LAYER

Лёгкое operational awareness.

Следить:

- [ ] control path.
- [ ] CPU/RAM.
- [ ] disk.
- [ ] critical services.
- [ ] containers.
- [ ] jobs/workflows.
- [ ] network basics.
- [ ] repeated failures.
- [ ] anomaly score.

Не превращать в DIAG или LANE.

---


# PHASE 14 — LANE NETWORK PROVIDER

Сеть относится к доступности и управляемости системы, поэтому MCPshka и LANE должны постоянно «чувствовать» друг друга.

Разделение ответственности:

## MCPshka

**что нужно пользователю → какой workflow выполнить → какой риск допустим → сохранён ли control plane → когда остановиться/восстановиться**

## LANE

**как фактически устроить сеть → какой route/transport/egress выбрать → как применить policy → как проверить health → как выполнить failover/rollback**

LANE остаётся authoritative network writer. `laned` — единственный штатный writer сетевого состояния на LANE-managed узле.

## Provider contract

- [ ] `lane.status`.
- [ ] `lane.health`.
- [ ] `lane.routes`.
- [ ] `lane.policy`.
- [ ] `lane.events`.
- [ ] `lane.version`.
- [ ] `lane.test`.
- [ ] `lane.explain`.
- [ ] `lane.plan`.
- [ ] `lane.apply` через policy/lease/risk gate.
- [ ] `lane.rollback`.
- [ ] bounded logs/artifacts.
- [ ] transaction/run identity.
- [ ] compact before/after state.

## Bidirectional awareness

- [ ] MCPshka получает LANE health/degraded/failover events.
- [ ] LANE сообщает MCPshka, какой management/control path затрагивает планируемое изменение.
- [ ] MCPshka перед mutation сверяет LANE plan с Control-Plane Survivability и Risk Engine.
- [ ] MCPshka не считает обычную потерю конкретного egress полной потерей управления, если сохранён независимый management path.
- [ ] После network mutation MCPshka проверяет не только LANE health, но и фактическую доступность нужных пользовательских сервисов.
- [ ] LANE может запросить MCPshka workflow/recovery для проблем вне своей сетевой области.
- [ ] MCPshka может запросить у LANE безопасный сетевой recovery plan вместо ручного изменения routes/firewall.

## LANE + DIAG + MCPshka

Три проекта образуют связку, а не конкурирующие реализации:

**MCPshka detects/coordinates → LANE exposes network state and performs network control → DIAG supplies historical/deep evidence → MCPshka/AI decides → LANE applies → MCPshka verifies end-to-end**

Примеры:

- интернет/маршрут/VPN нестабилен → MCPshka получает LANE health → при нехватке evidence вызывает DIAG → LANE выполняет выбранный safe failover;
- изменение VPN может отрезать управление → LANE показывает affected paths → MCPshka запрещает unsafe mutation или требует staged transition;
- пользователь говорит «верни интернет» → MCPshka формулирует цель, LANE выбирает разрешённый network path, MCPshka проверяет реальную работоспособность сервисов.

### DONE

MCPshka видит сеть как часть общего состояния системы, но не дублирует LANE. LANE управляет сетевым data/access/egress plane, MCPshka управляет задачей и доступностью, DIAG даёт доказательства.

---

# PHASE 15 — DIAG PROVIDER

Разделение:

## MCPshka

**что есть → как связано → что сейчас не так → чем воздействовать**

## DIAG

**что происходило → когда → какие доказательства → вероятная причина**

Provider contract:

- [ ] investigate.
- [ ] targets.
- [ ] time window.
- [ ] evidence query.
- [ ] status.
- [ ] cancel.
- [ ] compact conclusion.
- [ ] artifact references.
- [ ] anomaly notification.
- [ ] resource limits.

### Interaction

**MCPshka anomaly → DIAG investigation → evidence → MCPshka/AI decision**

---

# PHASE 16 — MACHINE VISION FOUNDATION

Машинное зрение — отдельная capability.

Источники:

- [ ] Screenshots.
- [ ] Browser pages.
- [ ] Desktop GUI.
- [ ] Camera snapshots.
- [ ] Device displays.
- [ ] Charts/graphs.
- [ ] UI state.
- [ ] Diagnostic images.

Функции:

- [ ] Scene/UI understanding.
- [ ] Object/state recognition.
- [ ] Visual change detection.
- [ ] Screenshot comparison.
- [ ] UI element detection.
- [ ] Error dialog recognition.
- [ ] Status-light/icon recognition.
- [ ] Visual anomaly detection.

---

# PHASE 17 — VISUAL STATE MEMORY

MCPshka должна помнить не только текстовое состояние.

- [ ] Visual fingerprints.
- [ ] Known-good screenshot.
- [ ] Before/after visual state.
- [ ] UI layout changes.
- [ ] Camera/device reference states.
- [ ] Visual incident evidence.

Пример:

> «После обновления web-интерфейс изменился; прежний automation path больше не соответствует UI».

---

# PHASE 18 — VISUAL AUTOMATION

Связать vision и действия.

Цикл:

**see → understand → act → see again → verify**

- [ ] Browser screenshots.
- [ ] GUI screenshots.
- [ ] Element targeting.
- [ ] Visual confirmation.
- [ ] Change verification.
- [ ] Recovery after layout change.
- [ ] Fallback to AI vision provider.

---

# PHASE 19 — INFRASTRUCTURE GRAPH

Nodes:

- hosts;
- routers;
- services;
- containers;
- projects;
- storage;
- DNS;
- VPN;
- HA;
- MQTT;
- Zigbee;
- cameras;
- media;
- IoT;
- cloud services.

Edges:

- depends_on;
- runs_on;
- routes_through;
- resolves_via;
- controlled_by;
- stores_on;
- communicates_with.

Источники:

- configured;
- discovered;
- observed;
- inferred;
- confirmed.

---

# PHASE 20 — HOME INTELLIGENCE

MCPshka должна понимать дом как систему.

Примеры:

**Internet → BE900 → Wi-Fi → H96 → DNS/VPN → TorrServer → TV**

**sensor → Zigbee → coordinator → Zigbee2MQTT → MQTT → HA → automation**

**camera → network → go2rtc → HA/HomeKit**

При проблеме анализируется цепочка зависимостей, а не случайно перезапускаются сервисы.

---

# PHASE 21 — HYBRID MCPshka MESH

Каждый узел автономен.

Одновременно:

- [ ] Stable node ID.
- [ ] Discovery.
- [ ] Trust.
- [ ] Capabilities exchange.
- [ ] Health exchange.
- [ ] Graph exchange.
- [ ] Knowledge exchange.
- [ ] Delegation.
- [ ] Distributed workflows.
- [ ] Offline operation.
- [ ] Reconciliation.
- [ ] Cross-node audit.

Нет обязательного единственного master.

---

# PHASE 22 — MULTI-DEVICE

Цели:

- H96;
- VPS;
- Linux PC;
- NAS;
- OpenWrt/router systems;
- macOS where practical;
- future devices.

AI должен видеть их как одну логическую инфраструктуру.

---

# PHASE 23 — AI PROVIDER ABSTRACTION

- [ ] Universal provider interface.
- [ ] Model discovery.
- [ ] Auth abstraction.
- [ ] Context limits.
- [ ] Rate limits.
- [ ] Cost/free budgets.
- [ ] Provider health.
- [ ] Structured outputs.
- [ ] Fallback.
- [ ] Provider ranking.

Core не знает, кто именно сегодня главный AI.

---

# PHASE 24 — AI REVIEW

- [ ] `ai.ask`.
- [ ] `ai.review`.
- [ ] Diff review.
- [ ] Logs review.
- [ ] Test failure analysis.
- [ ] Architecture review.
- [ ] Security review.
- [ ] Test generation.
- [ ] Incident analysis.
- [ ] Vision review.

---

# PHASE 25 — AI CONSENSUS

- [ ] `ai.compare`.
- [ ] Independent reviewers.
- [ ] Deduplication.
- [ ] Contradiction detection.
- [ ] Severity normalization.
- [ ] Confidence.
- [ ] Supervisor verification.
- [ ] Historical provider quality score.

---

# PHASE 26 — MULTI-AGENT DELEGATION

Authorization:

**AI identity → role → scope → capabilities → budget → lease → audit**

Примеры:

ChatGPT:

**supervisor + implement + deploy**

Claude:

**repo + read/test/review**

Gemini:

**incident + analyze**

GigaChat:

**новый supervisor после переключения**

- [ ] Temporary identities.
- [ ] Scoped leases.
- [ ] Capability grants.
- [ ] Budgets.
- [ ] Revocation.
- [ ] Delegated jobs.
- [ ] Delegated workflows.
- [ ] Result verification.

---

# PHASE 27 — INTERACTION FALLBACK STACK

Порядок:

**structured MCP tool → native API → CLI → browser automation → GUI/computer-use**

- [ ] API adapters.
- [ ] Browser automation.
- [ ] Persistent browser session.
- [ ] GUI provider.
- [ ] Screenshot state.
- [ ] Vision integration.
- [ ] Time/action limits.
- [ ] Lease/policy.
- [ ] Recovery after UI change.

Remote Desktop становится fallback capability, а не основной архитектурой.

---

# PHASE 28 — PERSONAL DATA CONNECTORS

Подключаемые источники:

- [ ] Google Drive.
- [ ] Dropbox.
- [ ] iCloud where possible.
- [ ] Local storage.
- [ ] NAS.
- [ ] Git.
- [ ] Future providers.

Принцип:

**connector → scoped auth → metadata/index → bounded retrieval**

---

# PHASE 29 — USER MODEL

MCPshka постепенно должна понимать пользователя.

Не психологический профиль, а практическую модель:

- [ ] Preferred working style.
- [ ] Risk tolerance.
- [ ] Common commands.
- [ ] Notification preferences.
- [ ] Project priorities.
- [ ] Device preferences.
- [ ] Typical workflows.
- [ ] Corrections.
- [ ] Repeated dislikes.
- [ ] Common goals.

Модель должна быть:

- inspectable;
- editable;
- deletable;
- portable.

---

# PHASE 30 — ANALYTICS

- [ ] Reliability trends.
- [ ] Incident frequency.
- [ ] Recovery success rate.
- [ ] User intervention frequency.
- [ ] Project progress.
- [ ] Resource trends.
- [ ] AI provider effectiveness.
- [ ] Repeated failure causes.
- [ ] Automation opportunities.
- [ ] ML prediction quality.

---

# PHASE 31 — NOTIFICATIONS

Сообщать только важное.

Пример:

> Потерян основной VPN path. MCPshka сохранила резервный доступ, восстановила VPN, проверила управление и продолжила workflow. Рекомендуется AI review incident record.

- [ ] Severity.
- [ ] Deduplication.
- [ ] Quiet mode.
- [ ] Recovery notice.
- [ ] Incident complete.
- [ ] Approval request.
- [ ] AI-review suggestion.
- [ ] No spam.

---

# PHASE 32 — PROJECT INTELLIGENCE

- [x] Project detection.
- [ ] ROADMAP parsing.
- [x] Dirty tree detection.
- [ ] Incomplete work detection.
- [x] Test profile.
- [x] Build profile.
- [x] Deploy profile.
- [x] Verify profile.
- [ ] Project health.
- [ ] Dependency knowledge.
- [ ] Durable current item.

---

# PHASE 33 — AUTONOMOUS ROADMAP ENGINE

Команда:

> «Проверь и продолжай ROADMAP до пункта N».

означает:

**inspect
→ reconcile
→ recover
→ select
→ implement
→ test
→ AI/ML review
→ commit
→ build
→ deploy
→ reconnect
→ verify
→ rollback if needed
→ cleanup
→ learn
→ update knowledge
→ mark DONE
→ next**

---

# PHASE 34 — AUTONOMOUS LONG-RUN MODE

Для поручений:

> «Работай до утра».

- [ ] Durable authorization.
- [ ] Scope boundary.
- [ ] Resource budgets.
- [ ] Periodic health.
- [ ] Progress state.
- [ ] Recovery.
- [ ] Provider fallback.
- [ ] AI handoff.
- [ ] Final report.
- [ ] User notification.

---

# PHASE 35 — SECURITY & ISOLATION

- [ ] Dedicated OS user.
- [ ] Narrow sudo broker.
- [x] Capability policy.
- [x] Filesystem containment.
- [ ] Secret isolation.
- [x] Approval tokens.
- [ ] AI roles.
- [ ] Device roles.
- [x] cgroups/systemd scopes.
- [ ] CPU/RAM/I/O limits.
- [ ] Disk quotas.
- [x] Audit.

---

# PHASE 36 — ML SAFETY

ML recommendations никогда не должны напрямую обходить policy.

- [ ] Confidence threshold.
- [ ] Explanation/evidence.
- [ ] Historical validation.
- [ ] Drift detection.
- [ ] Model rollback.
- [ ] Human/AI verification for high-risk changes.
- [ ] Training dataset provenance.
- [ ] Avoid feedback loops.
- [ ] Never train blindly on failed assumptions.

---

# PHASE 37 — ML COMPUTE STRATEGY

H96 не превращать в ML workstation.

Порядок:

1. rules/statistics locally;
2. lightweight ML locally;
3. heavier inference on capable node;
4. external AI provider where appropriate.

- [ ] Model size budgets.
- [ ] CPU limits.
- [ ] RAM limits.
- [ ] Inference timeout.
- [ ] Offload.
- [ ] Cache.
- [ ] Hardware-aware provider selection.

---

# PHASE 38 — VISION COMPUTE STRATEGY

Для vision:

- [ ] Local lightweight preprocessing.
- [ ] Screenshot/frame sampling.
- [ ] No continuous unnecessary video inference.
- [ ] Event-triggered analysis.
- [ ] Remote vision model fallback.
- [ ] Privacy boundaries.
- [ ] Storage limits.
- [ ] Automatic evidence cleanup.

---

# PHASE 39 — OBSERVABILITY

- [ ] MCPshka health.
- [ ] Node health.
- [ ] Workflows.
- [ ] Jobs.
- [ ] Deployments.
- [ ] Providers.
- [ ] ML models.
- [ ] Vision jobs.
- [ ] Knowledge/index health.
- [ ] Mesh state.
- [ ] Failures.
- [ ] Recovery effectiveness.

---

# PHASE 40 — H96 RESOURCE DISCIPLINE

Обязательные тесты:

- [ ] Idle CPU.
- [ ] Idle RAM.
- [ ] Job overhead.
- [ ] Build load.
- [ ] ML load.
- [ ] Vision load.
- [ ] Indexing load.
- [ ] Browser load.
- [ ] DIAG interaction load.
- [ ] Disk growth.
- [ ] Long-run stability.

Не деградировать:

- HA;
- Zigbee2MQTT;
- MQTT;
- network;
- go2rtc;
- TorrServer;
- Matter.

---

# PHASE 41 — AUTHENTICATION & TRUST

- [ ] User identity.
- [ ] AI identity.
- [ ] Node identity.
- [ ] Device identity.
- [ ] Provider identity.
- [ ] Roles.
- [ ] Lease.
- [ ] Revocation.
- [ ] Token rotation.
- [ ] OAuth adapters.
- [ ] Trust graph.

---

# PHASE 42 — PACKAGING

- [ ] ARM64.
- [ ] AMD64.
- [ ] Reproducible builds.
- [ ] Git hash.
- [ ] Checksums.
- [x] Atomic update.
- [x] Rollback.
- [ ] Debian.
- [ ] Astra Linux.
- [ ] Other Linux where practical.
- [x] Clean install.
- [x] Clean uninstall.
- [ ] Migration tests.

---

# PHASE 43 — QUALITY & CHAOS

- [x] Unit tests.
- [ ] Integration tests.
- [x] Race tests.
- [ ] Fuzz.
- [ ] Malformed MCP.
- [ ] Crash tests.
- [ ] Reconnect tests.
- [ ] Network loss.
- [ ] Disk full.
- [ ] OOM/resource pressure.
- [ ] Failed deploy.
- [ ] Failed rollback.
- [ ] Multi-node partition.
- [ ] Provider outage.
- [ ] ML failure.
- [ ] Vision failure.
- [ ] Long autonomous run.

---

# PHASE 44 — COMPANION MODE

Финальный пользовательский слой.

MCPshka:

- знает инфраструктуру;
- понимает пользователя;
- помнит историю;
- видит проекты;
- видит проблемы;
- замечает аномалии;
- учится на прошлых решениях;
- понимает изображения и UI;
- вызывает DIAG;
- привлекает разные AI;
- выполняет действия;
- восстанавливается;
- объясняет важное;
- продолжает работу автономно.

---

# PHASE 45 — PROVIDER SWITCHING TEST

Боевой сценарий:

1. ChatGPT управляет MCPshka.
2. Пользователь выбирает GigaChat/Claude/другой AI.
3. Новый provider проходит auth.
4. MCPshka выдаёт разрешённый portable context.
5. Новый AI индексирует релевантные знания.
6. Получает infrastructure graph.
7. Получает user model.
8. Получает active workflows/incidents.
9. Продолжает работу без потери контекста.

### DONE

Конкретный AI действительно становится сменным компонентом.

---

# PHASE 46 — ULTIMATE AUTONOMY TEST

Пользователь говорит:

> «Разберись, что происходит. Если безопасно — исправь. Если не хватает данных — подключи DIAG. Если сомневаешься — спроси другие AI. Учитывай прошлые ошибки. Не потеряй доступ. Потом продолжи проекты».

Система сама:

**understands
→ retrieves memory
→ inspects
→ detects anomalies
→ uses ML
→ uses vision if needed
→ asks LANE for network state/control when relevant
→ asks DIAG for deep evidence when relevant
→ asks other AI
→ assesses risk
→ acts
→ verifies
→ recovers
→ learns
→ updates memory
→ continues**

---

# North Star

MCPshka считается зрелой не тогда, когда у неё много tools.

Она зрелая, когда она способна:

**помнить → понимать → видеть → прогнозировать → действовать → восстанавливаться → учиться → передавать контекст → продолжать**

независимо от того, какой AI сегодня находится «за рулём».

---

# Не делать

MCPshka не должна:

- зависеть от одного AI;
- становиться unrestricted root shell;
- дублировать DIAG;
- бездумно собирать всё подряд;
- обучаться на неподтверждённых выводах;
- позволять ML обходить policy;
- жертвовать control plane ради выполнения команды;
- запускать тяжёлое ML/vision на H96 без необходимости;
- превращаться в монолит;
- хранить знания только внутри конкретного AI-чата.

---

# Итоговая формула

**AI сменяем.**

**MCPshka постоянна.**

**LANE управляет сетью и сохраняет сетевую связность.**

**DIAG исследует.**

**ML учится на опыте.**

**Vision даёт глаза.**

**Knowledge даёт память.**

**Risk Engine удерживает систему от глупостей.**

**Workflow Engine доводит работу до конца.**

**Mesh объединяет устройства.**

**Пользователь остаётся владельцем всей системы и всех знаний.**
