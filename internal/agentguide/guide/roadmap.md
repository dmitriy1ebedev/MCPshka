# Цикл фазы roadmap (любой проект)

1. `project_context path=<repo>` — текущий пункт roadmap, lease, jobs, git.
2. Проект не подключён (`project_profile` ошибка) → `project_onboard_preview`, затем `project_onboard` (тест-команда проекта; для репозитория root владелец запускает `packaging/native/adopt-repo.sh NAME`).
3. `project_lease_acquire` (сохрани ключ и токен) → работа: `fs_read`/`fs_patch`/`fs_write` с `lease_token`.
4. Коммит изменений фазы (`project_commit` с lease_token), дерево чистое.
5. `project_test path=<repo>` → `job_wait` до конца → при FAIL читай `job_output`, исправляй, коммить, повторяй.
6. `phase_checkpoint_record path=<repo> phase=<Pxx>` — каждый критерий приёмки фазы из ROADMAP со статусом и доказательством (`job:<id>` прошедшей проверки этого проекта или `knowledge:<id>`); без чекпоинта гейт даёт MISSING — общий тест доказывает код, а не фазу.
7. `phase_gate path=<repo> phase=<Pxx>` → `verdict`:
   - PASS → отметь фазу в ROADMAP проекта коммитом и **сразу переходи к следующей**;
   - BLOCKED → выполняй `next_action`.
8. Деплой приложения — по профилю проекта (если есть), затем проверка.
9. `project_lease_release`. Итоговая сводка — одна, в конце.

Этот цикл выполняешь ты сам в чате — это основной путь. Ночной режим (только по прямому указанию человека): `roadmap_run` — MCPshka крутит этот цикл руками агента Codex, при его лимите — Claude Code (и наоборот), ожидание сброса лимитов в пределах бюджета; утром — отчёт `roadmap_run_status`.

Передать задачу агенту (только по прямому указанию человека): `agent_task agent=codex|claude path=<repo> prompt=<самодостаточная задача>` → `agent_task_status`. Оба агента видят одни и те же инструменты MCPshka.
