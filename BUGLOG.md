# Журнал багов MCPshka

Как заводить и закрывать — `docs/BUGS.md`; рабочий реестр — таблица «Реестр багов» в локальном ROADMAP.
Здесь — итог по выпускам: симптом → причина → где исправлено.

| ID | Симптом | Причина | Исправлено |
|---|---|---|---|
| BUG-20261103-1 | `integration_publish_main` → «fast-forward outcome UNKNOWN» | неотслеживаемый файл в checkout на месте файла кандидата; HOLD без кода | 0.3.1 |
| BUG-20261103-2 | MosHub CI image: `unshare(CLONE_NEWUSER): Operation not permitted` | раннер GitVerse сам в user namespace: buildah падает и от root (0.3.1 не помог, run 1997867) | после 0.3.2: `assemble.sh` без RUN (crane) |
| BUG-20261103-3 | правка `moshub-ci-image.yml` не пересобирает образ | путь самого воркфлоу не входил в `paths`; dispatch с ref=ветка исполняет main | 0.3.2 |
| BUG-20261103-4 | каждый `roadmap_run` Lane с 01.11 — UNKNOWN «no roadmap phases» | sealed `roadmapscan` принимал только `## P0 — `, Lane пишет `## P0: ` | 0.3.1 |
| BUG-20261103-5 | `forge_ci` с ошибкой ввода «съедал» ключ: повтор → already used / UNKNOWN | слой мутаций оставлял квитанцию PENDING при любой ошибке обработчика | 0.3.2 (`failure.Rejected`/`RejectedAs` + `idempotency.Discard` в слое мутаций и в `idempotency.Run`) |
| BUG-20261103-6 | `project_verify` ok=false «working tree is dirty» на чистом проде | неотслеживаемые локальные docs считались грязью, хотя публикация их игнорирует | 0.3.2 |
| BUG-20261103-7 | `release_local` десятки вызовов COLLECTING без прогресса | образы читаются чанками 32 КиБ по 40 с на вызов; не сказано, что `release_apply` уже можно | 0.3.2 (прогресс + `next_action`) |
| BUG-20261103-8 | нативные тесты core129 падают на раннере | проверка резерва диска читала реальный tmpfs `/tmp` (1.9 ГБ) | 0.3.2 (заглушка statvfs + тест отказа) |
| BUG-20261103-9 | аренда Lane висит «busy, ждать держателя» после остановки прогона | держатель (исчезнувший workflow job / остановленный roadmap_run) не может отпустить, статус не называл путь | 0.3.2 (`orphaned` + stale path) |
| BUG-20261103-10 | после push в GitHub — root-файлы в `.git` сервисного репо | GitHub push/fetch шёл от root по SSH (у mcpshka нет ключа) | 0.3.2 (`forge_ci provider=github`) |
| BUG-20261103-11 | `knowledge_write` с временем в будущем «съедал» ключ: повтор → already used | ошибка валидации не помечалась как отказ без эффекта | 0.4.0 |
| BUG-20261103-12 | `project_test`/`project_run` BLOCKED: брошенные разрешения executor ждали владельца (аудит ChatGPT 03.11) | закрыть доказанно брошенное мог только Face ID-reconcile | 0.4.0 (самоочистка `executor-self-heal` раз в 15 мин) |
| BUG-20261103-13 | `host_triage`: `openvpn@mandatory` critical + совет `journal_read`, которому юнит недоступен | пропускались только inactive+disabled, masked — нет | 0.4.0 |
| BUG-20261103-14 | `tool_forge audit`: `no_contract` у `integration_ship` и `tool_invoke` | диспетчеры без своей мутации не отличались от инструментов без контракта | 0.4.0 |
| BUG-20261103-15 | сборка MosHub CI-образа: push в `registry-hub.mos.ru` → 401 (run 1999339) | секрет `MOSHUB_REGISTRY_TOKEN` в GitVerse от 23.10 устарел; токен H96 push разрешает | OPEN — владелец обновляет секрет в GitVerse |
