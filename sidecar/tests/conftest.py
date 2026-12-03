"""Fixtures: a local HTTP/1.1 server with streaming endpoints, and a
running sidecar process speaking the frame protocol."""

from __future__ import annotations

import asyncio
import os
import subprocess
import sys
import threading
from collections.abc import Iterator
from pathlib import Path

import pytest

from wreq_sidecar import protocol as p

SIDECAR_DIR = Path(__file__).resolve().parents[1]
CHUNKS = [b"tok1 ", b"tok2 ", b"tok3"]
CHUNK_GAP = 0.15


async def _handle(reader: asyncio.StreamReader, writer: asyncio.StreamWriter) -> None:
    try:
        head = await reader.readuntil(b"\r\n\r\n")
        lines = head.decode().split("\r\n")
        method, path, _ = lines[0].split(" ", 2)
        headers = {k.lower(): v for k, v in (ln.split(": ", 1) for ln in lines[1:] if ": " in ln)}
        body = await reader.readexactly(int(headers.get("content-length", "0")))
        if path == "/stream":
            writer.write(b"HTTP/1.1 200 OK\r\nContent-Type: text/plain\r\nTransfer-Encoding: chunked\r\n\r\n")
            await writer.drain()
            for chunk in CHUNKS:
                writer.write(b"%x\r\n%s\r\n" % (len(chunk), chunk))
                await writer.drain()
                await asyncio.sleep(CHUNK_GAP)
            writer.write(b"0\r\n\r\n")
        elif path == "/echo":
            out = method.encode() + b" " + body + b" " + headers.get("x-probe", "").encode()
            writer.write(b"HTTP/1.1 200 OK\r\nContent-Length: %d\r\nX-Reply: yes\r\n\r\n%s" % (len(out), out))
        elif path == "/unavailable":
            writer.write(b"HTTP/1.1 503 Service Unavailable\r\nRetry-After: 2\r\nContent-Length: 4\r\n\r\nbusy")
        elif path == "/hang":
            await asyncio.sleep(30)
        await writer.drain()
    except (asyncio.IncompleteReadError, ConnectionError):
        pass
    finally:
        writer.close()


@pytest.fixture(scope="session")
def origin() -> Iterator[str]:
    loop = asyncio.new_event_loop()
    ready = threading.Event()
    port: list[int] = []

    async def start() -> None:
        server = await asyncio.start_server(_handle, "127.0.0.1", 0)
        port.append(server.sockets[0].getsockname()[1])
        ready.set()
        async with server:
            await server.serve_forever()

    thread = threading.Thread(target=lambda: loop.run_until_complete(start()), daemon=True)
    thread.start()
    ready.wait(5)
    yield f"http://127.0.0.1:{port[0]}"
    loop.call_soon_threadsafe(loop.stop)


class Sidecar:
    def __init__(self) -> None:
        env = {**os.environ, "PYTHONPATH": str(SIDECAR_DIR)}
        self.proc = subprocess.Popen(
            [sys.executable, "-m", "wreq_sidecar", "--emulation", "Chrome137"],
            stdin=subprocess.PIPE, stdout=subprocess.PIPE, env=env,
        )

    def send(self, frame: p.Frame) -> None:
        assert self.proc.stdin
        self.proc.stdin.write(p.encode(frame))
        self.proc.stdin.flush()

    def read(self) -> p.Frame | None:
        assert self.proc.stdout
        return p.read(self.proc.stdout)

    def close(self) -> int:
        assert self.proc.stdin
        self.proc.stdin.close()
        return self.proc.wait(10)


@pytest.fixture
def sidecar() -> Iterator[Sidecar]:
    s = Sidecar()
    yield s
    if s.proc.poll() is None:
        s.close()
