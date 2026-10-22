# Хост и умный дом

- «Разберись» → `host_triage`: проблемы с доказательствами и готовым вызовом. Выполни действия по порядку, затем снова `host_triage`; доложи, что осталось сломанным.
- Контейнеры: `docker_list`, `docker_status`, `docker_logs`, `docker_restart` (только из разрешённого списка).
- Сервисы: `service_status`, `service_logs`, `service_restart`; журнал — `journal_read`.
- Home Assistant: `ha_states` (фильтр domain/query), `ha_state`, `ha_check_config` перед любым reload, `ha_service_call` (stop/restart самого HA запрещён — это `docker_restart homeassistant`).
- H96 — прод: не запускай тяжёлое при `host_pressure` WARN, не трогай DNS/VPN/сеть без задачи.
- Проект в `/root/repos` (создать, перенести из `/root/<имя>`, отдать службе проект с файлами root): `project_repo_preview` → `project_repo_adopt` с его `plan_sha256`, под Face ID. Не chown руками и не скрипты владельцу.
- Сайт без API (кнопка GigaIDE, секреты GitVerse, настройки MosHub): `browser_run` (шаги goto/wait/click/type/text/screenshot на одном сайте) → `job_wait` → `job_output` → `browser_screenshot`. click/type — только с Face ID; пароли не вводить: владелец один раз передаёт cookies (`cookies` в `browser_run`), профиль сайта хранит сессию.
