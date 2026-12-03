"""Entry point: python -m wreq_sidecar [--emulation NAME]."""

from __future__ import annotations

import argparse
import asyncio
import sys

from .server import Server


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(prog="wreq_sidecar")
    parser.add_argument("--emulation", default=None, help="wreq.Emulation member, e.g. Chrome137")
    args = parser.parse_args(argv)
    asyncio.run(Server(sys.stdin.buffer, sys.stdout.buffer, args.emulation).run())
    return 0


if __name__ == "__main__":
    sys.exit(main())
