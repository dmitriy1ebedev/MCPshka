# MCPshka → DIAG Tier 2: дефекты и требования на исправление

**Дата:** 2026-11-04, H96 / Armbian / MCPshka `0.6.0` (проверено `capabilities_bootstrap`).  
**Цель:** восстановить надёжную прямую разработку DIAG через MCPshka, без обязательных Codex/Claude, с одним конечным релизом DIAG `0.2.39`.  
**Статус документа:** передача разработчику; не является подтверждением, что все перечисленные дефекты есть в последней сборке. «ACTIVE» — воспроизведено на текущем контуре, «HISTORICAL» — зафиксировано ранее, требуется регрессия, «INVESTIGATE» — подозрение, не доказанная первопричина.  
**Безопасность:** не останавливать активные задания, не удалять permits/manifest, не перезапускать чужие сервисы и не изменять маршрутизацию в обход fencing/lease/Face ID.

## Быстрый срез

- MCPshka `0.6.0`, broker/controller доступны, но в `mcpshka-broker.service` многократно `integration executor recovery: context deadline exceeded`.
- DIAG: `/root/repos/diag`, `main`, HEAD `40e0506cd99ce342320680ec5e5b9ac8a65a48db`, рабочее дерево чистое, исходники `0.2.39-rc.1`.
- Кандидатный full sealed test: `project_test` → `mw1sqgl1-g`, `make test`, `timeout_seconds=7200`, остаётся `running` на момент фиксации. Не дублировать! `job_output` возвращает 0 байт долгое время; статус `quiet_seconds > 1400`.
- Установленный DIAG — `0.1.25`, `diagd.service` работает. `0.2.39` **не установлен и не принят**.
- На предыдущем чистом коммите `d679ef99ee18f04398e09020f30316b32a643269` полный `make test` `mw1rarf6-8` успешно завершён, `phase_gate(P25)=PASS` после восстановления брокера.
- В `/root/repos/mcpshka` уже имеются чужие изменения и старые реестры. Их не перетирать при выполнении этой задачи.

## ACTIVE-01 — нестабильное восстановление broker/executor при длинном тесте [P0]

**Факты.** В журнале `mcpshka-broker.service` за 2026-11-04 с 08:51 до 10:48 (Москва) многократно: `integration executor recovery: context deadline exceeded` (например, 09:44:49, 10:05:26, 10:48:02). При полном тесте DIAG `mw1rarf6-8` наблюдались `connection reset by peer`, `BROKER_CIRCUIT_OPEN` и временный `UNKNOWN`. Позднее broker вернулся, root `executor_runtime_status` подтвердил тот же живой sealed permit; исходное задание завершилось `done/exit=0` без дублирования.

**Воспроизведение.** На H96 выполнить один `project_test(path=/root/repos/diag,timeout_seconds=7200)`, опрашивать `job_wait`, `job_status`, `executor_runtime_status` с ранее закреплённым permit/launch и `service_logs(mcpshka-broker.service)` на протяжении длительной матрицы. Сохранять latency, restart/invocation, нагрузку и receipts. Реальный падёж брокера/сброс подтверждён, причина (CPU starvation / блокировка / deadlock / recovery timeout) **ещё не доказана**.

**Нужно.** Развязать recovery от тяжёлого теста (bounded worker pool, изоляция, предсказуемые deadline/backoff); восстановление по durable permit/launch; `job_status/job_wait` возвращают явный `reconciling` или проверенный state вместо общего `UNKNOWN`; health не должен говорить «полностью OK», если recovery постоянно падает. Тест: длинный runner, искусственные задержки брокера, рестарт broker/tunnel, восстановление того же job ID без replay.

## ACTIVE-02 — ложноположительный `phase_gate=PASS` без фазовых доказательств [P0, релизный риск]

**Факты.** После полного теста на `d679ef99` `phase_gate(P26)` … `phase_gate(P39)` вернули `PASS`, хотя у каждой фазы было `checkpoint: INFO no checkpoint for Pxx`. Гейт фактически переиспользовал общий тест/чистый Git/pressure, а не проверил критерии ROADMAP для каждой фазы. Для P39 требуются настоящий N-day unattended H96 soak, инциденты, метрики, отсутствие воздействия на соседние сервисы.

**Воспроизведение.** Имея только один полный sealed `make test` и без фазовых receipts/soak, запросить `phase_gate(P39)`. Ранее получен `PASS` при явном `no checkpoint`.

**Нужно.** Различать `CODE_TEST_PASS` и `PHASE_ACCEPTED`. Для phase-specific DONE требовать привязанный к exact HEAD/Tier/phase перечень выполненных критериев, build/host/soak evidence с provenance и сроком годности. Без checkpoint — `INCOMPLETE`/BLOCKED, а не `PASS`. Не разрешать финальный `0.2.39` исключительно по общему `make test`. Добавить отрицательный тест P39 без N-day receipt.

