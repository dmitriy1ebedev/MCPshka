# Когда застряло

| Симптом | Действие |
|---|---|
| Ответ потерян, lease «чужой» сразу после твоего acquire | Повтори `project_lease_acquire` с тем же `path`, `owner`, `idempotency_key` — вернётся тот же токен |
| `interactive fence unavailable: HOLD` | Владелец: `project_lease_admin_fence_preview` → `project_lease_admin_fence_repair` (Face ID) |
| job `unknown` | `job_status` сверяет; брошенная подготовка теста закрывается FAILED сама через 2 мин |
| тест `timed_out` | Перезапусти `project_test` без `timeout_seconds`; вывод при таймауте частичный, с пометкой `[mcpshka]` |
| `missing ...` в тесте проекта | Зависимость вне коммита (venv/кэш) — добавь в профиль `runtime_paths`/`env` |
| `CLIENT_SCHEMA_STALE`, инструмента нет в списке | Попроси владельца обновить подключение MCPshka; временно — `job_status` вместо `job_wait` |
| деплой `broker.sock: i/o timeout` | `project_context`: если `deployment_pending=false`, повтори деплой с новым ключом |
| lease держит закончившийся чат/агент (heartbeat >2 ч) | Владелец: `project_lease_admin_stale_preview` → `project_lease_admin_stale_release` (Face ID) |
| интеграция: `executor-canary canary-fence` отказал «no recorded result» | Дождись результата (`executor_runtime_status` до появления result), потом fence; прервать сознательно — `canary-abort` |
| лимит Codex/Claude | Передай задачу другому агенту: `agent_task agent=claude|codex`; ночной прогон переключается сам |
| `fatal: Unable to create .git/index.lock: File exists` | `project_git_unlock path=<repo>` (lock старше 30 мин, git не запущен; если держишь lease — передай `lease_token`) |
| HOLD без понятной причины | Это баг MCPshka: сообщи владельцу текст ошибки, инструмент, id; не обходи |

Полный список граблей — `docs/BUGS.md` в репозитории MCPshka.
