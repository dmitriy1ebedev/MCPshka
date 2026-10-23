# MCPshka 0.1.174 — правдивое здоровье хоста, зеркало main в GitVerse, первый выпуск через release_apply

## Здоровье (P8)
- **`health_snapshot` больше не врёт**: docker, laned, diagd и брокер читаются всегда (только статус, перезапуск по-прежнему по списку), отключённый LANE — `disabled`, намеренно остановленный контейнер (чистый выход, restart=no) — `stopped`, а не сбой; homeassistant, zigbee2mqtt и mosquitto обязаны работать.
- **Проба `diag`**: готовность и версия установленного DIAG.
- **`knowledge_write` сразу перестраивает поисковый индекс** — `knowledge_search` больше не отказывает «stale» после каждой записи.

## Выпуск и вливание
- **Зеркало main → GitVerse**: `forge_ci provider=gitverse mode=mirror` и автоматически после `integration_ship` PUBLISHED. Только fast-forward обычным push, без force.
- **`release_apply` обновляет `mcpshka.previous`** уходящим контроллером и откладывает отличающийся установленный хелпер, как `apply-release.sh` (BUG-20261023-68).

## Исправлено
- BUG-20261023-67: новая попытка подготовки доказательства сбрасывает failed-юниты прежних попыток — MOTD и host_triage не краснеют навсегда.
- BUG-20261023-68: юнит release-probe с nonce (повтор не сталкивается), клиент ждёт 28 с (проба ~23 с).
- BUG-20261023-72: ключ enqueue в `integration_ship` включает SHA ROADMAP — повтор после отказа не упирается в «ключ уже использован».
