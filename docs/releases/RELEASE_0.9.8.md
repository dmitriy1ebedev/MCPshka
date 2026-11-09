# MCPshka 0.9.8

## Баги
- MCP-158 (Lane): `forge_ci provider=gitverse mode=rerun path=/root/repos/<проект> commit=<sha>` — повторный прогон CI проекта на том же коммите (workflow_dispatch, без force-push; main зеркала должен уже быть этим коммитом). `mode=status` помечает `infra:true`, если упала сама площадка (HTTP 502/503/504 при загрузке Python/Go, DNS), и сразу даёт `next` с rerun.
- Раннер не брал задания на GigaIDE: агент ставил sqlite3/PyYAML только через sudo, которого там нет. Агент v3 качает sqlite3 (sqlite.org) и PyYAML (`pip --target`) сам в папку раннера рядом с ключом; Go и инструменты больше не теряются при очистке `~`.
- `runner_task`/`runner_status` сразу говорят, почему задачу некому взять (`live runners lack sqlite3…`, `no runner seen`), а не через 10 мин NO_RUNNER.

## Балансировка (DIAG P34: «нет sealed-теста HEAD, H96 перегружен»)
- `phase_gate` при отсутствии теста HEAD читает CI проекта сам и называет одно следующее действие: CI идёт → ждать; сбой площадки → rerun; есть `.gitverse/workflows` → publish; живой раннер → `runner_task`; `project_test` на H96 — последним.
- Гайд `runners`: rerun, infra, «выполни next из phase_gate».

## Не вошло
- MCP-103 — нужна сторона Lane (план затронутых путей, `laned`).
- Запасной CI для самой MCPshka (GitHub/SourceCraft/МосХаб при сбое GitVerse) и шардирование тестов — 0.9.9.
