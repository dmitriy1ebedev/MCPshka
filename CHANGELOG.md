# Changelog

Формат: [Keep a Changelog](https://keepachangelog.com/ru/1.1.0/), версии — [SemVer](https://semver.org/lang/ru/).
Подробности каждого выпуска — `docs/releases/RELEASE_<версия>.md`, баги — `BUGLOG.md`.

## [Unreleased]

## [0.13.2] — 2026-11-15

### Изменено
- P5.3/P5.4 (Codex): сеть важнее сборок. Сборки, тесты, агенты и воркеры исполнителя идут в общем `mcpshka-heavy.slice` (Nice 10, IO idle); домашние службы (docker, containerd, dnsmasq, tailscaled, laned, lane-*) находятся по живому хосту и получают приоритет. `mcpshka-broker home-priority --startup/--rollback` пишет drop-in-ы с резервной копией и `set-property --runtime`, без перезапуска служб; вызывается при обновлении (откат при неудаче) и в install-broker.sh. `project_verify` сообщает расхождение приоритетов.

## [0.13.1] — 2026-11-14

### Добавлено
- MCP-187: страница «Плагины» (`/connections/plugins`): подключить другой MCP-сервер по адресу или из магазина (MCP Registry), вход OAuth или токеном, статистика и журнал вызовов с отредактированными аргументами. Чаты находят инструменты подключённых серверов через `plugin_tools` и вызывают `plugin_call` / `tool_invoke <сервер>.<инструмент>` — без @; меняющие — только в окне Face ID. `plugin_sync` раскладывает приложения чата: «уже умеет MCPshka» / «подключить» / «нужен свой вход» / «только в чате».
- MCP-188 (Codex): собранный пакет `project_pipeline` принимает любой инструмент — `pipeline:<путь>` в inputs/args `approved_task_prepare`, `{artifact:<путь>}` в рецепте `project_release`, `artifact_get repo+path`; путь и SHA-256 закрепляются в Face ID. Общий `allow_downgrade` + `target_version`. Нет артефакта — `next_safe_action: project_pipeline stages=[package]`.

### Исправлено
- MCP-190: `release_apply` после удачной установки отвечал «staging failed» с пустой причиной — установщик перезапускал брокер, пока тот ждал ответа стадии. Отчёт воркера теперь сохраняется в файл и читается брокером.
- Sealed module-тест: установка MOTD (`install.sh`) не ставила рендерер `router-motd-compact.awk` (тест проходил только на H96, где он уже был) и проверяла цветной снимок; проверки `.github`/`.vscode`/`.gitlab-ci.yml` в runner_wake пропускаются вне полного дерева (снимок модуля их не несёт).

## [0.13.0] — 2026-11-14

### Изменено
- Крупный рефакторинг без изменения поведения (Codex): семейства инструментов вынесены из `internal/mcpserver` в `internal/tools/*` (clientcatalog, cloud, root_task, health, issues, forge, recovery, integration, capability, project workflow, filesystem, host, network, orchestration, tool_forge, release, task_plan, owner automation, knowledge, admin). `mcpserver` 17 478 → 9 998 строк; из rootbroker и executor вынесено по две подсистемы. Снимок `tools/list` совпадает байт в байт; protectedcore и archlint расширены на вынесенные пакеты. `webos_deploy` — в `internal/tools/webosops`, юнит выпуска DIAG — в `diagprovider`, `heavyqueue.Queue.Run` — общий «дождись очереди и выполни»; снимок `tools/list` при расхождении пишет фактический каталог в `.got` для сверки.

### Добавлено
- MCP-187: MCPshka — клиентский хаб других MCP-серверов (`internal/mcphub`): каталог, OAuth, журнал вызовов, защита от утечки токенов владельца.
- `forge_ci`: режим «только код» — `.mcpshka/publish.json {"mode":"code_only"}` публикует на CI-площадку один снимок без истории, README, docs и changelog; status/rerun находят его по исходному коммиту.
- `project_commit delete=[…]`: удаление файлов и коммит удалений без rm и сырого git.
- `webos_deploy`: ставит проверенный экспорт пайплайна этого HEAD (`source`), `allow_downgrade`; правила ИИ — «делай сразу» вместо разговоров об обходах (MCP-188).

### Исправлено
- Шлюз H96 задыхался под сборками (load 14, у домашних устройств «ничего не грузит»): сборка выпуска DIAG шла без пониженного веса CPU и мимо очереди тяжёлых задач. Теперь CPUWeight=20/IOWeight=10 и `heavyqueue` как у всех тяжёлых задач.
- `agent_task` с путём worktree отклонялся в preflight (POLICY_DENIED) — согласие на репозиторий теперь покрывает его worktree.
- `project_run` на запрещённой политикой стадии профиля называет `next_safe_action: project_pipeline` вместо голого POLICY_DENIED; проверка путей записи — там, где виден `/root` (MCP-188).
- Агенты: lease возвращается, когда юнит неизвестной попытки исчез (MCP-186); повтор чтения памяти, убитого своим бюджетом.

## [0.12.9] — 2026-11-13

### Добавлено
- `agent_task worktree:true`: задача сама создаёт `/root/repos/wt/<repo>-agent-<id>` на ветке `agent/<id>` и не берёт lease основного checkout (P26).
- `agent_task_status`: `done` только при новых коммитах после `head_before` и PASS `project_test` этого HEAD, иначе `done_unverified` с причиной (P26).
- `providers_status`/`agent_task_status`: квота провайдера (EXHAUSTED с reset_at, UNKNOWN без подтверждения) и его идентичность; исчерпанная квота не помечает задачу failed; `phase_gate` не принимает AI-ревью как PASS (P13).
- События «ждёт Face ID» по каждому ожидающему admin_session/approval с дедупом и закрытием после подтверждения; ссылка и следующий безопасный шаг у событий; серверное состояние доставки (pending → sent/failed, ограниченный повтор). Push-канала по-прежнему нет (P18).
- `release_apply_status`, `mission_status`: planned_step, observed_state, hold_reason, safe_parallel_work, freshness, checkpoint_ref (P18).
- `project_test` без packages для Go сам берёт пакеты из диффа к merge-base и их обратные зависимости; причина — в plan.reason (P24). `project_context.source_chain`: исходник → CI → кандидат → установлено (P24).
- `issue_get/issue_create`: fingerprint ошибки, похожие инциденты с suggested_actions; риск по истории только растёт (P19).
- `tool_usage.work`: тренды за 7/30 дней (инциденты, успех восстановлений, ручные вмешательства) и находимость инструментов (P23).
- Ограниченный ремонт поискового индекса в серверном тике с проверкой и эскалацией (P15). Отдельный индекс capabilities и delta каталога в `tool_resolve` (P11). Матрица сбоев workflow — тестами на живом коде (P7).

### Исправлено
- `agent_task` с путём worktree отказывал в проде: брокер работает с `ProtectHome` и не видит `/root/repos`. Теперь сервер сам находит репозиторий worktree и передаёт брокеру оба пути; раннер повторно сверяет их.
- `project_test` для Go больше не обрывается собственным 10-минутным таймаутом go test под нагрузкой: сроки ведёт сторож задания.
- `agent_task_cancel` не освобождал lease задачи («kept: trusted root SQLite operator required»). Теперь освобождает через брокер, как `project_lease_admin_stale_release`.

## [0.12.8] — 2026-11-13

### Добавлено
- Лента событий владельцу в `owner_portal.events` (ROADMAP P18): severity, дедуп, тихие часы, «восстановилось» закрывает открытое; источники — автовыпуск (старт, ждёт Face ID, сбой, готово) и устаревший бэкап. Переполненная лента сама чистит старое.
- `state_backup_status.recovery`: возраст проверенной точки восстановления, последний drill, число копий, битые снимки — с источником и временем (P23).
- `project_context.drift` для MCPshka: «в проде» в ROADMAP против /healthz, брокер против контроллера, кандидат против прода (P24).
- Детерминированный хеш каталога `catalog_sha256` в `capabilities_bootstrap` и `client_catalog_status`, бюджет размера схем tools/list (P30).
- `recovery_diagnosis`: классы LEASE_BUSY при успешной аутентификации, legacy_owner_unbound, historical_deploy_unknown, broker_incompatible, provider_quota_exhausted — с безопасным планом и запретами (P15).

### Исправлено
- `agent_task` с путём worktree отказывал «agent_consent requires one immediate repository»: согласие проверялось по самому пути worktree. Теперь worktree проверяется как его репозиторий.

## [0.12.7] — 2026-11-13

### Исправлено
- ChatGPT больше не блокирует `project_commit` и другие записывающие инструменты до вызова (MCP-185): незаданные подсказки MCP `destructiveHint`/`openWorldHint` по спецификации значат «разрушительный, внешний мир». Теперь `openWorldHint` выставлен у каждого записывающего инструмента (true — только у тех, кто ходит наружу), а ветка разработки (commit, test, build, worktree, lease, checkpoint, roadmap_close, issue_*, memory_write) помечена неразрушительной и идемпотентной.
- Отказ `WORKTREE_DIRTY` следующим шагом называет `project_commit`, а не `git_status`.
- `agent_task_cancel` работал только на бумаге: брокер (без CAP_DAC_OVERRIDE, `/var/lib/mcpshka` для него только для чтения) падал с «permission denied» на записи задачи. Теперь брокер лишь останавливает юниты, запись пишет сервер, и lease, оставленный отменённой задачей, освобождается тем же вызовом.
- `agent_task resume_of` больше не держит HOLD «task lease cleanup unverified», если хранилище lease уже не держит его за этой задачей.
- `agent_task` принимает worktree `/root/repos/wt/<имя>`: задача берёт lease и работает именно в нём, согласие владельца на репозиторий покрывает его worktree. Раньше агент получал lease основного checkout и не мог писать в свой worktree.
- Файлы задач агентов создаются с группой mcpshka (984), а не 994 (sgx).
- `release_apply action=queue` больше не требует `build_permit`/`test_permit` в схеме: они нужны только для установки сразу.
- Автовыпуск не шлёт владельцу «ждёт Face ID», когда просто не удался вызов `admin_session_status`: это повтор, а не отсутствие окна.

### Добавлено
- `issue_get` возвращает `recoveries`: принятые похожие карточки с коммитом, приёмкой и уроком — что помогло в прошлый раз (ROADMAP P19).
- host_triage: предупреждение `anomaly`, когда нагрузка, свободная память, своп или major faults хоста за последние минуты выбиваются из его же последних суток (робастный z-score по медиане/MAD) и не похожи на тот же час вчера (ROADMAP P20). Точки раз в минуту пишет homeguard, 26 ч в `/run`.
- `tool_usage.work`: миссии принятые/начатые, брошенные lease (heartbeat старше 2 ч), операции, застрявшие в pending дольше 15 мин, — с источником и полнотой (ROADMAP P23, `internal/workmetrics`).

## [0.12.6] — 2026-11-13

### Добавлено
- Дом впереди тяжёлого (ROADMAP P5/P8): у всей тяжёлой работы один класс — sealed-тесты, roadmap_run, agent_task и scope заданий `project_test`/`project_build` получают `CPUWeight=20`, `IOWeight=10`; дом (docker, containerd, контейнеры Z2M/MQTT/HA) — 1000/1000.
- Веса обратимы: `/etc/mcpshka/home-priority-off` сразу возвращает юнитам значения загрузки; `project_verify` показывает дрейф весов (проверка `home_priority`, на выпуск не влияет).
- homeguard меряет MQTT: публикует в mosquitto и ждёт своё же сообщение (`mosquitto_rr` через Docker Engine API, без CLI); нет эха за 3 с или дольше 2 с — дом degraded, тяжёлая очередь ждёт. Мост Zigbee2MQTT `offline` — тоже degraded. В `owner_portal` — индикатор «Дом: Zigbee/MQTT» с временем эха.
- `release_apply_status`: стадии `implementation_complete`/`integrated`/`production_verified`/`accepted` раздельно и цепочка версий (commit → CI-permit → кандидат → установлено → откат).
- Сторож заводит карточку P2, когда одну и ту же команду запускают через `exec_start` 5+ раз за сутки: нужен нативный инструмент.
- Тест каталога: каждый инструмент, который называют гайды MCPshka и скиллы, существует и не заменён.

### Изменено
- `docker inspect` брокера (`docker_status`, `docker_inspect`) — через сокет Engine API (MCP-164).

## [0.12.5] — 2026-11-13

### Изменено
- Тихий хост (MCP-164, MCP-159): брокер и сервер читают состояние юнитов systemd по одному постоянному соединению D-Bus (`internal/unitbus`, без новых зависимостей) вместо запуска `systemctl show` — здоровье исполнителей, fence, scope заданий, control path, `service_status`, опросы выпусков и миссий. Вывод побайтно как у systemctl (тест сверяет на живом хосте); всё, что пакет не умеет написать точно, по-прежнему идёт в systemctl. Выключатель — `MCPSHKA_UNITBUS=0`.
- Список контейнеров у брокера (`docker ps`, ~23 раза в минуту) и проверки homeguard Zigbee2MQTT/MQTT идут через сокет Docker Engine API, а не CLI `docker`.

### Добавлено
- host_triage: предупреждение `memory_budget`, когда службам нужно больше памяти, чем есть RAM (анонимная + выгруженная по cgroup v2), с самыми тяжёлыми юнитами — до того, как хост уйдёт в своп (MCP-159).

### Исправлено
- Напоминание об остановленном автовыпуске («Автовыпуск 0.11.10» в MOTD и SessionStart) закрывается само, когда следующий автовыпуск доходит до прода.

## [0.12.4] — 2026-11-13

### Исправлено
- Яндекс.Диск: «быстрый способ» через приложение rclone убран — с 11.10.2026 Яндекс отвечает ему 410 на любой список файлов. «Подключить» на «Подключениях» для Яндекса и Google ведёт в мастер своего приложения (`docs/releases/RELEASE_0.12.4.md`).
- Брокер в покое запускал ~108 процессов sqlite3 в минуту: каждое открытие базы исполнителя проверяло схему четырьмя отдельными sqlite3. Проверки идут по постоянному соединению (MCP-164).
- Упаковка туннеля Face ID и справка `providers` называют новый адрес `pristavka…ts.net`.

## [0.12.3] — 2026-11-13

### Исправлено
- ИИ-чат (ChatGPT, Claude) после входа по Face ID получал «403 invalid Host header» на `/mcp`: защита библиотеки MCP отклоняла публичное имя узла на локальном сокете портала (`docs/releases/RELEASE_0.12.3.md`).

## [0.12.2] — 2026-11-13

### Исправлено
- Сверка зависшей операции облака не отличала «папки нет» от «не удалось прочитать»: rclone при отсутствующем пути молчит и отвечает кодом выхода 3/4. Теперь код выхода учитывается (`docs/releases/RELEASE_0.12.2.md`).

## [0.12.1] — 2026-11-12

Найдено на живой приёмке 0.12.0 — `docs/releases/RELEASE_0.12.1.md`.

### Исправлено
- Операция облака с неизвестным исходом больше не блокирует все следующие: MCPshka читает облако и сама закрывает её как выполненную или несостоявшуюся (MCP-165).
- Автовыпуск после DONE убирает за собой: чистое рабочее дерево влитой ветки без чужого lease и неупакованные объекты git (MCP-170).
- `approved_task`: команда, завершившаяся кодом 1 без вывода, объясняет, что это «ничего не найдено», а не отказ в доступе (MCP-177).
- `doc_edit` принимает очевидные имена операций (`heading`, `paragraph`, `table`, `values`), а на неизвестную отвечает списком допустимых.

## [0.12.0] — 2026-11-12

«Документы и облака» — `docs/releases/RELEASE_0.12.0.md`.

### Добавлено
- `doc_inspect`, `doc_edit`, `doc_preview`: чтение и правка документов Office и LibreOffice (таблицы, текст, макросы, диаграммы, предпросмотр) через LibreOffice на H96.
- Мастер подключения облака по ссылке `storage_connect`: шаги, адрес возврата и ввод ключей приложения в браузере; быстрый путь для Яндекс.Диска и Dropbox.
- Живая проверка `storage_auth_status provider=…`; `storage_upload document=…`.

### Исправлено
- `capabilities_bootstrap` не считает служебный `broker_install` отказом («1 не авторизован» в ChatGPT); давно молчащий клиент не портит здоровье каталога (MCP-181).
- Снимок не публикуется на MosHub без раннеров в сети; гонка в тесте `ownerweb`.
- Три падавшие проверки GitHub (гонка, тест блокировки выпуска не от root, фикстура восстановления lease).
- `journal_read` для служб Lane (MCP-182); Google Drive запрашивает весь Диск.

## [0.11.5] — 2026-11-11

20 пунктов бэклога ROADMAP (17 кодом, 3 приняты по тестам) — `docs/releases/RELEASE_0.11.5.md`.

### Добавлено
- `fs_find`: статусы `completed/partial/max_results/timed_out/failed`, `cursor`, `regex`, `ignore`, `timeout_ms`, счётчики пропусков и примеры недоступных путей.
- `fs_read files=[…]`: до 16 файлов за вызов, неизменившийся (тот же SHA-256) возвращается без текста.
- `tool_resolve format=ts` (TS-декларации вместо JSON Schema) и `failure_history`.
- `tool_usage`: `success_rate`, `recovery_rate`, `overall`, `chains`, `source`, `complete`.
- `tool_forge action=audit`: `report` — каталог в числах.
- `project_context.roadmap_progress`: прогресс и противоречия приёмки ROADMAP.
- Память: `memory_recall id/kind/tag`, `memory_write forget/erase`, вид `preference`, `mcpshka memory-export`, `mcpshka memory-import-file`.
- `trust: UNTRUSTED` в ответах `browser_run` и `browser_screenshot`.

### Изменено
- Поиск по файлам — один проход на Go; ripgrep больше не используется.
- TS-декларации, помощники папок, сводки статистики и аудита вынесены из `mcpserver` в свои пакеты.

## [0.11.4] — 2026-11-10

### Исправлено
- Вопросы к записям (`memory_write questions`/`question_sets`, `mcpshka memory-questions`) переиндексируют только свои записи; полная пересборка индекса (`memory-vectors`) получает 2 минуты вместо 8 с. В проде 0.11.3 запись вопросов падала «memory sqlite: signal: killed». Подробно: `docs/releases/RELEASE_0.11.4.md`.

## [0.11.3] — 2026-11-10

### Добавлено
- Экзамен памяти (65 вопросов в бинарнике): `mcpshka memory-eval`, проверка `memory_exam` в `phase_gate` (R@1 ≥ 0,85, R@3 ≥ 0,95).
- Вопросы-синонимы к записям: `memory_write record.questions` и `question_sets`, `memory_recall without_questions`, `mcpshka memory-questions`.
- Поиск по смыслу: векторы слов navec (обучены вне H96), `mcpshka memory-vectors`, слияние со словами через RRF.
- MCPshka слышит «вспомни / поищи в базе»: правило в инструкциях сервера и `topic=rules`, хук Claude Code `packaging/claude/`.
- Выжимка архивов чатов: `memory-inbox` → куски → `memory_recall inbox=true` → `memory_write`, `mcpshka memory-inbox`, покрытие в `memory-brief`.
- Единый шаблон ROADMAP и словарь терминов (`roadmapstyle`): `project_context.roadmap_style`, `phase_gate roadmap_style` (WARN), орфография документов в CI.

### Изменено
- MCP-163: дубли `docker_restart`, `service_restart`, `service_logs` удалены (→ `docker_action`/`service_action action=restart`, `journal_read`); 37 не используемых инструментов убраны из `tools/list` (вызываются по имени, `tool_invoke`, `tool_resolve`); бюджет каталога 250.
- Память: веса колонок BM25, RRF k=4, стоп-слова и словарь владельца («мспишка», «лиз», «гит», «фейс айди»…); экзамен R@1 0,62 → 0,877, R@3 0,86 → 0,985.
- Старые разделы журналов в памяти — вид `archive`; повторный импорт закрывает исчезнувшие разделы.

### Исправлено
- MCP-168: `memory-import` из недоступного или пустого каталога — ошибка, а не «0 файлов».
- Автовыпуск (`release_apply action=queue`) вставал на SHIP: `integration_ship` не вызывался по имени (`tool_invoke`, сторож).
- MCP-169: `mission_status` показывает 16 самых срочных из 256 наблюдений (`omitted`), а не `unknown` при переполнении. Подробно: `docs/releases/RELEASE_0.11.3.md`.

## [0.11.2] — 2026-11-10

### Добавлено
- `release_apply action=queue` (ход — `release_apply_status.queue`) — автовыпуск: сторож в сервере сам ведёт CI → вливание → сборку → установку → проверку в Face ID-окне поставившего, ждёт окно с напоминанием, итог пишет в память.
- Ночная консолидация памяти (дубли, сводки дня/недели), `mcpshka memory-consolidate`; последняя сводка в `memory-brief`.

### Исправлено
- `mission_status` не уходит в `unknown` из-за любого идущего job и освобождённых lease; причина неполноты — поле `incomplete`.
- Ранжирование памяти: RRF k=10, канон ×1.1. Подробно: `docs/releases/RELEASE_0.11.2.md`. Выпуски 0.10.2–0.11.1 — в `docs/releases/`.

## [0.10.1] — 2026-11-09

### Исправлено
- `code_run` регистрируется через addTool: виден через `tool_invoke` и считается read_only (в 0.10.0 — «unknown tool»).
- Автоприёмка закрывает и fixed-карточки без release, если их коммит — предок коммита запущенного выпуска.
- Code Mode: паника инструмента — ошибка сценария, а не падение сервера; аргументы приходят как JSON.

## [0.10.0] — 2026-11-09

### Добавлено
- `code_run` — Code Mode: один JS-сценарий цепляет read-only инструменты (goja, лимиты, без мутаций).
- Карточки сами: сторож заводит их по host_triage, `Fixes MCP-NNN` + выпуск принимает их; fixed-карточки уже работающих выпусков закрываются.
- MCP-159: `memory_thrash`/`memory_low` держат тяжёлую очередь и видны в host_triage; WARN журнала в /run.

### Исправлено
- Брокер читает state.db через долгоживущий sqlite3 (было ~700 запусков в минуту).
- Google Drive (`storage_*`): причина отказа rclone вместо `FENCED_UNKNOWN`.
- MCP-160: `service_action restart` с каскадом (RequiredBy/BoundBy/ConsistsOf); границы `diag_investigation_start` в схеме.
- `project_context` для ROADMAP Lane (`### Приоритет L0 —`). Подробно: `docs/releases/RELEASE_0.10.0.md`.

## [0.9.9] — 2026-11-09

### Добавлено
- `forge_ci mode=wait path=`: одно задание ждёт CI проекта до итога — чат держит задачу через `job_wait`.
- Дом важнее тяжёлого: брокер ставит CPU/IO-веса дому и потолок консолям ИИ, проба Z2M/MQTT держит тяжёлую очередь, `host_triage` показывает «zigbee/mqtt».
- `project_test` в очереди H96 называет свободный раннер.

### Исправлено
- Правила гайда согласованы (ожидание ≠ конец хода, один порядок прогонов CI → раннер → H96, гейт фазы).
- `infra:true` для «Unexpected HTTP response: 504». Подробно: `docs/releases/RELEASE_0.9.9.md`.

## [0.9.8] — 2026-11-09

### Исправлено
- MCP-158: повтор CI проекта `forge_ci mode=rerun path=`; `infra:true` для сбоев площадки.
- Раннер на GigaIDE: sqlite3/PyYAML без sudo, `runner_task` сразу называет недостающее.
- `phase_gate` сам называет следующий тест вне H96 (CI → раннер → `project_test`).
- MCP-103: `mutation_preflight effective=next_boot` для Lane.

### Добавлено
- `integration_ship evidence=auto`: GitHub — запасной CI при сбое площадки GitVerse.
- Полный набор тестов на GitVerse — 3 параллельных шарда. Подробно: `docs/releases/RELEASE_0.9.8.md`.

## [0.8.1] — 2026-11-05

### Исправлено
- MCP-144: `mcpshka.service` больше не работает из каталога защищённого репозитория (`WorkingDirectory=/root/repos`): сам прод не мешает доказать, что держатель брошенного lease исчез.
- `integration_ship`: ошибка про `ROADMAP.md` называет проверенный путь и подсказывает передать корень репозитория, а не worktree.
- MCP-143, MCP-085, MCP-001: см. `docs/releases/RELEASE_0.8.1.md`.

## [0.7.3] — 2026-11-04

### Исправлено
- MCP-126: уведомление tools/list_changed для действующей MCP-сессии и точный список новых инструментов/схем в CLIENT_SCHEMA_STALE. Переподключение после рестарта остаётся ответственностью клиента.
- MCP-127/MCP-128: регрессии потолка timeout и Git proof зафиксированы тестами; длительный DIAG и полный sealed прогон требуют независимой приёмки.
- MCP-129: обновление ресурсов root broker отдельным systemd drop-in с точным backup и rollback без перезаписи broker.json; project_verify проверяет ресурсный дрейф.
- MCP-131: короткие уникальные Face ID-ссылки для prepare/begin, при коллизии префикс удлиняется.
- MCP-134: некорректные критерии phase_checkpoint_record отклоняются до создания квитанции.
- MCP-136: PROJECT_BUSY и «admission in progress» — отказ без эффекта: квитанция освобождается, тот же вызов (тот же ключ) можно повторить; integration_ship больше не застревает на UNKNOWN ключе воркера.
- MCP-135: запрос с исчерпанным бюджетом не запускает обработчик (CONTEXT_DEADLINE без эффекта); PENDING fs_patch/fs_write снимается повтором того же вызова, если файл доказывает, что запись не легла (SHA совпадает) и другого вызова с ключом нет.


## [0.7.2] — 2026-11-04

### Исправлено
- Пробы контрактов мутаций получают аргументы по собственной схеме: недостающие поля берутся из входа мутации. `phase_checkpoint_record` больше не падает на «path is empty» (MCP-132), как раньше `issue_*` (MCP-130).
- При старте сервер проверяет все контракты: если пробе не хватает обязательного поля, которого нет во входе мутации, сервер не стартует и CI падает. Битый контракт больше не доедет до прода.
- Сбой before-пробы на свежем ключе освобождает ключ («nothing was done, the same call may be repeated») вместо вечного UNKNOWN.
- Цикл фазы (`topic=roadmap`) и шаблон задания агенту: шаг `phase_checkpoint_record` перед `phase_gate`.

## [0.7.1] — 2026-11-04

### Исправлено
- `issue_update`, `issue_accept`, `issue_dispatch` отказывали «before probe failed: issue not found»: проба контракта `issue_get` не получала id карточки (MCP-130).
- Номер карточки восстановления брокера в коде и журналах — MCP-125 (MCP-118 в реестре занят).

## [0.7.0] — 2026-11-04

### Добавлено
- «Проблемы»: реестр карточек MCP-NNN внутри MCPshka (страница `/connections/issues` и инструменты `issue_*`) вместо markdown-файла вне Git. Приоритеты, статусы, фильтры, кнопка «В работу» (agent_task с карточкой и опытом из базы знаний), связь с коммитом и выпуском, закрытие только приёмкой с проверенным доказательством; урок пишется в базу знаний. Импорт реестра r20.
- `phase_checkpoint_record` — критерии приёмки фазы с доказательствами; `phase_gate` различает CODE_TEST_PASS и PHASE_ACCEPTED.
- OAuth issuer по хосту запроса (адрес Lane, `MCPSHKA_OAUTH_ALIASES`).
- «Яндекс Диск по паролю приложения» на «Подключениях».
- «MCP-порт через Lane»: карточка на «Подключениях» находит Lane на этой машине, подключает MCPshka по одноразовому коду (подтверждение в панели Lane) и показывает публичный адрес с кнопкой «Скопировать для ChatGPT/Claude»; «Новый ключ», «Удалить». Модуль `internal/lanelink`, контракт `docs/LANE_MCP_PORT.md`. Авторизация остаётся за MCPshka.

### Исправлено
- Брокер не перепроверяет закрытые интеграции на каждом проходе; бюджет на запись; health показывает сбои восстановления (MCP-125).
- `phase_gate` фазы без чекпоинта — BLOCKED (MCP-119); запись в занятый проект — `PROJECT_BUSY` (MCP-121); CPU-бюджет следует wall-таймауту (MCP-122); журналы `diagd` читаются, вывод маскируется (MCP-123); прогресс идущего sealed-теста (MCP-124); страница Face ID после подтверждения (MCP-112); `job_wait` не отвергает большой timeout (MCP-117).
- Юнит брокера: приоритет CPU/IO над тестами (MCP-120).

## [0.6.0] — 2026-11-04

### Изменено
- Перегрузка H96 оценивается гибко: вместо load1 > 1.5 на ядро — сглаженное число готовых к работе процессов (EWMA 30 с) с гистерезисом (занято с 1.5/ядро, свободно ниже 1.2/ядро) и жёстким потолком load1 > 3/ядро. Ожидание диска больше не считается занятостью CPU. Одно правило для очереди тяжёлых работ, локального выпуска и host_triage (BUG-20261104-35).
- Клиент root broker: медленный ответ — признак перегрузки, а не отказа. Окно параллельных запросов адаптивное (AIMD: старт 8, максимум 16, при медленном ответе вдвое меньше), при нехватке места до срока — `BROKER_BUSY` без отправки; размыкатель цепи срабатывает только на отказы соединения. Срок по умолчанию растёт с нагрузкой (35 с × 1..2) (BUG-20261104-35).

### Добавлено
- GitHub — полноценная площадка CI: `integration_ship evidence=ci` публикует снимок, открывает PR и ждёт прогон; `forge_ci provider=github mode=pr`.
- `forge_ci provider=moshub mode=rerun` — повтор упавшего конвейера снимка.
- Истёкшее Face ID-подтверждение админ-сессии продлевается в пределах своего поколения — не нужно начинать сессию заново.

### Исправлено
- Прямой коммит в main защищённого репозитория MCPshka запрещён (`project_commit`): main двигается только через integration_ship. Расхождение головы в READY называет причину — «цель сдвинута вне вливания» (BUG-20261104-36).
- `forge_ci provider=gitverse mode=status` при больше чем 150 прогонах: найденный прогон снимка в листинге «новые первыми» достаточен — то же правило, что в проверке на Go; ship больше не висит в CI_RUNNING (BUG-20261104-38).
- Ключ идемпотентности шагов integration_ship включает ID элемента: повторное вливание того же коммита новым элементом не получает чужой результат; ошибка восстановления воркера показывает его вывод (BUG-20261104-37).


## [0.5.1] — 2026-11-03

### Исправлено
- Гибкий бюджет больше 1800 с принимается на всём пути sealed-теста: подготовка recipe/tree и отмена неудачной подготовки сверялись со старым числом 1800, бюджет 1944 с отвергался до запуска, а задание оставалось UNKNOWN (BUG-20261103-24; правка ChatGPT в DIAG-проходе).
- Системно: тест-сторож запрещает числовые потолки таймаута в пакетах цепочки заданий (executor, rootbroker, workbenchruntime, pipeline, jobs, projectjobs, projectprofile, integrationqueue, mcpserver) — только `budget.CeilingSeconds`; исключения перечислены с причиной.
- Задание с неудачной sealed-подготовкой больше не висит немым UNKNOWN: если доказанно мёртвую подготовку не удаётся закрыть, `job_status` называет причину отказа.
- Журнал собственных временных юнитов MCPshka (`mcpshka-executor-…`, `integration-…`, `release-apply-…`, `lease-recovery-…`, `recipe-…`, `storage-…`, `agent-task-…`) читается `journal_read` без отдельной Face ID-задачи; юнит входа Codex исключён.
- Аренда не протухает: предъявленный токен держателя сам обновляет устаревший heartbeat (вместо LEASE_HEARTBEAT_STALE и ручного `project_lease_heartbeat`), а задание, запущенное держателем, продлевает аренду каждые 2 мин, пока работает (не дольше потолка 6 ч).
- «Подключения»: адрес после входа в облако принимается в любом виде — без `http://` (так копирует Safari на iPhone), только хвост `?state=…&code=…`, закодированный; карточка Codex показывает «подключено» по `codex login status`; формы Mail.ru/WebDAV/S3 больше не растягивают поля, на телефоне поля и кнопки во всю ширину и одной высоты (отзыв владельца 03.11).
- Face ID-ссылки короткие (`/approval/8dc1037d`) и не обрезаются переносом строки в Termius; страница `/approval/` без номера открывает последнее ожидающее подтверждение — её можно держать закладкой. Обрезанная длинная ссылка тоже находит своё подтверждение (BUG-20261103-31).
- Вливание с доказательством GitVerse больше не застревает на «incomplete GitVerse run listing», когда прогонов в репозитории больше 150: найденный на первой странице прогон снимка достаточен, если GitVerse отдаёт список от новых к старым (BUG-20261103-32).
- Запасной путь вливания через полный тест на H96 (evidence=module) снова проходит: тест инвариантов больше не требует docs/, которых нет в снимке исходников (BUG-20261103-33).
- «Git proof overflow» при восстановлении аренды: доказательства (ls-files и др.) растут вместе с репозиторием, теперь у них один бюджет 2 МиБ с остальными Git-чтениями восстановления, а не 8 КиБ (BUG-20261103-25).

## [0.5.0] — 2026-11-03

### Добавлено
- **Облака одной кнопкой.** «Подключить» открывает обычный вход в Google Диск, Яндекс Диск, Dropbox или OneDrive (встроенное приложение rclone, `rclone authorize` на H96). После входа браузер показывает пустую страницу 127.0.0.1 — её адрес один раз вставляется в поле, статус становится «подключено». Своё OAuth-приложение — в «Дополнительно».
- **OneDrive** в хранилище (`storage_*`): токен + `drive_id`/`drive_type` из Microsoft Graph.
- **Бывшие «скоро» теперь работают:** Mail.ru Облако и WebDAV/Nextcloud (PROPFIND), S3 (Yandex Object Storage и совместимые, подпись SigV4), ntfy, Tailscale (API key), Cloudflare (`tokens/verify`), restic (репозиторий и пароль), токен агентов Claude Code (`claude setup-token`, проверка формата). Каждое — форма с проверкой у сервиса перед сохранением; секреты не возвращаются, пустое поле секрета оставляет сохранённый.
- MosHub: кнопка «Записать в секреты CI GitVerse» — сохранённый токен MosHub уходит в `MOSHUB_REGISTRY_TOKEN` по нажатию владельца.
- `packaging/tunnel/mcpshka-faceid.caddy` — конфигурация публичного входа портала с путями «Подключений».

- **Гибкие таймауты для всех действий** (`internal/budget`, по образцу Temporal, CircleCI `no_output_timeout`, Buildkite и p95-бюджетов CI). Бюджет задания: явный запрос, но не меньше, чем такие же прогоны шли раньше (p95 последних 30 успешных × 2 + 2 мин); без запроса — по истории или умолчанию; нагрузка H96 растягивает бюджет до ×2. Сторож тишины: задание без вывода, CPU и записи на диск дольше трети бюджета (20–60 мин) снимается сразу с причиной «stalled». Задание, которое на исходе бюджета ещё работает, продлевается на половину бюджета (не меньше 10 мин), CPU-лимит растёт вместе с ним. Один потолок 6 ч для всех слоёв (jobs, executor, Workbench, root broker, pipeline). `project_test` пишет решение в `plan.reason`; профильный таймаут — умолчание, а не потолок (BUG-20261103-22).
- **CI ведёт сама MCPshka.** `integration_ship evidence=gitverse` сам публикует снимок на GitVerse, раздаёт его на MosHub и GitHub, ждёт прогон (CI_PUBLISHED → CI_RUNNING → дальше) и останавливается на CI_FAILED с выдержкой из лога; после вливания сам зеркалит main на GitVerse, GitHub и SourceCraft. Сборка образа MosHub сама записывает новый digest в `MOSHUB_CI_IMAGE` (BUG-20261103-23).

### Изменено
- Разработку ведёт ИИ в чате через инструменты MCPshka (`fs_*`, `project_commit`, `project_test`, `phase_gate`); Codex/Claude (`agent_task`, `roadmap_run`) — необязательные помощники, только по прямому указанию человека (BUG-20261103-20).
- `roadmap_run_status`: прогон, после которого был новый прогон того же проекта, помечен `superseded_by` и не требует действий (BUG-20261103-19).

### Исправлено
- Вход Codex с «Подключений» запускается (BUG-20261103-16).
- Ложное DEGRADED «resources» по короткому окну замеров диска (BUG-20261103-18).
- MosHub CI-образ: trixie (git ≥ 2.44), python3-yaml, digest проверяется при сборке (BUG-20261103-17).

## [0.4.0] — 2026-11-03

### Добавлено
- **«Подключения»** — страница настроек на публичном HTTPS-адресе портала (`/connections`, ссылка в `owner_portal`). Вход — один Face ID (scope `connections_portal`, грант привязан к секрету в cookie браузера), сессия 30 минут с любого устройства, iPhone тоже: localhost для входа больше не нужен.
  - Токены GitHub, GitVerse, MosHub, SourceCraft, GitFlic, Home Assistant и Telegram-бота: сначала проверка у провайдера (аккаунт, права, срок), затем атомарная запись 0400 для сервиса. Страница секрет не возвращает — только аккаунт, права, срок и последние 4 символа; кнопка «Проверить сейчас».
  - Облака Google Диск, Яндекс Диск, Dropbox: ввод OAuth-приложения (client id/secret, redirect URI показан) и «Подключить» — OAuth с callback на портале, токен уходит в root-хранилище.
  - Codex: «Войти по коду» — `codex login --device-auth` в фиксированном юните (root broker `agent-login`), на страницу выводятся только ссылка и одноразовый код; «Статус» показывает строку `codex login status`.
  - Каталог по смыслу: код и CI, облака, ИИ-агенты, дом, уведомления, сеть, бэкапы; запланированные (OneDrive, Mail.ru, WebDAV, S3, Claude-токен агентов, ntfy, Tailscale, Cloudflare, restic) показаны с назначением.
- Самоочистка executor: раз в 15 минут контроллер просит root broker (`executor-self-heal`) закрыть доказанно брошенные разрешения (старше часа, без юнита и процессов, запись закреплена SHA-256, доказательство перепроверяется под блокировкой) — тот же путь, что Face ID-`executor_admin_stale_reconcile`, авторизация `self-heal:proven-abandoned-permits:v1`. Процессы не убиваются; недоказуемое остаётся владельцу. `project_test`/`project_run` больше не стоят BLOCKED до прихода владельца (BUG-20261103-12).

### Исправлено
- `knowledge_write`: отказ валидации (время в будущем, лимит, неизвестное действие) больше не сжигает `idempotency_key` (BUG-20261103-11).
- `host_triage`: замаскированный юнит (`openvpn@mandatory`, выведен MCP-106) не считается критической неисправностью и не отправляет в `journal_read` (BUG-20261103-13).
- `tool_forge audit`: `integration_ship` и `tool_invoke` — диспетчеры без собственной мутации, их шаги идут под контрактами вызываемых инструментов; аудит больше не пишет `no_contract` (BUG-20261103-14).
- MosHub offline CI image собирается без RUN-шагов (`packaging/moshub/ci-image/assemble.sh`: база golang + один слой с пакетами bookworm, пользователем moshub и кэшем модулей, `crane append`). Сборка от root через buildah в 0.3.1 не помогла: раннеры GitVerse сами живут в user namespace (BUG-20261103-2).
- `forge_ci provider=github status` судит каждый workflow по его последнему прогону: dispatch, отменённый более новым (concurrency), больше не даёт observed_fail.

## [0.3.2] — 2026-11-03

### Исправлено
- Отказ мутации, после которого заведомо ничего не произошло (ошибка ввода `forge_ci`, HOLD `integration_publish_main` до merge, устаревший heartbeat своей аренды — OWNER_BUSY, lease_token не той аренды при старте job), больше не съедает `idempotency_key`: квитанция PENDING снимается, повтор с тем же ключом проходит (BUG-20261103-5).
- `project_verify` больше не валит `git_clean` из-за неотслеживаемых локальных файлов (они не публикуются); грязными считаются только отслеживаемые изменения или обрезанный статус (BUG-20261103-6).
- `release_local` на стадии COLLECTING показывает, сколько МиБ образов собрано, и `next_action`: после fence можно сразу `release_apply` (BUG-20261103-7).
- Нативные тесты core129 не зависят от свободного места в `/tmp` раннера (BUG-20261103-8).
- `project_lease_status` распознаёт аренду, чей держатель не может её отпустить (job workflow исчез или roadmap_run остановлен): `writer_scope_state=orphaned`, `next_action` — stale preview/release вместо вечного «ждать держателя» (BUG-20261103-9).
- Воркфлоу MosHub CI-образа перезапускается и при правке самого себя (BUG-20261103-3).

### Добавлено
- `forge_ci provider=github` (plan/publish/mirror/status): от сервисного пользователя mcpshka по HTTPS с его токеном, без root и SSH; status читает Actions-прогоны точного коммита (BUG-20261103-10).
- `CHANGELOG.md`, `BUGLOG.md`.

## [0.3.1] — 2026-11-03

### Исправлено
- `roadmap_run` для Lane: заголовки `## P0: …` принимаются sealed-разбором ROADMAP (BUG-20261103-4).
- `integration_publish_main`: коллизия с неотслеживаемым файлом называется до merge (`CHECKOUT_UNTRACKED_COLLISION`), HOLD типизированы (BUG-20261103-1).
- MosHub offline CI image собирается от root на раннерах GitVerse (BUG-20261103-2).

### Изменено
- CI fan-out: GitVerse — единственный полный шлюз, MosHub и GitHub получают свою race-долю по весу пакетов (`packaging/ci/shard.py`), GitHub — ещё fuzz и ARM64. `docs/CI_FANOUT.md`.

## [0.3.0] — 2026-11-02

- Закрыты 125 карточек реестра r20 одним выпуском; подробности — `docs/releases/RELEASE_0.3.0.md`.
