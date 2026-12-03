"""The sidecar's event loop.

A reader thread decodes frames from stdin and hands them to the asyncio
loop; each REQUEST becomes a task that streams the response back as HEAD,
DATA... and END (or ERROR) frames. Every body read is forwarded the moment
it arrives: nothing is buffered or batched, so model tokens reach the CLI
in real time. The process exits when stdin closes.
"""

from __future__ import annotations

import asyncio
import datetime
import sys
import threading
from importlib.metadata import PackageNotFoundError, version
from typing import BinaryIO

import wreq
from wreq import exceptions as wx

from . import protocol as p
from .protocol import ErrorKind, Frame, Type


class Writer:
    """Serialises frames onto stdout and flushes each one immediately."""

    def __init__(self, out: BinaryIO) -> None:
        self._out = out
        self._lock = threading.Lock()

    def send(self, frame: Frame) -> None:
        data = p.encode(frame)
        with self._lock:
            self._out.write(data)
            self._out.flush()

    def error(self, stream: int, kind: ErrorKind, message: str) -> None:
        self.send(Frame(Type.ERROR, stream, p.json_payload({"kind": kind, "message": message})))


def _classify(exc: BaseException) -> ErrorKind:
    if isinstance(exc, wx.TimeoutError):
        return ErrorKind.TIMEOUT
    if isinstance(exc, wx.TlsError):
        return ErrorKind.TLS
    if isinstance(exc, (wx.ConnectionError, wx.ConnectionResetError, wx.ProxyConnectionError)):
        return ErrorKind.CONNECT
    if isinstance(exc, (wx.BodyError, wx.DecodingError, wx.RequestError, wx.RedirectError)):
        return ErrorKind.PROTOCOL
    return ErrorKind.INTERNAL


def _header_pairs(headers: object) -> list[list[str]]:
    return [[bytes(k).decode("latin-1"), bytes(v).decode("latin-1")] for k, v in headers]  # type: ignore[union-attr]


def _emulation(name: str | None) -> object | None:
    if not name:
        return None
    try:
        return getattr(wreq.Emulation, name)
    except AttributeError as exc:
        raise ValueError(f"unknown emulation {name!r}") from exc


class Server:
    def __init__(self, inp: BinaryIO, out: BinaryIO, emulation: str | None) -> None:
        self._in = inp
        self._writer = Writer(out)
        self._client = wreq.Client(**({"emulation": _emulation(emulation)} if emulation else {}))
        self._tasks: dict[int, asyncio.Task[None]] = {}

    async def run(self) -> None:
        loop = asyncio.get_running_loop()
        done = asyncio.Event()
        self._writer.send(Frame(Type.HELLO, 0, p.json_payload({"protocol": p.VERSION, "wreq": _wreq_version()})))

        def pump() -> None:
            try:
                while (frame := p.read(self._in)) is not None:
                    loop.call_soon_threadsafe(self._dispatch, frame)
            except (p.ProtocolError, OSError) as exc:
                print(f"wreq_sidecar: {exc}", file=sys.stderr)
            finally:
                loop.call_soon_threadsafe(done.set)

        threading.Thread(target=pump, name="frames", daemon=True).start()
        await done.wait()
        for task in list(self._tasks.values()):
            task.cancel()
        if self._tasks:
            await asyncio.gather(*self._tasks.values(), return_exceptions=True)

    def _dispatch(self, frame: Frame) -> None:
        if frame.type is Type.REQUEST:
            if frame.stream in self._tasks:
                self._writer.error(frame.stream, ErrorKind.PROTOCOL, "stream id in use")
                return
            task = asyncio.get_running_loop().create_task(self._handle(frame))
            self._tasks[frame.stream] = task
            task.add_done_callback(lambda t, s=frame.stream: self._finished(s, t))
        elif frame.type is Type.CANCEL:
            if task := self._tasks.get(frame.stream):
                task.cancel()
        else:
            self._writer.error(frame.stream, ErrorKind.PROTOCOL, f"unexpected {frame.type.name}")

    def _finished(self, stream: int, task: asyncio.Task[None]) -> None:
        self._tasks.pop(stream, None)
        # A task cancelled before its first step never runs _handle, so
        # it cannot report itself: every stream must still end in a frame.
        if task.cancelled():
            self._writer.error(stream, ErrorKind.CANCELLED, "cancelled")

    async def _handle(self, frame: Frame) -> None:
        sid = frame.stream
        try:
            meta, body = p.split_request(frame.payload)
            kwargs: dict[str, object] = {}
            if headers := meta.get("headers"):
                kwargs["headers"] = {k: v for k, v in headers}
            if body:
                kwargs["body"] = body
            if timeout := meta.get("timeout_ms"):
                kwargs["timeout"] = datetime.timedelta(milliseconds=timeout)
            if emulation := _emulation(meta.get("emulation")):
                kwargs["emulation"] = emulation
            method = getattr(wreq.Method, str(meta["method"]).upper())
            resp = await self._client.request(method, meta["url"], **kwargs)
            try:
                head = {"status": resp.status.as_int(), "headers": _header_pairs(resp.headers)}
                self._writer.send(Frame(Type.HEAD, sid, p.json_payload(head)))
                async with resp.stream() as streamer:
                    async for chunk in streamer:
                        if isinstance(chunk, memoryview) and len(chunk):
                            self._writer.send(Frame(Type.DATA, sid, bytes(chunk)))
            finally:
                await resp.close()
            self._writer.send(Frame(Type.END, sid))
        except asyncio.CancelledError:
            self._writer.error(sid, ErrorKind.CANCELLED, "cancelled")
        except (p.ProtocolError, KeyError, ValueError, AttributeError) as exc:
            self._writer.error(sid, ErrorKind.PROTOCOL, f"bad request: {exc}")
        except Exception as exc:  # every upstream failure becomes a typed ERROR frame
            self._writer.error(sid, _classify(exc), str(exc))


def _wreq_version() -> str:
    try:
        return version("wreq")
    except PackageNotFoundError:
        return "unknown"
