# MCPshka 0.19.8

Выпуск 30.11: возвращён R1 (исход действий без ложного UNKNOWN), влит распил executor (Codex D), пункты R-тира R2/R3/R7/R8/R10.

## Исход действий (R1, вернулся)
- Вынутый из 0.19.7 R1 снова в ядре. service_action, docker_action, ha_service_call, project_commit, git_provider_change, opencore_publish повторяют PENDING тем же ключом: их обработчики ведут свой журнал (effectreconcile.Run) и не выполняют действие второй раз.
- Наблюдатель бэкапа HA подключается через ha_tools.go — ядро не импортирует домашнее дополнение.

## Распил executor (Codex D)
- Очистка релизов → internal/releasecleanup, сверка устаревших разрешений → internal/stalepermit, образы кандидатов → internal/candidateimage. Правки Codex C (сохранение образов всех оставляемых версий, scratch и .lock старше суток) перенесены в новый пакет. executor: 9700 → 7635 строк.

## R-тир
- **R2:** `mcpshka lease-reset <проект>` — снимает блокировку, только если держатель доказанно мёртв и дерево чистое и в main; от root перезапускается как mcpshka. Автоснятие таких lease — через 30 мин (было 2 ч). Фраза «сбрось блокировку» ведёт в stale_preview.
- **R3:** фраза «продли Face ID» ведёт в admin_session_prepare (её и предлагает пуш за 2 ч до конца окна).
- **R7:** VPS/mesh-карточки MCP-080/081/094/095/099 → P3 DEFERRED (VPS выведен 09.11); Codex C и D влиты.
- **R8:** отказ distributed-плана DISTRIBUTED_PLAN_REFUSED называет до 10 находок «файл:строка:вид» без выдержки.
- **R10:** тесты и документы без личных значений (38 файлов); страж TestNoOwnerIdentifiersInTestsAndDocs на хосте с приватными правилами.

## H96
- Полный `motd` (router-dashboard) в git: тревоги CPU/диска не дублируют строку хоста, упавшие юниты «имя ×N», напоминание режется по слову.
