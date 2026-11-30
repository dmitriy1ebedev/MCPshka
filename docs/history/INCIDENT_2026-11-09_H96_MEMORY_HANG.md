# Инцидент 09.11.2026: H96 висел 15:28–18:56 МСК (своп-трэш)

Карточки: MCP-159 (детект нехватки памяти), MCP-160 (service_action smbd, лимиты DIAG).

## Хронология (доказательства)

| Время МСК | Факт | Источник |
|---|---|---|
| 15:28:06 | последний замер DIAG collector | diag.sqlite infra_samples/events |
| 15:28:25 | брокер рвёт соединения `broker.sock: connection reset by peer` | audit.jsonl (12:28Z) |
| 15:28:35 | последняя строка Z2M | docker logs zigbee2mqtt |
| 15:29 → | каждый новый `python3` в HA (command_line) — код -11 | docker logs homeassistant |
| 15:28 → | темп PID на хосте ~2000/мин → ~5/мин | daemon.log `bg spare spawned host pid=` |
| 15:53:4x | исходящий трафик .173: ~260 пак/мин → 2; HA замолчал | lan-observer ring.pcap01 |
| 15:53–18:56 | ядро отвечает на ARP и mDNS, Tailscale и ssh мертвы | pcap |
| 18:56, 19:08 | ручной ребут | journalctl --list-boots |

IP приставки не менялся: весь день 192.168.77.10 с MAC 7a:ce:aa:c8:ed:21, DHCP не запрашивался (адрес статический, NM `Supervisor eth0`). Адрес .174 — запись в интерфейсе роутера.

## Причина

1. **Спрос на память ≈ объём RAM.** Через 30 мин после загрузки (memory.current + swap.current по cgroup): HA ~720 МБ, torrserver ~540 МБ, сессии Claude Code с демоном и bg-spare ~1,4 ГБ, desktop-commander ~220 МБ, tg_stat1c ~180 МБ, mcpshka ~145 МБ, Z2M ~140 МБ, matter ~115 МБ, docker+containerd ~200 МБ — больше 3,7 ГБ RAM. zram (lzo, 1,8 ГБ) уже заполнен на 72%.
2. **Своп скрывал нехватку.** zram 1,8 ГБ + /swapfile 4 ГБ на eMMC. OOM-killer не срабатывает, пока своп не кончился, поэтому хост часами трэшит. В ядре нет PSI (`CONFIG_PSI is not set`), earlyoom/oomd не стояли.
3. **Текучка процессов.** ~1800 fork/мин (`/proc/stat processes`): опросные bash-скрипты (gateway-observer, iphone-wifi-health, homekit-monitor, yandex-*), `systemctl`/`docker` от брокера, `git` от mcpshka, плюс перезапуск bg-spare демоном Claude Code каждые 2 мин (~400 МБ на запуск). Под нехваткой памяти каждый exec — это major faults.
4. **Конкретный триггер в 15:28 неизвестен.** Журнал за день потерян: `armbian-truncate-logs` каждые 15 мин делал `journalctl --relinquish-var` и переводил journald в RAM до следующей загрузки.

## Что сделано на хосте (packaging/native/h96/host-hardening.sh)

- dpkg-divert `armbian-truncate-logs` без relinquish-var — журнал остаётся на диске.
- earlyoom `-m 6 -s 15`: сначала убивает claude/codex/ffmpeg/torrserver/go, не трогает HA/Z2M/MQTT/ssh/Tailscale/MCPshka.
- `/swapfile` отключён (swapoff + закомментирован в fstab).
- torrserver: CacheSize 2 ГБ → 256 МБ, PreloadCache 50, ConnectionsLimit 25.
- Выключены NFSU2 (test-0-1-a-16, mobile-funnel, lan-cert.timer) и Lane-выход awg-test (`exits.remove`; конфиг в /etc/lane/secrets/amnezia-archive).
- `~/.claude/settings.json` `daemonColdStart: ask`.

## Пробелы MCPshka и DIAG (→ MCP-159/160)

- host_triage, homeguard и DIAG не видят своп-трэш: после инцидента DIAG ответил «7 ok, signals []».
- DIAG agent: «persistent observer history is not available», хотя diag.sqlite и pcap-кольцо хранят нужное.
- service_action restart smbd: `unsafe systemctl property request:` — triage предлагает действие, которое не проходит.
- diag_investigation_start не показывает лимиты в схеме, ошибка без поля.
- Нет инструмента для воркдерева под новую ветку; mcpshka не может писать в /root/repos.