## ACTIVE-03 — отсутствует потоковый прогресс многоминутного теста [P1]

**Факты.** `mw1sqgl1-g` с 2026-11-04 07:29:34Z выполняет `make test`; после более 1400 секунд `job_status` показывает `running`, `job_output(stdout)` — `0 bytes`, `quiet_seconds > 1400`. Аналогично предыдущий `mw1rarf6-8` в течение длительного времени не выдавал output, а после завершения выдал матрицу целиком. Из-за этого трудно отличить реальный прогресс от зависания или блокировки.

**Нужно.** Потоковый step/stage/progress receipt (test, vet, fuzz, race, cross-build, reproducible, manifest и пр.) со временем и текущим PID/CPU-time; неполный вывод не считать зависанием сам по себе. По каждому шагу хранить bounded stdout/stderr отдельно, устойчиво к перезапуску broker; `job_wait` не должен требовать угадывать состояние.

## ACTIVE-04 — некорректная таксономия HOLD при заведомо блокируемой записи [P1]

**Факты.** При активном sealed test `mw1rarf6-8` попытка `fs_patch` в `Makefile` отклонена: `FENCED_UNKNOWN / HOLD_REASON_UNCLASSIFIED / project job still pending: HOLD`. `mutation_probe` для ключа `diag-tier2-version-rc139-make-20261104-v1` показал `handler_failed`, `retry_allowed=true`, сообщение: `The handler refused without effect`. Т.е. **мутации не было**; это не настоящий неизвестный эффект.

**Нужно.** До постановки mutation receipt возвращать структурированный `PROJECT_BUSY` / `JOB_ACTIVE` с job_id, без страшного `FENCED_UNKNOWN`; если эффект действительно неизвестен, запретить retry до сверки. Определённая политика «нельзя писать в занятый scope» корректна и сохраняется. Negative-test: активный тест + попытка записи → ясный отказ без эффекта и без зависшего pending receipt.

## ACTIVE-05 — постоянная высокая нагрузка при полном тесте и нестабильность control plane [P1/INVESTIGATE]

**Факты.** На четырёхъядерном H96 во время матрицы `load1` поднимался до 9–12, хост давал `defer heavy jobs, over limit: CPU`, тогда же встречались recovery timeouts и разрывы broker. Некоторые одиночные `host_triage` возвращали `healthy=true` по мгновенному `runnable per CPU`, несмотря на высокий `load1`; возможно разные метрики/гистерезис.

**Нужно.** Ограничить влияние `project_test` на control plane, обеспечить отдельные CPU/IO приоритеты/резерв broker, согласованные pressure-решения `host_triage` и admission control. Протестировать H96 под искусственной нагрузкой; доказать причинную связь либо указать другие причины. Не считать высокий load автоматическим доказательством ошибки MCPshka.

## ACTIVE-06 — исторический CPU-budget не согласован с гибким wall timeout [P2/INVESTIGATE]

**Факты.** У `mw1sqgl1-g`: `timeout_seconds=7200`, но `job_status(verbose=true).cpu_time_limit_seconds=1800`. Для прошлых матриц `p95` около 28 минут. Это **может** привести к преждевременному прерыванию CPU-intensive теста, но отдельной ошибки CPU budget ещё не зафиксировано.

**Нужно.** Объяснить контракт `wall/cpu/quiet` лимитов в `plan.reason`, вычислять CPU-budget отдельно от wall и реальной квоты, проверить длительную компиляцию. Не повышать лимиты бесконтрольно; обязателен защитный cap.

## ACTIVE-07 — `CLIENT_SCHEMA_STALE` после обновлений MCPshka [P2]

**Факты.** `capabilities_bootstrap` MCPshka `0.6.0` выдаёт `client_snapshot: CLIENT_SCHEMA_STALE`, 265 зарегистрированных инструментов, 264 авторизованных. Работа возможна через `tool_resolve → tool_invoke`, но клиентский список отстаёт от реального сервера.

**Нужно.** Версионированный capability/schema handshake и корректная деградация: новые инструменты доступны без ручного перебора, ошибка отражает только недоступные версии, стабильные сигнатуры сохраняются. Проверить после обновления 0.5.0→0.5.1→0.6.0.

## ACTIVE-08 — недостаточно доступных read-only логов при сбое Workbench/DIAG [P2]

**Факты.** `service_logs(mcpshka-broker.service)` работает, но журнал transient `mcpshka-recipe-prepare-*.service` раньше блокировался allowlist и требовал `approved_task` + Face ID для обычного чтения. `service_logs(diagd.service)` 04.11 отклонён: `journal unit not allowlisted` при активном `diagd.service`.

**Нужно.** Узкий read-only endpoint диагностики по pinned job/permit/launch и диагностическому сервису с жёсткими ограничениями времени, количества строк, размера, redaction; не открывать произвольный `journalctl` или privileged shell.

