# Цикл фазы roadmap (любой проект)

1. `project_context path=<repo>` — текущий пункт roadmap, lease, jobs, git.
2. Проект не подключён (`project_profile` ошибка) → `project_onboard_preview`, затем `project_onboard` (тест-команда проекта; для репозитория root владелец запускает `packaging/native/adopt-repo.sh NAME`).
3. `project_lease_acquire` (сохрани ключ и токен) → работа: `fs_read`/`fs_patch`/`fs_write` с `lease_token`.
4. Коммит изменений фазы (git через инструменты проекта или exec_start с lease_token), дерево чистое.
5. `project_test path=<repo>` → `job_wait` до конца → при FAIL читай `job_output`, исправляй, коммить, повторяй.
6. `phase_gate path=<repo> phase=<Pxx>` → `verdict`:
   - PASS → отметь фазу в ROADMAP проекта коммитом и **сразу переходи к следующей**;
   - BLOCKED → выполняй `next_action`.
7. Деплой приложения — по профилю проекта (если есть), затем проверка.
8. `project_lease_release`. Итоговая сводка — одна, в конце.

Ночной режим (без чата): `roadmap_run` — MCPshka сама крутит этот цикл: агент Codex, при его лимите — Claude Code (и наоборот), ожидание сброса лимитов в пределах бюджета; утром — отчёт `roadmap_run_status`.

Передать задачу другому агенту: `agent_task agent=codex|claude path=<repo> prompt=<самодостаточная задача>` → `agent_task_status`. Оба агента видят одни и те же инструменты MCPshka.
