# Доступ к CI-площадкам

Аудит 17.11.2026 (UTC), база 0.16.0. Наблюдения API — UNTRUSTED, не разрешение на выпуск.

| Площадка | Проверено через git_provider_query | Состояние CI | Что требуется |
|---|---|---|---|
| GitHub | capabilities: credential_present; whoami: dmitriy1ebedev; ci_runs доступны | Последний run 44105829279 успешен (temporary pull runner); это не доказательство release gate | Исправить PyYAML в cloud.yml; перед назначением проверить Actions/workflow permissions и бесплатную квоту. providers_status возвращает квоту UNKNOWN: не считать её остатком 2000 минут |
| GitVerse | capabilities: credential_present; whoami: dmitriy_1ebedev; ci_runs доступны | Run 2135059 снимка 474d1c8 — waiting; предыдущий 2128119 cancelled | API доступен, исполнение сейчас не доказано; ограничивать ожидание, перераспределять шард при инфраструктурном отказе |
| MosHub (GitLab API) | capabilities: credential_present; whoami: lda6994; ci_runs доступны | Pipeline 95602, 95595, 95586 от 12.11.2026 — failed | Проверить jobs/logs; runner tag appsechub; образ MOSHUB_CI_IMAGE и доступ к зависимостям. Общий failed пока нельзя считать ошибкой кода |
| SourceCraft | Зеркало, в распределение CI не включается | CI не проверялся | Ничего для этого выпуска |

Новых токенов для API не требуется. Право dispatch/push и доступность раннера не выводятся из whoami. Отдельных CI-секретов для запуска go vet/go test снимка не нужно; production-секреты на площадки не передаются. Если бесплатная квота GitHub недоступна для чтения или исчерпана, площадка должна пропускаться, без платного использования. Реальные новые CI-запуски и публикация 0.16.1 этим аудитом не подтверждены.
