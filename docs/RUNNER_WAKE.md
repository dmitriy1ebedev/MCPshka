# Побудка pull-раннеров

`forge_ci provider=github|gitverse|moshub|gigaide mode=runner idempotency_key=…`
будит площадку без публикации исходников. `commit` не нужен. Ожидайте тот же job
через `job_wait`; JSON результата имеет схему `mcpshka.runner-wake/v1`.

Для CI Go-процесс создаёт одноразовую регистрацию на 20 минут и передаёт её
скрипту только через окружение. Скрипт отправляет один POST на `main`.
После неоднозначного ответа `DISPATCH_UNVERIFIED_DO_NOT_REPLAY` сначала проверьте
регистрацию через `runner_status`; не отправляйте новый dispatch вслепую.
`accepted` означает принятую побудку, а результат теста показывает `runner_status`.

GitHub/GitVerse запускают `runner.yml`, MosHub — отдельный job `runner`.
На площадке одновременно работает один такой job, максимум 45 минут;
агент выходит после трёх минут без заданий. Ключ регистрации читается из
окружения, конфигурация лежит во временном каталоге. Токен GitHub/GitVerse
маскируется до запуска агента; токен MosHub не подставляется в команды.

Публичный адрес берётся из того же `MCPSHKA_PASSKEY_ORIGIN`, что и `/runner/setup`.
Ключи API площадок остаются на H96, в существующих хранилищах forge CI.

## GigaIDE

Адрес пространства не найден в текущей записи `provider/gigaide-cloud`.
Оператор задаёт `MCPSHKA_GIGAIDE_WORKSPACE_URL` в окружении MCPshka.
Побудка открывает этот URL существующим браузером с сохранённым профилем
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
