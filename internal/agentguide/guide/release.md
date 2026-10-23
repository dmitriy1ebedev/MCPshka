
# Выпуск MCPshka

Нужен активный Face ID (`admin_session_status`; нет — `admin_session_prepare` → `admin_session_begin`, ссылку дать в конце хода). Store защищённого репо: `f4bf4ece6766df20cb72d59f3ab2c4e8`.

1. **Подготовка ветки.** `const Version` в `internal/mcpserver/server.go`, `docs/releases/RELEASE_<v>.md`, коммит. `go build ./... && go vet ./...` локально — можно; полный `go test ./...` — нет (хук запретит), только точечные пакеты.
2. **ROADMAP до вливания**: реестр багов, «Очередь» (меняет SHA ROADMAP — поэтому сейчас).
3. **GitVerse CI:** `forge_ci provider=gitverse mode=publish commit=<sha>` → `job_wait` → ~10 мин → `mode=status` до `observed_pass`. Падение: логи `GET https://api.gitverse.ru/repos/dmitriy_1ebedev/mcpshka/actions/runs/<id>/jobs` и `/actions/jobs/<id>/logs` (токен — только из файла в переменную, не печатать). `provider_operation_failed`/`provider_unverified` — GitVerse бывает нестабилен, повтор.
4. **Вливание:** `integration_ship path=/root/repos/mcpshka branch=<ветка> commit=<sha> evidence=gitverse` — повторять тот же вызов каждые ~60 с. Запускать **только после** `observed_pass`, иначе подготовка упадёт FAILED (тогда `integration_cancel` элемента и заново). На `READY_FOR_APPROVAL` → `integration_approve(store_id, permit_id)` → `integration_ship` с `approval_id` до `PUBLISHED`. Воркер fast-forward идёт 3–6 мин.
5. **Сборка:** `release_build_prepare` **без** `evidence` (до 0.1.173 схема врёт) → `state=PREPARING`, `manifest.source.release_digest`.
6. **Раскладка:** `release_local` (version, current_version, source_digest, build_permit, launch_id, test_permit = GitVerse-permit вливания), новый ключ на каждый вызов. До 0.1.173 стадия STAGED не успевает в 60-секундный таймаут клиента (BUG-66) — тогда резерв: `bash /root/mcpshka-run/bootstrap-build.sh <sha> <v>` (≈15 мин, в фоне) → `python3 -I /root/mcpshka-run/bootstrap-stage.py <sha> <v> <текущая>` (должно быть `READY`).
7. **Установка:** пока нет `release_apply` — владелец: `! bash /root/mcpshka-run/apply-release.sh <v>`. Потом `project_verify expected_version=<v>` (rollback-проба может таймаутить — BUG-68), строка в «Релизы», запись в EVIDENCE_LOG, чекпоинт.
