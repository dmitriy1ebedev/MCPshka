# MCPshka 0.1.197

- Home Assistant: HomeKit-мост из YAML («LG TV HA») отвечает в options flow формой `yaml` с пустой схемой; её отправка сохраняла запись и перезагружала мост при каждом `ha_inventory`. Форма без полей теперь — стоп без отправки, экспорт помечается «управляется вне UI». Координатор Zigbee2MQTT (`zigbee2mqtt_bridge_*`) больше не считается устройством — `switch.zigbee2mqtt_bridge_permit_join` не попадает в планы экспорта.
- `webos_test`: факт `running` был UNKNOWN без причины (`ssh -tt` в jail Developer Mode, stderr терялся). Запрос `luna-send-pub` по полному пути без терминала, запасной вариант с `-tt`, текст ошибки ТВ — в факте.
- BUG-20261024-101: `integration_publish_main` до любых изменений проверяет права на метаданные `.git` (index, packed-refs, config, ref ветки и логи) и даёт HOLD со списком путей — fast-forward больше не обрывается на середине с вечной pending-квитанцией.
- BUG-20261024-100: health (`jobs_workflow`) показывает размер ROADMAP и становится degraded при 90% лимита roadmapscan с подсказкой перенести закрытые строки в архив. ROADMAP разгружен 250→211 КБ.
- BUG-20261024-88: штатно сняты stale lease на вложенных путях (с 08.10).
- Codex: TLS-ошибка Chromium (`chrome-error://`) классифицируется как `tls`; BUG-92 (тест независим от uid); BUG-96 (автоочистка перепроверяет только удаляемый объект, частичный проход — PARTIAL); BUG-110 (бюджеты шагов уборки хоста, прерываемое удаление); BUG-99 (`integration_ship` видит упавший воркер доказательства без результата — TEST_LOST и следующий attempt).
- Рефакторинг mcpserver (Codex): `server.go` 707→329 строк, `contracts.go` 583→240; логика — в доменных модулях, поведение и схемы не менялись.
