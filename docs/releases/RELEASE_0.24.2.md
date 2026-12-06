# MCPshka 0.24.2 — скрипты в проектах (04.12.2026)

- Интерпретаторы (python3, bash, node…) запускаются через exec_start/project_run в любом git-проекте под /root/repos — так же, как уже разрешённые go test и make, которые и так выполняют произвольный код проекта (решение владельца 03.12: проект свободен, откат — git). Вне проекта и привилегированные команды (systemctl, сеть, пакеты) — прежний отказ, root — брокер и Face ID.
- Повод: 04.12 ChatGPT не смог собрать Apple Health V65 — «command class is not enabled» на python3.
- Тест: internal/policy TestProjectScriptsRunInsideGitProjectOnly.