## HISTORICAL-09 — старое ограничение 1800 секунд при flexible timeout [P1, ранее исправлено]

**Факты.** MCPshka `0.5.0` вычислила для P25 `timeout=1944`, но `prepare-recipe` и `AbandonRecipePreparation` отклоняли значения `>1800`. Подготовка завершалась `exit=1`, manifest отсутствовал, job `mw0sqrk1-5` переходил в `UNKNOWN`. Добавлено исправление и регрессия на 1944 с коммитом MCPshka `7ffe3226b9ebefd8ea9574e1192cf9e6a7882d8f`. В `0.5.1` job был завершён как failed, новая проверка стартовала.

**Нужно.** Удержать общий ceiling во всех prepare/observe/abandon/recovery путях. Проводить CI с 1800/1944/21600/21601 и fault injection подготовки без manifest. Состояние: вероятно устранено, **не записывать как новый текущий дефект без регрессии**.

## HISTORICAL-10 — `Git proof overflow` при полном тесте MCPshka [P2, повторно проверить]

**Факты.** После исправления 1944 отдельные тесты `internal/executor` и `internal/rootbroker` прошли, но полный `project_test` MCPshka ранее отказал на этапе Git proof: `Git proof overflow`. Сегодня на текущем `0.6.0` повторной проверки полного теста MCPshka не проводили.

**Нужно.** Проверить лимиты proof на крупных легальных деревьях без обхода целостности; error должен сообщать размер/поле/лимит, а не тупиковый отказ. Статус: historical/unverified.

## Что относится к DIAG, а НЕ к ошибке MCPshka

- `TestReleaseVersionP25` требовал `0.1.25` и сломал первую полную проверку `0.2.39-rc.1` (job `mw1sf8zx-d`, exit 2). Это ошибка теста DIAG, исправлена коммитом `40e0506cd99ce342320680ec5e5b9ac8a65a48db`, целевой тест версии PASS.
- Отсутствие подтверждений unattended N-day soak, reboot/power-loss, real Astra/H96 cases, fault injections и фазовых чекпойнтов — **незавершённая предметная приёмка DIAG**, не основание автоматически считать MCPshka сломанной.
- `0.2.39-rc.1` — только исходный кандидат. Установленный DIAG `0.1.25`; финальный `0.2.39` нельзя утверждать/ставить без T2 evidence.

## Условия принятия исправлений MCPshka

1. Непрерывный полный `project_test` 45–120 минут под управляемым давлением на H96; broker остаётся доступен, `job_wait` возвращает один и тот же job ID и доказанный terminal exit.
2. Рестарт/разрыв broker/tunnel во время executor: после reconnect тот же permit/launch корректно восстанавливается, **никаких duplicate tests** и ручной чистки.
3. Зафиксированный failed prepare или отказ admission не остаётся в `UNKNOWN` при доказанном отсутствии эффекта; `mutation_probe` содержит typed reason/retry policy.
4. `phase_gate(P39)` без фазового checkpoint и действительного N-day soak возвращает BLOCKED, даже если общий `make test` PASS.
5. Потоковые stage receipts доступны до завершения `make test`, bounded, private и durable; нет миллионов строк в ответе.
6. Проверена отдельная CPU-time политика; высокая CPU нагрузка теста не ломает служебные запросы брокера и соседние сервисы.
7. Обновлённые схемы инструментов обнаруживаются штатно, без потери предыдущих инструментов; read-only журналы доступнее, но не расширяют произвольные привилегии.
8. Выпуск MCPshka одним патч-релизом через собственные build/test/release/rollback; затем повторить DIAG test на зафиксированном commit и только по настоящему T2-GATE выпускать DIAG.

## Сохранённые идентификаторы для воспроизведения

- DIAG: `/root/repos/diag`; MCPshka: `/root/repos/mcpshka`.
- P25 test fixed: `mw1rarf6-8`, HEAD `d679ef99ee18f04398e09020f30316b32a643269`, `done/exit=0`.
- RC version test failed: `mw1sf8zx-d`, HEAD `ff6fc8523a569624c5f39661df9ed9d39b345297`, `exit=2`, причина теста версии DIAG.
- RC repeat: `mw1sqgl1-g`, HEAD `40e0506cd99ce342320680ec5e5b9ac8a65a48db`, **активен на момент фиксации**. Retain idempotency key `diag-tier2-rc139-fix-full-sealed-7200-20261104-v2`.
- Старый 0.5.0 failed prepare: `mw0sqrk1-5`; подготовщик `mcpshka-recipe-prepare-47c4ddd9a0fe31c7221c226a90647218.service` (historical).
- Ранее blocked patch: `diag-tier2-version-rc139-make-20261104-v1`.
- Публичных секретов, токенов lease, Face ID или паролей здесь нет.
