# Импорт локальных чатов и ночная обработка

`sudo /usr/local/bin/mcpshka memory-sync` добавляет новые чанки в локальный inbox. Источники:

- Codex: `/root/.codex/sessions` и `/root/.codex/archived_sessions`.
- Claude Code: `/root/.claude/projects`.

Импорт читает пользовательские реплики и итоговые ответы, маскирует секреты, сохраняет курсор и проверяет дубликаты по содержимому. Он работает локально. Чанки из стандартного экспорта ChatGPT и Claude в том же inbox также участвуют в ночной обработке.

## Как включить после установки сборки

Проверьте, что в `/etc/mcpshka/llm.json` настроен провайдер с `"dialect":"gigachat"`. Служба работает от пользователя mcpshka (memory.db остаётся его) и читает приватные журналы только через CAP_DAC_READ_SEARCH — чтение без прав root на запись. Включение разрешает ей автоматически передавать замаскированный текст ожидающих чанков настроенному GigaChat. Claude и Codex для этой операции не вызываются.

```bash
sudo install -m 0644 packaging/systemd/mcpshka-memory-distill.{service,timer} /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now mcpshka-memory-distill.timer
```

Таймер запускается каждые 15 минут с 03:00 до 05:45 по локальному времени машины. Обработка прекращается при средней нагрузке за минуту выше 1,5 на CPU. Лимит составляет пять попыток за запуск и 20 за ночь. Пустой валидный ответ помечает чанк пропущенным. При ошибке провайдера или нарушении формата чанк остаётся в очереди до следующей ночи.

Для проверки очереди вызовите `memory_recall` с `audit=true`. В `audit.inbox` поля `pending`, `distilled` и `skipped` считают чанки, а `records` считает сохранённые записи из inbox. Результат каждого запуска доступен через `journalctl -u mcpshka-memory-distill.service`.

Чтобы выключить расписание, выполните `sudo systemctl disable --now mcpshka-memory-distill.timer`.
