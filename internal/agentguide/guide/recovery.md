# Когда застряло

Начни с `project_context path=…` и `project_lease_status`: занятый worktree не блокирует независимый sibling-worktree. DIAG и другие проекты используют один lifecycle; имя проекта не даёт административных прав.

| Ситуация | Безопасный следующий шаг |
|---|---|
| Потерян ответ acquire | Повтори ТОЧНО прежние `path`, `owner`, `idempotency_key`: вернётся текущий токен; stale receipt не воскрешает прежний lease |
| Новый чат продолжает работу владельца | Восстанови прежний acquire по его ключу; обнови heartbeat своим токеном. Для добровольной передачи останови прежнего писателя и вызови `project_lease_resume path, token, owner, idempotency_key`: токен/execution ротируются, generation растёт, файлы сохраняются |
| Совпадает только семейство owner, токена/ключа нет | Имя не является полномочием. Удалённый чат молчит ≥ 30 мин (или его agent_task закончился) → Face ID `project_lease_admin_stale_preview` → `project_lease_admin_stale_release`; иначе HOLD `remote_holder_recently_active` с временем. Не создавай копию в `/tmp` |
| Доказано завершение PID+start-time+boot владельца | `project_lease_admin_stale_preview` → `project_lease_admin_stale_release` с тем же планом; ожидания 2 ч нет. Нужны также полная проверка процессов, jobs и deployment |
| Владелец удалённый/legacy и не привязан к процессу | Даже старый heartbeat не доказывает смерть. Face ID → recovery preview; `blockers`, `disposition`, `next_action` называют недостающие доказательства. Независимый оператор должен установить root-owned 0500 fence source/common Git; без него HOLD |
| Recovery preview READY | `project_lease_admin_recover` с неизменённым планом и ключом. Передача — атомарный CAS + аудит; прежний токен теряет права. OS fence и writer gate остаются закрыты до независимой сверки оператором |
| Незакоммиченная работа при sealed recovery | План пинит SHA-256 сырых файлов и исходного index. Перед CAS создаётся локальная ветка `mcpshka-recovery/<journal_id>` с `worktree.tar`; архив проверяется чтением обратно. Исходные файлы/index не меняются. Лимит 64 MiB и 10000 путей; ignored-файлы остаются на месте. Recovery-ветку не публиковать |
| Test job имеет другой `pin.lease_id` | Executor pin изолированного теста — отдельная идентичность. Сверяй его через job/executor status; он не заменяет интерактивный writer lease |
| Тест завершился или упал | Это не завершение чата. Дождись подтверждения освобождения ресурсов job; lease завершай своим токеном после checkpoint |
| `interactive fence unavailable` | `project_lease_admin_fence_preview` → `project_lease_admin_fence_repair` (Face ID); lock-файлы вручную не удалять |
| `unknown`, timeout, разрыв соединения | Исход UNKNOWN: сверяй `job_status` / `project_deploy_status` / `mutation_probe`; затем повторяй тот же запрос с тем же ключом. Новый ключ до сверки не создавай |
| `CLIENT_SCHEMA_STALE` | `tool_resolve` → `tool_invoke` с точной схемой; обновление подключения необязательно |
| Тест `timed_out` | Дождись сверки/освобождения ресурсов; следующий `project_test` без `timeout_seconds`, с новым ключом только после подтверждённого завершения |
| `missing …` в тесте | Зависимость вне коммита: профиль `runtime_paths`/`env`; не копия репозитория |

Классы отказов дополнены `disposition`: `transient` — сверить оборванную операцию; `needs_approval` — требуется активная административная сессия/approval; `no_authority` — политика не даёт полномочий; `blocker` — недостаёт проверяемых условий. `OWNER_BUSY`, `FAILED_VERIFIED`, stale receipt и UNKNOWN сами по себе не разрешают перехват или новый mutation key. Следуй `next_safe_action`/`next_action`; выполняй независимую работу, пока зависимый scope занят.

Подробности и статус кандидатов — `docs/BUGS.md` и локальный ROADMAP. Face ID даёт полномочия, но не подменяет fencing и доказательства отсутствия писателя.
