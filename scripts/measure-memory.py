"""Sample one foreground BQShell instance and its private WebKit services on macOS."""

import argparse
import csv
import math
import re
import statistics
import subprocess
import sys
import time


def services(pid):
    domain = subprocess.check_output(["launchctl", "print", f"pid/{pid}"], text=True)
    tasks = {str(pid): "Main"}
    for child, kind in re.findall(
        r"^\s*([1-9]\d*)\s+\S+\s+com\.apple\.WebKit\.(\w+)", domain, re.M
    ):
        tasks[child] = kind
    if not {"GPU", "WebContent", "Networking"}.issubset(tasks.values()):
        raise RuntimeError(f"未发现完整的 WebKit 进程组 {tasks}")
    return tasks


def sample(pid):
    tasks = services(pid)
    report = subprocess.check_output(
        ["footprint", "--noCategories", "-f", "bytes", *tasks], text=True
    )
    values = {}
    sections = re.split(r"^.*?\[(\d+)\]:.*Footprint:.*$", report, flags=re.M)
    for child, section in zip(sections[1::2], sections[2::2]):
        value = re.search(r"^\s*phys_footprint:\s+(\d+) B", section, re.M)
        if value:
            values[child] = int(value[1])
    if values.keys() != tasks.keys() or tasks != services(pid):
        raise RuntimeError("采样期间进程组改变或数据缺失，请重新采样")
    return values, tasks


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("pid", type=int, help="BQShell 主进程 PID")
    parser.add_argument("--seconds", type=int, default=300)
    args = parser.parse_args()
    if args.seconds < 2:
        parser.error("--seconds 至少为 2")
    totals = []
    out = csv.writer(sys.stdout, lineterminator="\n")
    out.writerow(["elapsed", "main", "web", "gpu", "network", "other", "total", "pids"])
    start = time.monotonic()
    for tick in range(0, args.seconds, 2):
        time.sleep(max(0, start + tick - time.monotonic()))
        elapsed = time.monotonic() - start
        if elapsed > tick + 2:
            raise RuntimeError("采样超时，请重新采样")
        values, tasks = sample(args.pid)
        total = sum(values.values())
        totals.append(total)
        groups = [
            sum(values[p] for p in tasks if tasks[p] == kind)
            for kind in ("Main", "WebContent", "GPU", "Networking")
        ]
        pids = " ".join(f"{tasks[p]}={p}" for p in tasks)
        out.writerow([round(elapsed, 3), *groups, total - sum(groups), total, pids])
        sys.stdout.flush()
    time.sleep(max(0, start + args.seconds - time.monotonic()))
    p95 = sorted(totals)[math.ceil(len(totals) * 0.95) - 1]
    print(
        f"n={len(totals)} median={statistics.median(totals) / 2**20:.2f} MiB "
        f"P95={p95 / 2**20:.2f} MiB",
        file=sys.stderr,
    )


if __name__ == "__main__":
    main()
