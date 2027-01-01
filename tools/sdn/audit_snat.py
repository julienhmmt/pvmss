"""Compare PVE Simple zone IPv4 hooks to live rules without changing them."""

from collections import Counter
from pathlib import Path
import shlex
import subprocess


def compare(hooks, live):
    expected = Counter()
    for line in hooks:
        if not line.strip().startswith("post-up iptables "):
            continue
        parts = shlex.split(line)
        if parts[:3] != ["post-up", "iptables", "-t"] or len(parts) < 8:
            continue
        table = parts[3]
        if (table, *parts[4:6]) not in {
            ("nat", "-A", "POSTROUTING"),
            ("raw", "-I", "PREROUTING"),
        }:
            continue
        if not (("SNAT" in parts and table == "nat") or ("CT" in parts and "--zone" in parts and table == "raw")):
            continue
        expected[table, tuple(parts[5:])] += 1

    # iptables-save serializes both insert and append as -A.
    actual = Counter(
        (table, tuple(shlex.split(line)[1:]))
        for table, lines in live.items()
        for line in lines if line.startswith("-A ")
    )
    return [(table, count, actual[table, rule]) for (table, rule), count in expected.items()]


def main():
    hooks = Path("/etc/network/interfaces.d/sdn").read_text().splitlines()
    live = {
        table: subprocess.check_output(["iptables-save", "-t", table], text=True).splitlines()
        for table in ("nat", "raw")
    }
    rows = compare(hooks, live)
    if not rows:
        print("No supported IPv4 SNAT or conntrack hooks found.")
        return 2
    for index, (table, expected, actual) in enumerate(rows, 1):
        print(f"{index} {table} expected={expected} actual={actual} delta={actual - expected:+d}")
    return int(any(expected != actual for _, expected, actual in rows))


if __name__ == "__main__":
    raise SystemExit(main())
