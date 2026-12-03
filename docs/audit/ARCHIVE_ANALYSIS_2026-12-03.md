# Ретроспектива надёжности MCPshka по двум архивам опыта

## Охват

| Архив | Строк обработано | Уникальных SHA-256 записей | SHA-256 файла `source.jsonl` |
|---|---:|---:|---|
| Claude Code | 1 410 | 1 410 | `b172ca785aa1cb466b5b3020b85d5ece725b5c3c6ea033ab2993012b52f44e6a` |
| Codex | 2 749 | 2 749 | `7e14d11779a1f23d957b14a347b5dfd612cf2a3dd9ed2f02af9ad707121d0c7a` |
| **Всего** | **4 159** | **4 159** | Взаимных совпадений SHA-256 записей нет |

Оба `source.jsonl` прочитаны последовательно по 100 строк через `python3 -I`. Контрольные файлы прочитаны для сверки входов, их отметки не использовались для отбора. SHA-256 `checkpoint.json` Claude — `ba5df9d38654a083046d4fea66e3133ea1b4a877326b40fc95ccea7496d01d50`, Codex — `94b21632e5b38768ac18233f9b46afed571318dd33a10fa2941edb84cfa2f79b`.

Пути сессий Codex датированы 14.10–22.11.2026. Пути Claude даты не содержат, датируемые сообщения реестра доходят до 19.11.2026. В тексте бывают ссылки на более ранние события, например на старые задачи от 08.10. [`bcd8234051a10be1f2a3002928039361d5722a65fa8e2a7b661eb016ab8615a1`](archive-incidents.jsonl#L278)

Эпизодов в реестре — **301** (186 Claude, 115 Codex) по 209 записям-источникам. Диапазон датированных эпизодов с учётом дат путей сессий — 2026-10-19–2026-11-22. У 152 эпизодов дата неизвестна, у 139 версия неизвестна. У 11 зафиксировано ручное вмешательство, для 61 есть более поздний датированный эпизод с тем же кодом.

По разметке `class` дефектов MCPshka — 208, правомерных защитных отказов — 31, внешних сбоев — 24, ограничений клиента — 21, решений агента — 17.

Реестр ведётся по эпизодам, в которых MCPshka участвовала как инструмент разработки, проверки, эксплуатации или восстановления. Разные операции из одной записи учитываются раздельно, повторный пересказ той же операции объединяется при наличии общих признаков. Включены живые наблюдения и явно воспроизведённые отказы тестов. Планы, ожидаемые проверки доступа, перечни потенциальных рисков и отказы других продуктов без связи с MCPshka в частоты не входят. При отсутствии машинного кода использовано описательное имя, например `JOB_WAIT_TIMEOUT`. Версия относится к отказавшему экземпляру либо к явно указанному проверяемому кандидату, если отказ возник на его проверке. Для даты приоритет у описания события, дата пути сессии Codex используется как приближение. `null` означает, что привязку, причину или ссылку на исправление установить не удалось. `manual_intervention: true` требует свидетельства о действии владельца. Запрос Face ID или ручной шаг самого агента ещё не свидетельствуют о действии владельца. `recurred: true` требует более поздней даты того же кода. Совпадение кода не устанавливает общую первопричину, `false` включает непроверяемую хронологию. Ссылка на карточку или коммит фиксирует связь с исправлением, факт установки подтверждается отдельно. `fix_ref` сохраняет ссылки из сообщений, включая упомянутые коммиты вне доступной истории MCPshka.

Приёмка **0.23.4 от 03.12.2026, 5 из 22**, известна из постановки задачи. В этих файлах нет версии 0.23.4, её протокола или точного кода `HOLD_EVIDENCE_MISSING`. Есть более ранние `HOLD` при недостатке доказательств и `reconciliation_required`. Они дают исторические аналоги. Отдельный аудит в ноябре нашёл необъявленный gate `integration`, который требовался отчётом. [`0943cf84bb4b659a3a98e9a7bce6078cb252a5e962d7ce662e1923034f03d042`](archive-incidents.jsonl#L14) [`54d63f450a9c4ccb624e661011a358c635505b7b4405630cc70ba37d76e92dd8`](archive-incidents.jsonl#L76) [`9ba1fa3fc3081f8e6cff3cf9f038ac9ee43c1c7d8c04b7e9303973f1875d0eed`](archive-incidents.jsonl#L141)

## Частота по коду и семейству версии

Таблица разреженная. В строке кода показаны семейства с ненулевым счётчиком. Во всех строках нулевые 0.4.x, 0.6.x, 0.14.x, 0.15.x, 0.18.x, 0.19.x, 0.20.x, 0.21.x, 0.22.x, 0.23.x. Частоты измеряют число зафиксированных эпизодов. Число запусков и доля отказов по версиям из этих архивов не восстанавливаются.

| Код | Семейства версий и число записей | Версия неизвестна | Всего |
|---|---|---:|---:|
| `HOLD` | 0.1.x ×6, 0.2.x ×5, 0.3.x ×1, 0.5.x ×1, 0.8.x ×1, 0.17.x ×2 | 9 | 25 |
| `UNKNOWN` | 0.1.x ×2, 0.2.x ×2, 0.3.x ×2, 0.5.x ×1, 0.7.x ×1, 0.17.x ×1 | 12 | 21 |
| `OWNER_BUSY` | 0.1.x ×2, 0.2.x ×1, 0.3.x ×1, 0.17.x ×1 | 9 | 14 |
| `CI_FAILED` | 0.2.x ×2, 0.16.x ×1 | 6 | 9 |
| `TEST_TIMEOUT` | 0.1.x ×1, 0.5.x ×1, 0.9.x ×3, 0.17.x ×2 | 1 | 8 |
| `MANIFEST_OPEN_FAILED` | — | 7 | 7 |
| `QUOTA` | 0.1.x ×3, 0.17.x ×1 | 2 | 6 |
| `APPROVAL_REQUIRED` | 0.2.x ×1, 0.17.x ×1 | 3 | 5 |
| `AUTO_MODE_REFUSAL` | 0.1.x ×3 | 2 | 5 |
| `FENCED_UNKNOWN` | 0.17.x ×2 | 3 | 5 |
| `APPROVAL_EXPIRED` | 0.8.x ×1, 0.9.x ×1 | 2 | 4 |
| `APPROVAL_UI_ERROR` | 0.1.x ×1, 0.7.x ×1 | 2 | 4 |
| `HTTP_403` | — | 4 | 4 |
| `JOB_WAIT_TIMEOUT` | — | 4 | 4 |
| `NOT_FOUND` | 0.7.x ×1, 0.10.x ×1 | 2 | 4 |
| `BLOCKED` | 0.1.x ×1, 0.9.x ×2 | 0 | 3 |
| `BROKER_CIRCUIT_OPEN` | 0.17.x ×2 | 1 | 3 |
| `BROKER_TIMEOUT` | 0.13.x ×1, 0.17.x ×1 | 1 | 3 |
| `CLEANUP_MISSED` | 0.11.x ×1 | 2 | 3 |
| `CLIENT_SCHEMA_STALE` | 0.1.x ×2, 0.8.x ×1 | 0 | 3 |
| `FALSE_RUNNING` | 0.1.x ×1 | 2 | 3 |
| `RECOVERY_TIMEOUT` | 0.1.x ×1, 0.7.x ×1 | 1 | 3 |
| `UNSAFE_RETRY` | — | 3 | 3 |
| `WORKTREE_DIRTY` | 0.7.x ×1 | 2 | 3 |
| `AGENT_WORKTREE_REFUSED` | 0.12.x ×2 | 0 | 2 |
| `APPROVAL_SCOPE_MISMATCH` | — | 2 | 2 |
| `CI_NO_RUNNER` | — | 2 | 2 |
| `CI_TIMEOUT` | 0.16.x ×1 | 1 | 2 |
| `DISK_RESERVE` | 0.2.x ×1, 0.13.x ×1 | 0 | 2 |
| `DOCKER_SMOKE_FAILED` | 0.1.x ×2 | 0 | 2 |
| `FALSE_FAILED` | 0.1.x ×1 | 1 | 2 |
| `FALSE_STALE` | 0.1.x ×1 | 1 | 2 |
| `GIT_PERMISSION_DENIED` | 0.9.x ×1, 0.17.x ×1 | 0 | 2 |
| `INTEGRATION_FENCE_MISMATCH` | 0.7.x ×1, 0.9.x ×1 | 0 | 2 |
| `INTEGRATION_TIMEOUT` | 0.1.x ×2 | 0 | 2 |
| `LEASE_HOLDER_REFUSED` | — | 2 | 2 |
| `MODEL_TIMEOUT` | — | 2 | 2 |
| `POLICY_DENIED` | — | 2 | 2 |
| `RETRY_BLOCKED` | 0.3.x ×1, 0.13.x ×1 | 0 | 2 |
| `ROADMAP_NOT_FOUND` | 0.8.x ×1, 0.9.x ×1 | 0 | 2 |
| `SEALED_PREP_TIMEOUT` | 0.2.x ×1, 0.17.x ×1 | 0 | 2 |
| `SEALED_WORKTREE_REJECTED` | — | 2 | 2 |
| `SERVICE_LIMIT` | 0.1.x ×1 | 1 | 2 |
| `SQLITE_STATE_OPERATION_FAILED` | 0.17.x ×2 | 0 | 2 |
| `ABANDON_DENIED` | 0.17.x ×1 | 0 | 1 |
| `AGENT_QUEUE_DENIED` | 0.1.x ×1 | 0 | 1 |
| `AGENT_REPORT_TOKEN_EXPOSURE` | — | 1 | 1 |
| `AGENT_REQUIRED_BY_POLICY` | 0.9.x ×1 | 0 | 1 |
| `AGENT_RESUME_FAILED` | — | 1 | 1 |
| `AGENT_STOPPED` | 0.1.x ×1 | 0 | 1 |
| `APPROVAL` | 0.13.x ×1 | 0 | 1 |
| `APPROVAL_CONTINUATION_REQUIRED` | 0.8.x ×1 | 0 | 1 |
| `APPROVAL_LINK_UNDELIVERED` | — | 1 | 1 |
| `APPROVAL_SCOPE_BYPASS` | 0.8.x ×1 | 0 | 1 |
| `APPROVAL_UNAVAILABLE` | — | 1 | 1 |
| `ARCHLINT_FAILED` | 0.9.x ×1 | 0 | 1 |
| `ARTIFACT_DEADLINE` | — | 1 | 1 |
| `AUTH_ERROR_MISCLASSIFIED` | — | 1 | 1 |
| `AUTH_REQUIRED` | — | 1 | 1 |
| `AUTORELEASE_STALLED` | 0.11.x ×1 | 0 | 1 |
| `CALLER_BINDING_MISSING` | — | 1 | 1 |
| `CANCEL_IGNORED` | 0.9.x ×1 | 0 | 1 |
| `CAP_CHOWN_MISSING` | 0.1.x ×1 | 0 | 1 |
| `CHAT_TURN_LIMIT` | 0.9.x ×1 | 0 | 1 |
| `CHECKPOINT_UNSAFE_WRITE` | — | 1 | 1 |
| `CI_NETWORK_FAILURE` | — | 1 | 1 |
| `CI_PROOF_REFUSED` | 0.5.x ×1 | 0 | 1 |
| `CI_QUOTA` | 0.1.x ×1 | 0 | 1 |
| `CI_QUOTA_UNAVAILABLE` | 0.16.x ×1 | 0 | 1 |
| `CLEANUP_TIMEOUT` | 0.1.x ×1 | 0 | 1 |
| `CLIENT_RECONNECT_REQUIRED` | — | 1 | 1 |
| `CLIENT_RESPONSE_SCHEMA_ERROR` | 0.13.x ×1 | 0 | 1 |
| `CLIENT_SUSPENDED` | — | 1 | 1 |
| `CLIENT_TOOL_BLOCKED` | — | 1 | 1 |
| `CLIENT_UPDATE_FAILED` | — | 1 | 1 |
| `CONCURRENCY_VIOLATION` | 0.16.x ×1 | 0 | 1 |
| `CONTEXT_LIMIT` | 0.13.x ×1 | 0 | 1 |
| `DEADLINE_DISABLED` | — | 1 | 1 |
| `DIAGNOSTIC_MISSING` | — | 1 | 1 |
| `DIAG_TIMELINE_UNREADABLE` | 0.9.x ×1 | 0 | 1 |
| `EBUSY` | 0.13.x ×1 | 0 | 1 |
| `EGRESS_REFUSED` | — | 1 | 1 |
| `ENDPOINT_PROBE_MISROUTED` | 0.9.x ×1 | 0 | 1 |
| `EPERM` | 0.1.x ×1 | 0 | 1 |
| `EVIDENCE_GATE_UNREGISTERED` | — | 1 | 1 |
| `EXIT_141` | 0.2.x ×1 | 0 | 1 |
| `FACE_ID_ENROLLMENT_REQUIRED` | — | 1 | 1 |
| `FAILED_UNIT_RETAINED` | 0.1.x ×1 | 0 | 1 |
| `FALSE_APPROVAL_REQUIRED` | — | 1 | 1 |
| `FALSE_DONE` | — | 1 | 1 |
| `FALSE_GATE_FAILURE` | 0.1.x ×1 | 0 | 1 |
| `FALSE_LEASE_CONFLICT` | — | 1 | 1 |
| `FALSE_PARTIAL` | — | 1 | 1 |
| `FENCE_FAILED` | — | 1 | 1 |
| `FORBIDDEN` | — | 1 | 1 |
| `FORGE_UNAVAILABLE` | 0.13.x ×1 | 0 | 1 |
| `FS_PARENT_PREFLIGHT` | — | 1 | 1 |
| `GATEWAY_ERROR_MASKED` | 0.8.x ×1 | 0 | 1 |
| `GATEWAY_SESSION_LOST` | 0.8.x ×1 | 0 | 1 |
| `GIT_PROOF_OVERFLOW` | 0.5.x ×1 | 0 | 1 |
| `GIT_STATUS_MISMATCH` | 0.3.x ×1 | 0 | 1 |
| `GO_RUNTIME_CRASH` | 0.1.x ×1 | 0 | 1 |
| `HEARTBEAT_TIMEOUT` | — | 1 | 1 |
| `HOST_KEY_VERIFICATION_FAILED` | — | 1 | 1 |
| `HOST_UNAVAILABLE` | 0.9.x ×1 | 0 | 1 |
| `HTTP_503` | — | 1 | 1 |
| `INDEX_LOCK` | — | 1 | 1 |
| `IPTABLES_UNAVAILABLE` | — | 1 | 1 |
| `JOB_OUTPUT_UNAVAILABLE` | — | 1 | 1 |
| `LEASE_RELEASED_UNVERIFIED` | — | 1 | 1 |
| `LOG_LOST` | 0.13.x ×1 | 0 | 1 |
| `MEMORY_RECALL_LOW` | 0.11.x ×1 | 0 | 1 |
| `MEMORY_WRITE_FAILED` | 0.11.x ×1 | 0 | 1 |
| `MODEL_FAILURE` | 0.16.x ×1 | 0 | 1 |
| `MODEL_GATEWAY_ERROR` | — | 1 | 1 |
| `NO_VALID_PATCH` | 0.16.x ×1 | 0 | 1 |
| `OPERATION_TIMEOUT` | 0.1.x ×1 | 0 | 1 |
| `PERMISSION_DENIED` | 0.17.x ×1 | 0 | 1 |
| `PERMIT_REVOKING` | 0.17.x ×1 | 0 | 1 |
| `PROJECT_BUSY` | 0.7.x ×1 | 0 | 1 |
| `PROTECTED_CONFIG_DENIED` | — | 1 | 1 |
| `QUEUE_OPAQUE` | — | 1 | 1 |
| `QUEUE_STARVATION` | 0.1.x ×1 | 0 | 1 |
| `RECOVERY_TOOL_MISSING` | — | 1 | 1 |
| `RELEASE_EVIDENCE_REJECTED` | 0.1.x ×1 | 0 | 1 |
| `RELEASE_LOCAL_TIMEOUT` | 0.1.x ×1 | 0 | 1 |
| `RELEASE_RECIPE_MISSING` | 0.11.x ×1 | 0 | 1 |
| `RELEASE_RESPONSE_LOST` | 0.13.x ×1 | 0 | 1 |
| `RELEASE_ROLLBACK_FAILED` | 0.13.x ×1 | 0 | 1 |
| `RELEASE_STALLED` | 0.16.x ×1 | 0 | 1 |
| `RELOAD_FAILED` | — | 1 | 1 |
| `REVIEW_RESULT_LOST` | 0.17.x ×1 | 0 | 1 |
| `ROUTING_IGNORED` | 0.16.x ×1 | 0 | 1 |
| `RUNTIME_PATH_DENIED` | 0.9.x ×1 | 0 | 1 |
| `SCOPE_DRIFT` | 0.5.x ×1 | 0 | 1 |
| `SEALED_EVIDENCE_MISSING` | 0.17.x ×1 | 0 | 1 |
| `SEALED_GO_MODULES_FAILED` | 0.13.x ×1 | 0 | 1 |
| `SEALED_PREP_FAILED` | 0.1.x ×1 | 0 | 1 |
| `SHIP_STALLED` | 0.1.x ×1 | 0 | 1 |
| `SSH_SESSION_LOST` | — | 1 | 1 |
| `STAGE_UNAVAILABLE` | 0.17.x ×1 | 0 | 1 |
| `STALE_INDEX_LOCK` | 0.1.x ×1 | 0 | 1 |
| `SUMMARY_OVERWRITTEN` | 0.13.x ×1 | 0 | 1 |
| `TEST_ADMISSION_DENIED` | 0.5.x ×1 | 0 | 1 |
| `TIMEMARK_FUTURE` | — | 1 | 1 |
| `TOOL_RESOLVE_MISMATCH` | 0.9.x ×1 | 0 | 1 |
| `TUNNEL_RESTART_LOOP` | 0.9.x ×1 | 0 | 1 |
| `UNCLASSIFIED_NOT_FOUND` | — | 1 | 1 |
| `UNEXPECTED_RESUME` | 0.1.x ×1 | 0 | 1 |
| `UNSUPPORTED` | — | 1 | 1 |
| `UNVERIFIED_BLOCKER` | — | 1 | 1 |
| `VERIFY_TIMEOUT` | 0.1.x ×1 | 0 | 1 |
| `reconciliation_required` | 0.1.x ×1 | 0 | 1 |
| **Итого** | 0.1.x ×49, 0.2.x ×14, 0.3.x ×6, 0.5.x ×7, 0.7.x ×7, 0.8.x ×8, 0.9.x ×19, 0.10.x ×1, 0.11.x ×5, 0.12.x ×2, 0.13.x ×13, 0.16.x ×8, 0.17.x ×23 | 139 | 301 |

## 15 повторяющихся причин

Ранжирование по числу эпизодов с указанной в источнике причиной. Близкие формулировки сгруппированы. Объём подтверждения различается от отчёта агента до живой проверки. Допуски учитываются там, где они объясняют остановку. Действующий запрет и дефект сопровождения запрета различаются в поле `class`.

| № | Указанная причина | Записей | Примеры SHA-256 |
|---:|---|---:|---|
| 1 | Квитанция, эффект и допуск к повтору расходились | 27 | [`2ddee8ff0b1e4fa23d312504790d839f7ab0f8ec59c4cae5d8f33f114b2d449e`](archive-incidents.jsonl#L280) · [`3d9b1d407999eae1639abdf76d36dba55e8f46d28a939c8de58edc3b9db357df`](archive-incidents.jsonl#L137) |
| 2 | Согласие или политика доступа ограничены другим действием, путём или ресурсом | 20 | [`9fdae8b0cbe8e9ae91d1ecb93ef551d9450e72e170dcc533a4dd3a48ea889919`](archive-incidents.jsonl#L121) · [`8b225d29a4a2cd880b8e62c7c771abc2186deba83015f75677d9075cd895dc80`](archive-incidents.jsonl#L235) |
| 3 | Бюджет времени прерывал подготовку, выполнение или ответ | 19 | [`2ffac1a4174814582d78f06b78fd33586d8de8d0164f5bcf3814c14875c2b507`](archive-incidents.jsonl#L23) · [`7bff27246f0db40bba9416d62259e5f057814e64586fa4eb38f28290b57bd3ad`](archive-incidents.jsonl#L203) |
| 4 | Владелец, права или песочница скрывали файлы от служебного процесса | 16 | [`17b92e8b7a2f9b7f135395289575471489df97161cb2660fc4604f1026ba8be4`](archive-incidents.jsonl#L10) · [`455fae9ad3f8f58f5ca58c9aa5a1c5a583aca71b15ef577d374e1daa5e39dee2`](archive-incidents.jsonl#L222) |
| 5 | Признаки живого держателя или завершения writer были неполными либо неверными | 15 | [`bcd8234051a10be1f2a3002928039361d5722a65fa8e2a7b661eb016ab8615a1`](archive-incidents.jsonl#L278) · [`221af40f62a23fd917675f2e0ebcc361654cfce3b582c878b5c5949903849bd0`](archive-incidents.jsonl#L211) |
| 6 | Схема, публичный каталог или подсказка не соответствовали доступному инструменту | 12 | [`6b7870a29a1cfc24e2e72d2c0f91feb94cb3b9f32efad44f427c3f02cb945932`](archive-incidents.jsonl#L214) · [`2deb636b8e8c3e27ec08b8cb0a705d3852efc34e6f4fc798cd632998f978e858`](archive-incidents.jsonl#L37) |
| 7 | Путь, состояние дерева или доказательство принадлежали другому Git-контексту | 12 | [`d6d70aaf7d686e35fc7117b11d68bd8245f96881332f78b7255b163b69f99453`](archive-incidents.jsonl#L301) · [`f78c1b0fbf444b70d52c1dda42ce9a817c148c1e223c6dde9c80c4c7ab06d126`](archive-incidents.jsonl#L125) |
| 8 | Прерванная подготовка или неверный контракт оставляли задачу без проверяемого состояния | 11 | [`a347fdbc52e3f78aa77af76d7ddc0ac01f3c8ac09b70594a060df3b913597d04`](archive-incidents.jsonl#L48) · [`285b164fabb8bfe4f16249fd4ecdde6cf399b0c7ec6615f6ad9a5ff71e26c510`](archive-incidents.jsonl#L83) |
| 9 | Ход, таймер или принятое правило остановки переставали вести задачу | 10 | [`7bff27246f0db40bba9416d62259e5f057814e64586fa4eb38f28290b57bd3ad`](archive-incidents.jsonl#L203) · [`cd8bbc038ea51c29a301d3656cbd0b47170595228df84aa70b48caa63924b67f`](archive-incidents.jsonl#L205) |
| 10 | Путь вызова терял токен либо проверял его у другого worktree | 10 | [`dda899370b4a4097683554d1b9673a1dcf5c6bf0f39bfb925d45b9e02eac81f7`](archive-incidents.jsonl#L56) · [`0075b177d1ef79cbcbb77689a86b405fbff36f9b3205bc0d4066b29b119c6deb`](archive-incidents.jsonl#L59) |
| 11 | Агент ошибался в выборе шага или принимал косвенный сигнал за результат | 9 | [`7ed042d44e3e790e046ce5139f193c7ddff2bb86512315bc6ae1e6d55794efd6`](archive-incidents.jsonl#L9) · [`221af40f62a23fd917675f2e0ebcc361654cfce3b582c878b5c5949903849bd0`](archive-incidents.jsonl#L211) |
| 12 | Связь, прокси или маршрутизация прерывали доступ к сервису | 7 | [`acc21217a3a0f5008a56f1ae2cc8015e1898afa9bd1936442d7480781c3d7756`](archive-incidents.jsonl#L16) · [`46793aceee644fd414cf2c0cb47915c386ae3ebdfdbcf564e87e553a439208c5`](archive-incidents.jsonl#L92) |
| 13 | Ответ скрывал диагностику или не сохранял пригодный вывод | 6 | [`9b5ce468f22dab2a9e9477d83983bbb0cb6721cb5199610828bbaec3bf15c663`](archive-incidents.jsonl#L44) · [`8334878ad4f5dde901a2952556efd9ca13a9d855e430482fbe0d6d316e97d57b`](archive-incidents.jsonl#L86) |
| 14 | Конкуренция за ресурсы либо лимит процесса мешали работе хоста | 5 | [`103fcd67d5f76994029233838cd1126fb49d8709c9c78f783c8bc083498d67e0`](archive-incidents.jsonl#L36) · [`954d4ffc6d7034a768c054b9142217ecdb0ab9dbf34cba3859f897b3c9153e50`](archive-incidents.jsonl#L102) |
| 15 | Ссылка, форма или отдельный вызов после уже выданного согласия блокировали продолжение | 4 | [`fbc2c672ba814bb72ecd452737a87884f80ea39282804965e237c4b6011fc3fd`](archive-incidents.jsonl#L293) · [`d509d8232092dcf081fba1d1529a303a79635dc6cea31a7f59939c4b1f2b9899`](archive-incidents.jsonl#L74) |

## Когда восстановление само блокировало работу

| Механизм | Как возник вторичный отказ |
|---|---|
| Освобождение stale lease | На 0.2.9 recovery требовал привязку к загрузке и процессу у 32 старых задач. Заблокировано вливание 0.2.11, в том числе исправление recovery. Другой случай, MCP-155, требовал перезапуска Desktop Commander из-за открытого на чтение файла. [`bcd8234051a10be1f2a3002928039361d5722a65fa8e2a7b661eb016ab8615a1`](archive-incidents.jsonl#L278) [`221af40f62a23fd917675f2e0ebcc361654cfce3b582c878b5c5949903849bd0`](archive-incidents.jsonl#L211) [`6b7870a29a1cfc24e2e72d2c0f91feb94cb3b9f32efad44f427c3f02cb945932`](archive-incidents.jsonl#L214) |
| Идемпотентность | На 0.3.0 повтор `publish_main` после `HOLD` вернул `UNKNOWN`, хотя эффекта не было. Ошибка SHA в `forge_ci` также заняла ключ. В другой сессии `fs_write` остался `FENCED_UNKNOWN` после создания отсутствовавшего каталога, прежний ключ восстановлению не помог. [`2ddee8ff0b1e4fa23d312504790d839f7ab0f8ec59c4cae5d8f33f114b2d449e`](archive-incidents.jsonl#L280) [`07df26f2e9207beefab7cafbd039280f47feedb9fb9e7761b5ca4f5f4c56cfd7`](archive-incidents.jsonl#L31) |
| Сверка брокера и разрешения | При выпуске 0.17.2 первый вызов получил `BROKER_CIRCUIT_OPEN` без нужной квитанции, повтор — `FENCED_UNKNOWN`. Владелец установил выпуск вручную, но `release_apply_status` остался в `HOLD` без штатного root apply. Permit остался `REVOKING`, recovery требовал недоступный `approval_id`. После первой попытки одобрения 0.17.3 та же невозможность повтора возникла при другом сбое запуска Git. [`3d9b1d407999eae1639abdf76d36dba55e8f46d28a939c8de58edc3b9db357df`](archive-incidents.jsonl#L137) [`9ba1fa3fc3081f8e6cff3cf9f038ac9ee43c1c7d8c04b7e9303973f1875d0eed`](archive-incidents.jsonl#L141) [`073eb9ba37713d9cf5b126c27851e9ab78079198651c731c74be4123e3164649`](archive-incidents.jsonl#L148) |
| Восстановление SQLite | На 0.17.1 кончились страницы в пределах 64 МиБ. Коммит, освобождение lease и `rescue_start` перестали работать. После согласованной очистки через независимый административный доступ штатная запись заработала. В 0.17.2 увеличили лимит до 256 МиБ и уменьшили TTL завершённых квитанций до 72 ч. [`df5d5ba7167ae55a2477b4a451b9f3090fb0540871dcb4dfe7621b41e554cf39`](archive-incidents.jsonl#L134) [`fba6532792f3c0a2f37c71e06c2d2066a83cb9d4ba063cb7e76591f8962d4090`](archive-incidents.jsonl#L135) `8a6d74eebec5b8c9d96b6ca54d5b357ec68312684df720801508d0e65bac7eb4` `ed8de2bed256a7fdb270b0e149a17d4b631fe6a59b9bc17711bf5d9d9b6d8958` [`9ba1fa3fc3081f8e6cff3cf9f038ac9ee43c1c7d8c04b7e9303973f1875d0eed`](archive-incidents.jsonl#L141) |
| Публикация рабочего `main` | При выпуске 0.1.167 защищённый `main` уже сдвинулся, таймаут оставил рабочую копию на прежнем состоянии. Для дальнейшей публикации агенту пришлось найти ID попытки и сверить эффект. При выпуске 0.17.2 запись в BUGLOG сменила HEAD, поэтому `phase_gate` потребовал свидетельство для нового коммита. [`4b160f23bd57a1b272c8f87a660bf5f574bcd3e5ae9af6df56967326e28df0e6`](archive-incidents.jsonl#L27) [`9ba1fa3fc3081f8e6cff3cf9f038ac9ee43c1c7d8c04b7e9303973f1875d0eed`](archive-incidents.jsonl#L141) |
| Ожидание долговечных задач | Ответ `job_wait=UNKNOWN` мог остановить живой sealed runner. Для DIAG ожидание при бюджете 30 с держало вызов 388 с, в другом чате соединение обрывалось примерно через 45 с. Клиент Lane перешёл к коротким проверкам статуса. [`641ee1053d30f7c1028a52728cef356e6a998a50981f3ad8d2be14fe35e2288b`](archive-incidents.jsonl#L46) [`9356e113c80fbc9e8a3a6f64b7fe7a6328c8311ed8704764b9a7f858d704cb96`](archive-incidents.jsonl#L7) [`4b160f23bd57a1b272c8f87a660bf5f574bcd3e5ae9af6df56967326e28df0e6`](archive-incidents.jsonl#L27) [`4258a766de1e30940a43113673799260ebfcd75e22b5ba0fc7a827a1fb658e09`](archive-incidents.jsonl#L288) |
| Сверка CI | Читатель GitVerse переставал находить нужный прогон при заполнении окна в 150 прогонов. Для доставки исправления использовали GitHub, исправление впоследствии указано в установленной 0.5.1. [`d00d2f83424942a58f507fccef2531aed30580aebb36e43fdcf91fe8beedd8d3`](archive-incidents.jsonl#L287) `bea64e2e252450e6754d6844ae548671442363f569497a011ab4ac0f6131d05c` |

## Что чинилось и вернулось

| Симптом | Исправление и следующая подтверждённая проблема |
|---|---|
| Завершившаяся работа удерживает lease | В 0.1.175 заявлено снятие lease завершённого агента без двухчасового ожидания. В 0.3.0 брошенный workflow Lane без записи удерживал lease 20 часов, потребовался Face ID владельца. Позднее MCP-155 потребовал отдельного исправления открытых файлов в 0.9.6. Ранние и поздние блокировки подтверждены с разными механизмами. [`cc5ce89afcebcc1aaf77ed93b1f18b220beafa299a9fec79583a9b0310e40913`](archive-incidents.jsonl#L24) [`2ddee8ff0b1e4fa23d312504790d839f7ab0f8ec59c4cae5d8f33f114b2d449e`](archive-incidents.jsonl#L280) [`221af40f62a23fd917675f2e0ebcc361654cfce3b582c878b5c5949903849bd0`](archive-incidents.jsonl#L211) `2d9f1351abffd54ca1a49a8bacfa4b498753edcf52a3f5b53f8d2f375f65cd86` |
| Публикация CI теряет доказательство в выдаче | BUG-77 в 0.1.175 оставлял `HOLD` после 30 прогонов. Исправление планировали на 0.1.176, этот выпуск пропущен. Позднее обнаружили предел в 150, исправление вошло в 0.5.1. Отказы GitVerse без назначенного runner в ноябре имеют отдельное объяснение. [`cc5ce89afcebcc1aaf77ed93b1f18b220beafa299a9fec79583a9b0310e40913`](archive-incidents.jsonl#L24) `0a8879be7075c35a1739b852e0ae2db773ac3d14a459de755917e18c79e8985e` [`d00d2f83424942a58f507fccef2531aed30580aebb36e43fdcf91fe8beedd8d3`](archive-incidents.jsonl#L287) `bea64e2e252450e6754d6844ae548671442363f569497a011ab4ac0f6131d05c` [`1a65b269bc6913081d09542de6585ebd2271ca45c5df0b7b9601fdf4e4c17f6e`](archive-incidents.jsonl#L117) |
| Ссылка и продолжение после Face ID | В 0.2.1 сообщалось об исправлении пяти минут жизни ссылки, в 0.5.1 — о коротких ссылках для Termius. В 0.7.1 брокер снова выдал длинную ссылку. В 0.8.1 обнаружен другой разрыв после уже принятого согласия, требовался дополнительный инструмент клиента. `768d0a6da5f985f91c43cd8cc6ba14fc8a9efcf78c68cb5d1c7469c336769dcc` `bea64e2e252450e6754d6844ae548671442363f569497a011ab4ac0f6131d05c` [`de9c6ba39d66421cf5d2c2fb41bd90db6b3a9cbe7879d024df7ae9d1eb0d6db6`](archive-incidents.jsonl#L243) [`d509d8232092dcf081fba1d1529a303a79635dc6cea31a7f59939c4b1f2b9899`](archive-incidents.jsonl#L74) |
| Интеграция сдвинула Git, воркер завершился ошибкой | В 0.7.3 живьём прошёл запуск воркера после исправлений MCP-135/136. Тогда же открыт MCP-137, новая ошибка fence из 0.7.2. Она снова потребовала recovery на 0.9.0 при выпуске 0.9.1. [`f8dcac54de9383ecccf8c87e68f689b1bee69b2afc052ee41275367cd1c07235`](archive-incidents.jsonl#L246) [`271d409b9226b0b2c4353f65dbe34bdef3b92b7c782c83bc72cdb8287a0bb08f`](archive-incidents.jsonl#L96) [`46793aceee644fd414cf2c0cb47915c386ae3ebdfdbcf564e87e553a439208c5`](archive-incidents.jsonl#L92) |
| Установка идёт, вызывающий получает ошибку | Эффект при пустом ответе наблюдался при установке 0.13.0. Исправление MCP-190 поставили в код 0.13.1 с оговоркой о старом брокере. Отчёт об установленной 0.13.2 фиксирует потерю ответа при перезапуске брокера, открыта MCP-192. `4e28d1dae25498bcbb51d3dcd7ae6a438a2ca436e4d0a685ed64c742beab8e79` `04713c35dc6fbfddb5d9e20a80049888d1dbe0ec6576d5051da5758120c806ca` [`92cf8921696f7eb3e697199333587febeaf4a6b6fb8ce2b9ade71246f6d88afb`](archive-incidents.jsonl#L103) |
| Брокер теряет соединение | `BROKER_CIRCUIT_OPEN` был первым отказом на 0.17.1 при одобрении 0.17.2. Он повторился уже на установленной 0.17.2 при свободном месте в SQLite. Первопричина таймаута сокета осталась открытой в MCP-256. [`3d9b1d407999eae1639abdf76d36dba55e8f46d28a939c8de58edc3b9db357df`](archive-incidents.jsonl#L137) [`10dc2579c1a0bf3e461737ffcac0e21308b51b60f66bad59826e97eef2a8786f`](archive-incidents.jsonl#L147) |
| Защищённое исполнение не запускает игровую проверку | Для MCP-146 в 0.9.2 сообщили об исправлении допуска каталогов игры и вывода причины. Архив отдельно фиксирует два отказа запуска с `MANIFEST_OPEN_FAILED`. Версия исполнителя игровых запусков и единая причина по этим сообщениям не установлены. [`6198474dd74cb3fcb2efd419b5bbe74b7f8ba9db1fce0d5eae8ae87d31fc72ba`](archive-incidents.jsonl#L200) [`0442d38d819a0f6123e4c2b0aa97709e491e1ad81847a5c792a2141997d34d7e`](archive-incidents.jsonl#L90) [`06564e0bcd7d020637f3aa130218d977d2e63bff01d5d842c911b6d70ee67faa`](archive-incidents.jsonl#L91) |
| Неоднозначный отказ запрещает продолжение | Класс ошибок MCP-135/136 правили в 0.7.3. При попытках выпусков 0.17.2 и 0.17.3 в `integration_approve` снова зафиксирован `FENCED_UNKNOWN` с невозможностью повтора. Причины ранних и поздних случаев различаются. [`f8dcac54de9383ecccf8c87e68f689b1bee69b2afc052ee41275367cd1c07235`](archive-incidents.jsonl#L246) [`3d9b1d407999eae1639abdf76d36dba55e8f46d28a939c8de58edc3b9db357df`](archive-incidents.jsonl#L137) [`073eb9ba37713d9cf5b126c27851e9ab78079198651c731c74be4123e3164649`](archive-incidents.jsonl#L148) |

## Где сценарии работали без ручных шагов

| Сценарий | Последнее подтверждение в архиве | Предел свидетельства |
|---|---|---|
| Полный выпуск через GitVerse | 0.11.4 установлена автоматически. 0.11.5 прошла CI, вливание `add2fba`, сборку, установку и `project_verify` 10/10 без ручных шагов. `93c4a75d4f2ac17255163aca428ca59ca63939b984f5d4416a1da5dafcf99017` | Два соседних подтверждения этого маршрута. На 0.11.2 сторож остановился на вызове `integration_ship`, а отчёт о 0.11.5 также упоминает расхождения ROADMAP и краткую потерю туннеля. [`45135d91f8774918d3cee9bd25bcc3ca2ede50655a59bd931c994a5e6d7145a6`](archive-incidents.jsonl#L274) |
| Выпуск при исчерпанном лимите клиента | 0.17.1, сессия от 20.11. Очередь закончила выпуск во время лимита Codex. Controller и broker совпали, `project_verify` и `phase_gate` прошли, есть откат и сверка Git. [`e8825468f4e44ec9db0f2bde8fe2ba580ce0f5c3196e366aa67a5c770a5dcd3b`](archive-incidents.jsonl#L127) | Автоматическое возобновление самого Codex после сброса лимита не подтверждено. 0.17.2 установил владелец, попытка вливания кандидата 0.17.3 заблокирована. [`9ba1fa3fc3081f8e6cff3cf9f038ac9ee43c1c7d8c04b7e9303973f1875d0eed`](archive-incidents.jsonl#L141) [`073eb9ba37713d9cf5b126c27851e9ab78079198651c731c74be4123e3164649`](archive-incidents.jsonl#L148) |
| Повтор отменённой сборки и восстановление тяжёлых задач | На 0.13.4 повтор запустился и завершился. После устранения `device or resource busy` пакет PiP собрался за 32 с. [`954d4ffc6d7034a768c054b9142217ecdb0ab9dbf34cba3859f897b3c9153e50`](archive-incidents.jsonl#L102) [`455fae9ad3f8f58f5ca58c9aa5a1c5a583aca71b15ef577d374e1daa5e39dee2`](archive-incidents.jsonl#L222) | Предшествующий отказ группы ресурсов исправляли на хосте. Установку PiP на ТВ ожидали отдельно, Go-сборка с кешем модулей всё ещё не проходила. |
| Нагрузка и домашние сервисы | На 0.13.2 основной прогон длился 29 минут без таймаутов Zigbee. [`92cf8921696f7eb3e697199333587febeaf4a6b6fb8ce2b9ade71246f6d88afb`](archive-incidents.jsonl#L103) | Повтор упёрся в резерв диска. По записи запуска soak на 0.2.2 его долгий итог не установлен. `98414716b8626bb64fc3253620374672ccce32109325f25e2c09667227f1f803` |
| Фоновый запрос к моделям | На 0.16.4 фоновая работа пережила 60-секундный лимит синхронного вызова. По MCP-209 ответили три модели из восьми, `project_verify` 11/11. [`1d99178ba360ce6bf01816c3d7fc44141e76b89579f3a03b2b124c01c910ff0c`](archive-incidents.jsonl#L155) | Этот отчёт фиксирует частичный ответ моделей и отдельную проблему с живым GitVerse CI. |
| Очистка квитанций и закрытие lease после теста | На 0.17.2 штатные циклы удалили 500 и 449 квитанций, lease освободился через `canary-fence`. [`9ba1fa3fc3081f8e6cff3cf9f038ac9ee43c1c7d8c04b7e9303973f1875d0eed`](archive-incidents.jsonl#L141) | Службы были запущены после ручной установки. Сам тест сохранился как `FAILED`, разрыв статуса выпуска и разрешения сохранился. |

Последняя установленная версия в этих источниках — **0.17.2**. Самый поздний подтверждённый автономный выпуск — **0.17.1**. Общий устойчивый период, успешный длительный soak, 22 сквозных сценария одной версии и отсутствие ручных вмешательств на всём пути по этим архивам не установлены. `93c4a75d4f2ac17255163aca428ca59ca63939b984f5d4416a1da5dafcf99017` [`e8825468f4e44ec9db0f2bde8fe2ba580ce0f5c3196e366aa67a5c770a5dcd3b`](archive-incidents.jsonl#L127) [`9ba1fa3fc3081f8e6cff3cf9f038ac9ee43c1c7d8c04b7e9303973f1875d0eed`](archive-incidents.jsonl#L141) [`073eb9ba37713d9cf5b126c27851e9ab78079198651c731c74be4123e3164649`](archive-incidents.jsonl#L148)

## Правила и решения, создававшие искусственные остановки

| Что следовало из инструкции или решения | Наблюдаемый результат |
|---|---|
| Миссия получила ограничение «без агентов Codex/Claude». | Запрет на делегирование превратился в условие остановки всей работы. Отдельная запись формулирует исправление трактовки: «Ограничения „без агентов = нельзя разрабатывать“ нет». Таймер мог вести миссию сам, но на 0.9.4 путь оставался `BLOCKED` до исправления готовности в 0.9.5. [`cd8bbc038ea51c29a301d3656cbd0b47170595228df84aa70b48caa63924b67f`](archive-incidents.jsonl#L205) `56b984a48c5c41df7ba668101825c47642cd2be22690283be089642ac53adf42` `ca9b7349b9f1d394125b72dcdc62fee0eb395d45a6184fea3c4a733a81f85024` |
| «Один ход чата короткий». | Короткий ход был ограничением клиента. Агент ожидал отдельную миссию, регистрация которой упиралась в конфликт или вместимость. Таймер сам по себе гарантии продолжения не дал. [`7bff27246f0db40bba9416d62259e5f057814e64586fa4eb38f28290b57bd3ad`](archive-incidents.jsonl#L203) |
| «Нажми „Подтвердить“ и напиши „ок“». | 0.8.1 прямо требовала от клиента вызвать `approved_task_execute` после Face ID. Дополнительное сообщение владельца стало способом передать управление, а две ссылки из длинного хода не дошли по отчёту агента. Продолжение без «подтвердил» запланировали с долговечной очередью, запись о плане не подтверждает сквозную приёмку. [`21af4d093c24444017269fcab94b0e464e7a6d4cac2bfe80c85e93be87ddf5a3`](archive-incidents.jsonl#L26) [`d509d8232092dcf081fba1d1529a303a79635dc6cea31a7f59939c4b1f2b9899`](archive-incidents.jsonl#L74) `eba65c6b191f9d4b947a9ee3e4707862caccafa83e8778add0c492a406997802` |
| ChatGPT каждый час писал «нужна админ-сессия». | Владелец уже имел действующее окно. Реальной блокировкой MCP-155 был открытый на чтение файл Desktop Commander. Повторная просьба о Face ID откладывала диагностику процесса. [`221af40f62a23fd917675f2e0ebcc361654cfce3b582c878b5c5949903849bd0`](archive-incidents.jsonl#L211) [`6b7870a29a1cfc24e2e72d2c0f91feb94cb3b9f32efad44f427c3f02cb945932`](archive-incidents.jsonl#L214) |
| Статус «в очереди» был принят за возобновление. | Автопродолжение Codex запланировали в 10:47, окно истекло в 10:48, попытка завершилась отказом в 10:50. Агент уже сообщил «раздуплился» без проверки запуска. [`1bfd7242c8aa5bc621390b6a7ac37666b159bce2deb17d269b9e60828a346680`](archive-incidents.jsonl#L233) |
| «Missing owner/session proof keeps HOLD». | Документировала допустимый защитный запрет на запись при недоказанном владении в DIAG. В другом случае искусственная пауза возникла из-за ошибочной атрибуции: чат решил, что lease чужой после перезапуска MCPshka, хотя сам ранее его получил. [`0943cf84bb4b659a3a98e9a7bce6078cb252a5e962d7ce662e1923034f03d042`](archive-incidents.jsonl#L14) [`7ed042d44e3e790e046ce5139f193c7ddff2bb86512315bc6ae1e6d55794efd6`](archive-incidents.jsonl#L9) |

Ограничение auto-mode на изменение живого broker unit сохранялось после «да» владельца, это запрет клиента. Явное согласие на другой проект, публичный preview или дополнительного ИИ остаётся отдельным основанием доступа. [`17b92e8b7a2f9b7f135395289575471489df97161cb2660fc4604f1026ba8be4`](archive-incidents.jsonl#L10) [`9fdae8b0cbe8e9ae91d1ecb93ef551d9450e72e170dcc533a4dd3a48ea889919`](archive-incidents.jsonl#L121) [`f1c4b47bbf975a683989d6c8cff3ab355496daf6def1f3126fedadc16b60d3b7`](archive-incidents.jsonl#L61) [`1ac48ce384017b7b70d10f0140c1151398cddf83adf8b083e8052ef19fec3257`](archive-incidents.jsonl#L82)
