# MCPshka 0.5.1 — гибкие таймауты на всём пути и доказательства для больших репозиториев

Дата: 2026-11-03. База: main 00ebd76 (0.5.0) + 7ffe322 (правка ChatGPT в проходе DIAG Tier 2).

## Исправлено
- **BUG-20261103-24.** 0.5.0 подняла бюджет DIAG P25 до 1944 с по истории, но `executor.PrepareTreeTest`, `PrepareRecipeTest` и `AbandonRecipePreparation` ещё сверялись с 1800: подготовка отвергалась, задание mw0sqrk1-5 оставалось UNKNOWN, а отмена отвергала тот же бюджет. Коммит 7ffe322 (ChatGPT): `validRecipeTimeout` на `budget.CeilingSeconds`, регрессия на 1944 с.
- **Системная защита.** `internal/budget/ceiling_guard_test.go` — `TestNoNumericTimeoutCapsInJobChain`: любой `timeout/ttl… > N` числом в пакетах цепочки заданий — ошибка теста; исключение одно (`rootbroker/approved_task.go`, свой контракт 10..1800 с).
- **BUG-20261103-25.** `projectlease.retirementGit` держал вывод в 8 КиБ — проверка подмодулей (`ls-files --format=%(objectmode)`, 7 байт на файл) ломалась на ~1170 файлах. Теперь все Git-чтения восстановления и отставки аренды под одним бюджетом `recoveryGitOutputBudget` (2 МиБ); переполнение называет бюджет. Тест на репозитории из 3000 файлов.

## После установки
- DIAG: сверить задание mw0sqrk1-5 (отмена принимает 1944 с), повторить полную матрицу P25.

## Проверка
- go test: budget (NoNumericTimeoutCaps), projectlease (Recovery*), executor (RecipeTimeoutBoundaries с 1944), rootbroker; CI GitVerse.
