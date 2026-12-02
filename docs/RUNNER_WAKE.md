# Побудка CI

`forge_ci provider=github|gitverse|moshub|sourcecraft mode=runner idempotency_key=…`
запускает CI на `main` публичного экспорта открытого ядра. Площадки используют
свои опубликованные workflow. Для проверки результата используйте статус CI
площадки.

Для закрытых заданий offbox передаёт `commit=private` на GitHub, GitVerse
или MosHub. После проверки приватности репозитория MCPshka создаёт одноразовую
регистрацию pull-раннера и отправляет один POST. При недоступности подходящего
раннера offbox может выполнить задание на H96.

Ожидайте тот же job через `job_wait`. JSON побудки имеет схему
`mcpshka.runner-wake/v1`. После `DISPATCH_UNVERIFIED_DO_NOT_REPLAY` сначала
проверьте запуск на площадке или регистрацию закрытого pull-раннера через
`runner_status`.

Готовый pull-раннер выходит после трёх минут без заданий. Публичный адрес
для закрытого агента берётся из `MCPSHKA_PASSKEY_ORIGIN`. Ключи API
площадок остаются на H96.

## GigaIDE

Адрес пространства не найден в текущей записи `provider/gigaide-cloud`.
Оператор задаёт `MCPSHKA_GIGAIDE_WORKSPACE_URL` в окружении MCPshka.
Для `forge_ci provider=gigaide mode=runner` побудка открывает этот URL существующим браузером с сохранённым профилем
его хоста, затем ждёт IDE. `browser_run site=gigaide` использует тот же профиль.
При странице входа возвращается `LOGIN_NEEDED`; повторный вход выполняет владелец.

Установщик `/runner/setup` сохраняет агент и ключ в пространстве,
добавляет запуск в `.bashrc` и создаёт `keeper.code-workspace`.
Откройте этот workspace и один раз разрешите автоматические задачи:
его задача `folderOpen` запускает агент и при отсутствии восстановленного терминала.
Открытый каталог MCPshka также содержит такую задачу.
Побудка подтверждает открытие IDE; регистрацию агента проверяйте отдельно.

Контракты: [GitHub dispatch](https://docs.github.com/en/rest/actions/workflows),
[GitLab pipeline](https://docs.gitlab.com/api/pipelines/),
[VS Code automatic tasks](https://code.visualstudio.com/docs/debugtest/tasks).

## Авторежим 0.16.5

Offbox выбирает живой раннер; если подходящего нет, будит площадки по живости
и давности использования. GitVerse с waiting/cancelled и MosHub без online
appsechub-раннера не получают новые задания. При недоступности CI очередь
доходит до GigaIDE. `postStartCommand` запускает `.devcontainer/start-runner.sh`;
блокировка агента не даёт повторному пробуждению создать второй процесс.

Для автоматической GigaIDE-побудки нужен наблюдённый остаток бесплатного бюджета
`MCPSHKA_GIGAIDE_VCPU_HOURS_REMAINING`. Резервируется время ограниченной сессии
(два vCPU, минимум час); неизвестный или недостаточный остаток запрещает
побудку. Резерв и одна незавершённая побудка сохраняются между процессами.
Регистрацию, online/offline и последнюю задачу показывают runner_status и MOTD.

Проверка 18.11: GitVerse API доступен, но последние запуски только waiting
и мгновенные cancelled; подтверждения исчерпания квоты нет. MosHub API
доступен, последний наблюдаемый pipeline 95602 от 12.11 завершился failed;
одного этого статуса недостаточно для вывода о причине или квоте.
