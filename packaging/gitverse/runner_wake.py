#!/usr/bin/env python3
"""Wake the gitverse pull runner once."""
from pathlib import Path
import runpy
import sys

wake = runpy.run_path(str(Path(__file__).resolve().parents[1] / "forges/runner_wake.py"))
if __name__ == "__main__":
    sys.exit(wake["main"]("gitverse"))
