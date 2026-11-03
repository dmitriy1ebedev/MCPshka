# Changelog

Формат: [Keep a Changelog](https://keepachangelog.com/ru/1.1.0/), версии — [SemVer](https://semver.org/lang/ru/).
Подробности каждого выпуска — `docs/releases/RELEASE_<версия>.md`, баги — `BUGLOG.md`.

## [Unreleased]

## [0.5.1] — 2026-11-03

### Исправлено
- Гибкий бюджет больше 1800 с принимается на всём пути sealed-теста: подготовка recipe/tree и отмена неудачной подготовки сверялись со старым числом 1800, бюджет 1944 с отвергался до запуска, а задание оставалось UNKNOWN (BUG-20261103-24; правка ChatGPT в DIAG-проходе).
- Системно: тест-сторож запрещает числовые потолки таймаута в пакетах цепочки заданий (executor, rootbroker, workbenchruntime, pipeline, jobs, projectjobs, projectprofile, integrationqueue, mcpserver) — только `budget.CeilingSeconds`; исключения перечислены с причиной.
- Задание с неудачной sealed-подготовкой больше не висит немым UNKNOWN: если доказанно мёртвую подготовку не удаётся закрыть, `job_status` называет причину отказа.
- Журнал собственных временных юнитов MCPshka (`mcpshka-executor-…`, `integration-…`, `release-apply-…`, `lease-recovery-…`, `recipe-…`, `storage-…`, `agent-task-…`) читается `journal_read` без отдельной Face ID-задачи; юнит входа Codex исключён.
- Аренда не протухает: предъявленный токен держателя сам обновляет устаревший heartbeat (вместо LEASE_HEARTBEAT_STALE и ручного `project_lease_heartbeat`), а задание, запущенное держателем, продлевает аренду каждые 2 мин, пока работает (не дольше потолка 6 ч).
- «Подключения»: адрес после входа в облако принимается в любом виде — без `http://` (так копирует Safari на iPhone), только хвост `?state=…&code=…`, закодированный; карточка Codex показывает «подключено» по `codex login status`; формы Mail.ru/WebDAV/S3 больше не растягивают поля, на телефоне поля и кнопки во всю ширину и одной высоты (отзыв владельца 03.11).
- Face ID-ссылки короткие (`/approval/8dc1037d`) и не обрезаются переносом строки в Termius; страница `/approval/` без номера открывает последнее ожидающее подтверждение — её можно держать закладкой. Обрезанная длинная ссылка тоже находит своё подтверждение (BUG-20261103-31).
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
