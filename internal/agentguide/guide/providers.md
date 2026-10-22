# Площадки (провайдеры)

| Площадка | Роль | Правило |
|---|---|---|
| GitHub Actions | основной CI и сборка ARM64-релиза | минуты ограничены (2000/мес); черновые PR CI не запускают — помечай PR готовым только для релиза |
| GitVerse CI | второй полный CI (`release-suite`) | `forge_ci provider=gitverse mode=publish commit=<sha>` (любой коммит, ветки тоже) → `forge_ci mode=status` → после прогона `integration_test_prepare evidence=gitverse` |
| MosHub | третья независимая площадка (HTTPS, проверенный TLS) | `forge_ci provider=moshub mode=publish/status`; SSH не доверяем (ключи хоста не совпадают с опубликованными) |
| GigaIDE Cloud | разовые тяжёлые прогоны | **только бесплатная квота (~60 ч/нед); платное запрещено владельцем** — MCPshka откажет сама |
| VPS 195.133.66.248 | внешняя проверка доступности, лёгкие задачи | 1 vCPU / 1 ГБ — не для тестов MCPshka |
| H96 | деплой, verify, изолированные тесты проектов | прод: тяжёлое — по одному, с низким приоритетом |

Состояние и остаток квот — `providers_status`. Где у площадки нет API (запуск GigaIDE, секреты GitVerse) — `browser_run` с сохранённой сессией владельца. Офлайн-образ CI для MosHub собирает GitVerse CI (`moshub-ci-image.yml`, секрет `MOSHUB_REGISTRY_TOKEN`), MosHub берёт его из переменной `MOSHUB_CI_IMAGE`.
