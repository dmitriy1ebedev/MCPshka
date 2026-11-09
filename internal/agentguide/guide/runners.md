# Тяжёлые проверки вне H96: CI GitVerse и раннеры

Одинаково для любого ИИ (ChatGPT, Claude, GigaChat, Kimi, DeepSeek, Gemini, Codex…): всё делают инструменты MCPshka, без SSH, git push и доступа к облаку с твоей стороны. H96 слабая — полный прогон большого проекта уноси отсюда.

## Путь 1 — CI GitVerse (основной, для любого проекта)
1. Закоммить (`project_commit`), возьми полный SHA.
2. `forge_ci provider=gitverse mode=publish path=/root/repos/<проект> commit=<sha> idempotency_key=<ключ>` → `job_wait` → `job_output`: MCPshka сама создаёт ПРИВАТНЫЙ репозиторий `<проект>` на GitVerse (публичный — отказ), ставит его `main` ровно на этот коммит (зеркало; история хранится на H96) и CI стартует.
3. Раз в ~60 с: `forge_ci provider=gitverse mode=status path=… commit=<sha>` → `job_output`: `state` NO_RUN / RUNNING / PASS / FAIL и задачи.
4. `workflow:false` в ответе publish — в проекте нет `.gitverse/workflows/ci.yml`: создай его (`fs_write` сам создаст папки; `on: push: branches: [main]`, шаги теста проекта), закоммить, опубликуй снова.
Сама MCPshka идёт своим путём (`mcpshka_guide topic=release`), не через path.

## Путь 2 — раннер (облачная IDE или ноутбук владельца)

### Когда
- Нужен `go test`/`go vet`/`go build` большого проекта, а H96 занята (`host_triage` → pressure не PASS, очередь `project_test` длинная).
- Хочется быстро найти падения, пока H96 делает другое.

Раннер — облачная IDE (GigaIDE Cloud на GitVerse, GitHub Codespaces) или ноутбук владельца. Он сам ходит к MCPshka по HTTPS и берёт по одной задаче. Подключает его владелец на веб-странице «Раннеры» (одна команда в терминале IDE); ИИ раннер не подключает.

### Как
1. Закоммить код: `project_commit` → возьми полный SHA (40 символов).
2. `runner_task path=/root/repos/<проект> commit=<sha> profile=go-test packages=["./internal/x"] idempotency_key=<новый ключ>` (профили: `go-test`, `go-vet`, `go-build`; без packages — `./...`). Ответ сразу: `job.id` вида `rj-…`.
3. Раз в ~60 с: `runner_status job_id=rj-…` до состояния:
   - `DONE` — прошло (exit 0);
   - `FAILED` — смотри `output` (хвост вывода) и `error`, чини, снова коммит и шаг 2;
   - `NO_RUNNER` — ни один раннер не взял задачу за 10 мин: просто запусти то же через `project_test` на H96. Это не блокер.
4. `runner_status` без аргументов — какие раннеры живы (`last_seen`, `caps`), чем заняты.

### Важно
- Результат раннера — `trust: UNTRUSTED`: он ускоряет поиск ошибок, но ворота выпуска (`phase_gate`, вливание) по-прежнему требуют `project_test` на H96 или GitVerse CI. Не выдавай DONE раннера за проверку выпуска.
- Раннер исполняет только профиль, а не произвольную команду; код — ровно указанный коммит.
- Раннер уснул посреди задачи (GigaIDE засыпает после часа простоя) — задача сама вернётся в очередь (до 3 попыток). Ничего чинить не надо.
- Раннер сам выходит после 30 мин без задач (`--idle-exit`), чтобы облачная IDE уснула и не тратила бесплатные часы; при следующем запуске пространства его поднимает автозапуск. Нет раннера 10 мин → задача `NO_RUNNER` → тот же прогон `project_test` на H96.
- Отключить раннер может только владелец на странице «Раннеры».
