from pathlib import Path
import runpy

Checks = runpy.run_path(str(Path(__file__).resolve().parents[1] / "forges/runner_wake_checks.py"))["WakeChecks"]


class TestRunnerWake(Checks):
    site = "gitverse"


del Checks
