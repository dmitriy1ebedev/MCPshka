# Подключение облаков с любого устройства

Облако подключается из чата одной ссылкой, без терминала и проброса портов.

1. В чате: «подключи Google Drive» → `storage_connect provider=drive`.
2. MCPshka отвечает ссылкой `https://<публичный адрес MCPshka>/storage/connect/<код>` (одноразовая, 10 минут).
3. Открыть её в любом браузере (телефон, планшет, компьютер), войти в облако и разрешить доступ.
4. Страница «Готово» — токен уже в root-only vault; проверить `storage_auth_status`.

MCPshka получает код по адресу `/storage/callback`, обменивает его на токен с PKCE и передаёт брокеру (`auth_accept`). Токен не проходит через чат и не показывается. В конфиг rclone записываются и `client_id`/`client_secret` приложения, иначе rclone не сможет обновлять токен.

## Один раз: OAuth-приложение каждого облака

Встроенные ключи rclone разрешают возврат только на `localhost`, поэтому нужно своё приложение с адресом возврата `https://<публичный адрес MCPshka>/storage/callback`. Затем `storage_oauth_app_set provider=… client_id=… client_secret=…` (хранится в `/var/lib/mcpshka/secrets/storage-oauth.json`, 0600). Если приложения нет, `storage_connect` сам подскажет шаги.

- **Google Drive** — console.cloud.google.com: включить Google Drive API; OAuth consent screen (External, себя — тестовым пользователем); Credentials → OAuth client ID → Web application с указанным redirect URI.
- **Яндекс.Диск** — oauth.yandex.ru: приложение «Веб-сервисы», тот же Redirect URI, доступ к Яндекс.Диску (чтение и запись).
- **Dropbox** — dropbox.com/developers/apps: Scoped access, тот же Redirect URI, разрешения files.content.* и files.metadata.*.

iCloud Drive так не подключается: у Apple нет OAuth для пользовательского iCloud Drive.

Публичный адрес пропускает только `/storage/connect/*` и `/storage/callback` (Caddy, `/etc/caddy/mcpshka-faceid.caddy`).
