# Changelog

Формат: [Keep a Changelog](https://keepachangelog.com/ru/1.1.0/), версии — [SemVer](https://semver.org/lang/ru/).
Подробности каждого выпуска — `docs/releases/RELEASE_<версия>.md`, баги — `BUGLOG.md`.

## [Unreleased]

### Исправлено
- MosHub offline CI image собирается без RUN-шагов (`packaging/moshub/ci-image/assemble.sh`: база golang + один слой с пакетами bookworm, пользователем moshub и кэшем модулей, `crane append`). Сборка от root через buildah в 0.3.1 не помогла: раннеры GitVerse сами живут в user namespace (BUG-20261103-2).
- `forge_ci provider=github status` судит каждый workflow по его последнему прогону: dispatch, отменённый более новым (concurrency), больше не даёт observed_fail.

## [0.3.2] — 2026-11-03

### Исправлено
- Отказ мутации, после которого заведомо ничего не произошло (ошибка ввода `forge_ci`, HOLD `integration_publish_main` до merge, устаревший heartbeat своей аренды — OWNER_BUSY, lease_token не той аренды при старте job), больше не съедает `idempotency_key`: квитанция PENDING снимается, повтор с тем же ключом проходит (BUG-20261103-5).
- `project_verify` больше не валит `git_clean` из-за неотслеживаемых локальных файлов (они не публикуются); грязными считаются только отслеживаемые изменения или обрезанный статус (BUG-20261103-6).
- `release_local` на стадии COLLECTING показывает, сколько МиБ образов собрано, и `next_action`: после fence можно сразу `release_apply` (BUG-20261103-7).
- Нативные тесты core129 не зависят от свободного места в `/tmp` раннера (BUG-20261103-8).
- `project_lease_status` распознаёт аренду, чей держатель не может её отпустить (job workflow исчез или roadmap_run остановлен): `writer_scope_state=orphaned`, `next_action` — stale preview/release вместо вечного «ждать держателя» (BUG-20261103-9).
- Воркфлоу MosHub CI-образа перезапускается и при правке самого себя (BUG-20261103-3).

### Добавлено
- `forge_ci provider=github` (plan/publish/mirror/status): от сервисного пользователя mcpshka по HTTPS с его токеном, без root и SSH; status читает Actions-прогоны точного коммита (BUG-20261103-10).
- `CHANGELOG.md`, `BUGLOG.md`.

## [0.3.1] — 2026-11-03

### Исправлено
- `roadmap_run` для Lane: заголовки `## P0: …` принимаются sealed-разбором ROADMAP (BUG-20261103-4).
- `integration_publish_main`: коллизия с неотслеживаемым файлом называется до merge (`CHECKOUT_UNTRACKED_COLLISION`), HOLD типизированы (BUG-20261103-1).
- MosHub offline CI image собирается от root на раннерах GitVerse (BUG-20261103-2).

### Изменено
- CI fan-out: GitVerse — единственный полный шлюз, MosHub и GitHub получают свою race-долю по весу пакетов (`packaging/ci/shard.py`), GitHub — ещё fuzz и ARM64. `docs/CI_FANOUT.md`.

## [0.3.0] — 2026-11-02

- Закрыты 125 карточек реестра r20 одним выпуском; подробности — `docs/releases/RELEASE_0.3.0.md`.
