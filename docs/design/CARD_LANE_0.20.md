# 0.20 — карточка сразу в бой (M1–M6)

Решение владельца 01.12: все пункты M1–M6 закрыты в одной версии 0.20.0 (вместе с R2, R3, CX-COST, SCRATCH-RO). Без «осознанно не сделано».

## Термины
- **Поезд (train)** — полный прогон: distributed CI полного набора на публичных репо → main → версия 0.X.0 (X+1 к прошлому поезду).
- **Карточка-модуль** — исправление одной карточки MCP-NNN, встроенное между поездами как 0.X.Y (Y = 1, 2, …), быстрой дорожкой.

## M1. Версии 0.X.Y
- Один источник правды о версии: `internal/versionbump` переписывает три места (const Version в internal/mcpserver/server.go, BrokerVersion в internal/rootbroker/health.go, файл VERSION) одним коммитом; проверка — тест, что все три совпадают (уже есть health_blockers_test).
- Журнал версий в statestore: `versions/<0.X.Y>` {kind: train|card, card: MCP-NNN, base_train: 0.X.0, commit, installed_at}. `release_apply_status`, плашка /connections и MOTD (packaging/native/h96/motd) показывают «0.20.3 · поезд 0.20.0 + 3 карточки (MCP-…)».
- Откат по Y: release_apply rollback на предыдущий 0.X.(Y-1) (уже есть откат на прошлую версию — проверить, что он берёт именно предыдущую карточку).

## M4. Граница (делать вместе с M2)
- `archlint.FastLaneAllowed(changed []string) (bool, reason)`: запрещено, если дифф трогает internal/rootbroker, internal/adminsession (Face ID), internal/executor, internal/releaseapply*, internal/policy, cmd/mcpshka-broker, packaging/, go.mod/go.sum, .github/.gitverse и т. п. (список — одна таблица в archlint с тестом). Такие карточки — только поездом; отказ называет путь.

## M2. Быстрая дорожка: module_ship
- Инструмент `module_ship {card, branch, commit, admin_session_id, idempotency_key}` (пакет internal/tools/cardlane, логика в internal/cardlane):
  1. M4-граница по диффу main..commit;
  2. REV (internal/diffreview) + затронутые тесты: distributedci.SelectAffected → project_test этих пакетов + ./internal/archlint (на площадке GitHub/H96 через существующую очередь, как evidence=module, но только затронутые);
  3. versionbump → следующий 0.X.(Y+1) коммитом на ветке;
  4. вливание в main (integration_ship с evidence=affected — новый вид доказательства, принимается ТОЛЬКО для kind=card и только если FastLaneAllowed; release receipt проверяет это на root-стороне), сборка, release_apply с откатом;
  5. запись versions/<v>, карточка → fixed с commit и версией.
- Exit: от «код готов» до «работает» ≤ 10 мин (замер в журнале: стадии и секунды).

## M3. Флаг на карточку
- `internal/cardflag`: флаги MCP-NNN в statestore (on/off, кто/когда/почему, история). `cardflag.On(ctx, "MCP-NNN")` — проверка в коде карточки; по умолчанию вкл. после установки; кэш в памяти с коротким TTL.
- Инструменты: `card_flag {card, state, reason}` и `card_flags` (список).
- Наблюдение 10–30 мин после установки карточки (воркер в releasequeue VERIFY или свой): host_triage и ошибки инструментов (tool timing/failure envelope) до/после; деградация → флаг выкл. (если код за флагом) иначе откат бинарника на 0.X.(Y-1); сообщение в чат/память с причиной (notify + memory record).

## M5. Поезд
- Планировщик: раз в сутки (ночью) или при N=10 карточках с прошлого поезда — distributed CI полного набора текущего main → версия 0.(X+1).0 → установка обычным выпуском (evidence=auto).
- Падение поезда: упавшие пакеты → карточки, чьи диффы их задели (обратный SelectAffected по коммитам карточек с прошлого поезда); если несколько — деление пополам: прогон упавших пакетов на дереве без половины карточек (revert-коммиты во временной ветке) до виновника. Виновник: флаг выкл. + issue_create/update с выдержкой (CI-LOG), остальные едут; поезд перезапускается без него.
- Поезд закрывает пункты ROADMAP, чьи карточки вошли (roadmap_close по связанным пунктам; MCP-293 уже чинит последний пункт).

## M6. Из чата
- «готовь код на закрытие MCP-NNN» → `card_next {card}` (как roadmap_next): наряд с текстом и Exit карточки, правилами и шагами (код → module_ship). Синоним в capabilities/aliases_ru.
- Итог module_ship — одной строкой: «встроено как 0.X.Y, флаг MCP-NNN» (поле summary в ответе).

## Общие требования
- Лёгкость: новые пакеты internal/cardlane, internal/cardflag, internal/versionbump, internal/tools/cardlane; монолиты mcpserver/rootbroker/executor не растут (archlint).
- Каждое правило — тест. Схемы инструментов → testdata/tools_list.snapshot.json.
