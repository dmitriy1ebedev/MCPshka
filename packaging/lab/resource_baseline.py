#!/usr/bin/env python3
"""Low-overhead H96 steady-state resource baseline sampler for P0."""

import argparse
import glob
import json
import os
import statistics
import time


TRACKED = {
    "mcpshka": "/usr/local/bin/mcpshka mcp-http",
    "tunnel": "/usr/local/bin/tunnel-client run",
    "lane_health": "health.daemon",
    "laned": "laned.daemon",
    "laned_api": "laned.api_server",
    "homeassistant": "homeassistant",
    "mosquitto": "/usr/sbin/mosquitto",
    "go2rtc": "go2rtc",
    "torrserver": "torrserver --path /opt/ts",
    "matter": "matter-server",
    "dockerd": "/usr/bin/dockerd",
}


def mean(values):
    return round(statistics.mean(values), 2) if values else None


def rounded_min(values):
    return round(min(values), 2) if values else None


def rounded_max(values):
    return round(max(values), 2) if values else None


def read_cpu():
    with open("/proc/stat", "r") as f:
        parts = f.readline().split()
    values = [int(x) for x in parts[1:]]
    idle = values[3] + (values[4] if len(values) > 4 else 0)
    return sum(values), idle


def read_mem():
    out = {}
    with open("/proc/meminfo", "r") as f:
        for line in f:
            key, rest = line.split(":", 1)
            value = rest.strip().split()[0]
            if value.isdigit():
                out[key] = int(value)
    return out


def read_temp():
    values = []
    for path in glob.glob("/sys/class/thermal/thermal_zone*/temp"):
        try:
            raw = float(open(path, "r").read().strip())
            c = raw / 1000.0 if raw > 1000 else raw
            if -20 <= c <= 150:
                values.append(c)
        except (OSError, ValueError):
            pass
    return max(values) if values else None


def read_load():
    with open("/proc/loadavg", "r") as f:
        values = f.read().split()
    return tuple(float(x) for x in values[:3])


def read_cmdline(pid):
    try:
        raw = open("/proc/%d/cmdline" % pid, "rb").read()
        return raw.replace(b"\x00", b" ").decode("utf-8", "replace").strip()
    except OSError:
        return ""


def process_ticks_rss(pid):
    try:
        stat = open("/proc/%d/stat" % pid, "r").read()
        rest = stat[stat.rfind(")") + 2:].split()
        ticks = int(rest[11]) + int(rest[12])
        rss_kb = 0
        with open("/proc/%d/status" % pid, "r") as f:
            for line in f:
                if line.startswith("VmRSS:"):
                    rss_kb = int(line.split()[1])
                    break
        return ticks, rss_kb
    except (OSError, ValueError, IndexError):
        return None


def tracked_snapshot():
    out = {name: {"pids": [], "ticks": 0, "rss_kb": 0} for name in TRACKED}
    for entry in os.listdir("/proc"):
        if not entry.isdigit():
            continue
        pid = int(entry)
        cmdline = read_cmdline(pid)
        if not cmdline:
            continue
        for name, needle in TRACKED.items():
            if needle not in cmdline:
                continue
            values = process_ticks_rss(pid)
            if values is None:
                continue
            ticks, rss_kb = values
            out[name]["pids"].append(pid)
            out[name]["ticks"] += ticks
            out[name]["rss_kb"] += rss_kb
    return out


def disk_free_gib(path="/"):
    st = os.statvfs(path)
    return round((st.f_bavail * st.f_frsize) / float(1024 ** 3), 2)


def summarize_processes(start, end, elapsed):
    hz = float(os.sysconf(os.sysconf_names["SC_CLK_TCK"]))
    out = {}
    for name in TRACKED:
        a = start[name]
        b = end[name]
        delta = b["ticks"] - a["ticks"]
        if delta < 0 or set(a["pids"]) != set(b["pids"]):
            cpu = None
            continuity = "changed"
        else:
            cpu = round((delta / hz) / elapsed * 100.0, 2)
            continuity = "stable"
        out[name] = {
            "cpu_pct_one_core": cpu,
            "rss_mib_end": round(b["rss_kb"] / 1024.0, 2),
            "processes_end": len(b["pids"]),
            "continuity": continuity,
        }
    return out


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--settle-seconds", type=int, default=15)
    parser.add_argument("--duration-seconds", type=int, default=60)
    parser.add_argument("--interval-seconds", type=int, default=5)
    args = parser.parse_args()
    if args.duration_seconds < 20 or args.duration_seconds > 300:
        raise SystemExit("duration must be 20..300 seconds")
    if args.interval_seconds < 1 or args.interval_seconds > 30:
        raise SystemExit("interval must be 1..30 seconds")
    if args.settle_seconds < 0 or args.settle_seconds > 120:
        raise SystemExit("settle must be 0..120 seconds")

    if args.settle_seconds:
        time.sleep(args.settle_seconds)

    proc_start = tracked_snapshot()
    total_prev, idle_prev = read_cpu()
    started = time.monotonic()
    deadline = started + args.duration_seconds

    cpu_idle = []
    mem_available = []
    load1 = []
    temps = []

    while time.monotonic() < deadline:
        time.sleep(min(args.interval_seconds, max(0.0, deadline - time.monotonic())))
        total_now, idle_now = read_cpu()
        dt = total_now - total_prev
        di = idle_now - idle_prev
        if dt > 0:
            cpu_idle.append(100.0 * di / dt)
        total_prev, idle_prev = total_now, idle_now

        mem = read_mem()
        if "MemAvailable" in mem:
            mem_available.append(mem["MemAvailable"] / 1024.0)
        load1.append(read_load()[0])
        temp = read_temp()
        if temp is not None:
            temps.append(temp)

    elapsed = time.monotonic() - started
    proc_end = tracked_snapshot()
    mem = read_mem()
    load = read_load()

    result = {
        "schema": "mcpshka.resource-baseline/v1",
        "ok": True,
        "duration_seconds": round(elapsed, 2),
        "interval_seconds": args.interval_seconds,
        "samples": len(cpu_idle),
        "cpu_count": os.cpu_count(),
        "cpu_idle_pct": {
            "mean": mean(cpu_idle),
            "min": rounded_min(cpu_idle),
            "max": rounded_max(cpu_idle),
        },
        "mem_available_mib": {
            "mean": mean(mem_available),
            "min": rounded_min(mem_available),
            "max": rounded_max(mem_available),
            "end": round(mem.get("MemAvailable", 0) / 1024.0, 2),
            "total": round(mem.get("MemTotal", 0) / 1024.0, 2),
        },
        "swap_mib": {
            "total": round(mem.get("SwapTotal", 0) / 1024.0, 2),
            "free": round(mem.get("SwapFree", 0) / 1024.0, 2),
        },
        "load1": {"mean": mean(load1), "max": rounded_max(load1), "end": load[0]},
        "load5_end": load[1],
        "load15_end": load[2],
        "temperature_c": {"mean": mean(temps), "max": rounded_max(temps)},
        "disk_free_gib": disk_free_gib("/"),
        "tracked": summarize_processes(proc_start, proc_end, elapsed),
    }
    print(json.dumps(result, sort_keys=True))


if __name__ == "__main__":
    main()
