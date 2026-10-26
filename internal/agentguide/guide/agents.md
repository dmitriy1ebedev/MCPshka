
# Агенты MCPshka

- **Статус:** `agent_task_status id=<id>` (running / done / failed / quota с reset_at / interrupted). Прогресс проекта: `git -c safe.directory='*' -C /root/repos/<проект> log --oneline -8`, `roadmap_next path=/root/repos/<проект>`.
- **Вход/переподключение:** `project_context` → lease/jobs/deploy probes → checkpoint. Секрет lease и ключ acquire передавать только доверенным каналом; имя семейства owner не является аутентификацией. Новый чат может повторить прежний acquire, затем heartbeat; добровольная передача — `project_lease_resume` после остановки прежнего писателя. Совпадающий ключ возвращает того же successor, stale receipt не возвращает власть.
- **Брошенный lease:** нет правила «подождать 2 ч». Точно связанный умерший PID/start-time/boot + отсутствие процессов/jobs/deploy → admin stale preview/release сразу. Неизвестный удалённый/legacy владелец → Face ID recovery preview и независимый OS fence; отсутствие jobs, lifecycle hints и старый heartbeat не доказывают смерть. HOLD возвращает конкретные blockers/next_action.
- **Завершение:** падение теста не завершает владельца. После проверки результата и сверки ресурсов сохрани checkpoint; освободи только свой lease. Перехват ротирует execution/token и повышает generation, прежний токен не может писать/обновляться/освобождать successor.
- **Параллельная работа:** только управляемые независимые worktree; не копии в `/tmp`, не второй писатель в занятом scope. Общая Git authority требует отдельного внимания при OS fencing.
- **Только с согласия владельца** (правило 12): предложи агента и жди «да», если он не назван в сообщении владельца.
- **Запуск:** `agent_task agent=codex|claude path=/root/repos/<проект> admin_session_id=<Face ID> prompt=…`. Выбор: Claude делит лимит с основной сессией — при своей тяжёлой работе брать Codex. Прерванную ребутом задачу продолжать `resume_of=<id>`.
- **Промпт агенту** (самодостаточный, ≤ 1 экрана): проект и путь; «сначала mcpshka_guide topic=rules и topic=roadmap»; что закрыто (последняя фаза с коммитом и PASS); текущая фаза и незакоммиченный WIP, если есть; критерий — `project_test` на чистом HEAD + `phase_gate PASS` + запись приёмки в ROADMAP по образцу прошлых фаз; затем следующие фазы при load < 6; стоп только на настоящем блокере; в конце отчёт.
- DIAG: фазы P01…, приёмка — блок «**Приёмка ГГГГ-ММ-ДД:**» под фазой.
