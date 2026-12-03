import asyncio
import io
import json
import time

from conftest import CHUNK_GAP, CHUNKS, Sidecar

from wreq_sidecar import protocol as p
from wreq_sidecar.protocol import Type
from wreq_sidecar.server import Server


def request(sid: int, url: str, method: str = "GET", body: bytes = b"", **meta: object) -> p.Frame:
    return p.Frame(Type.REQUEST, sid, p.request_payload({"method": method, "url": url, **meta}, body))


def hello(s: Sidecar) -> dict:
    frame = s.read()
    assert frame and frame.type is Type.HELLO
    return json.loads(frame.payload)


def test_hello(sidecar: Sidecar) -> None:
    info = hello(sidecar)
    assert info["protocol"] == p.VERSION and info["wreq"]
    assert sidecar.close() == 0


def test_echo(sidecar: Sidecar, origin: str) -> None:
    hello(sidecar)
    sidecar.send(request(1, origin + "/echo", "POST", b"payload", headers=[["X-Probe", "42"]]))
    head = sidecar.read()
    assert head and head.type is Type.HEAD
    meta = json.loads(head.payload)
    assert meta["status"] == 200 and ["x-reply", "yes"] in meta["headers"]
    body = b""
    while (f := sidecar.read()) and f.type is Type.DATA:
        body += f.payload
    assert f and f.type is Type.END
    assert body == b"POST payload 42"


def test_stream_is_forwarded_as_it_arrives(sidecar: Sidecar, origin: str) -> None:
    """Each upstream chunk must reach us before the next one is sent."""
    hello(sidecar)
    sidecar.send(request(3, origin + "/stream"))
    assert (head := sidecar.read()) and head.type is Type.HEAD
    got, stamps = [], []
    while (f := sidecar.read()) and f.type is Type.DATA:
        got.append(f.payload)
        stamps.append(time.monotonic())
    assert b"".join(got) == b"".join(CHUNKS)
    assert len(got) == len(CHUNKS), "chunks were batched"
    assert stamps[-1] - stamps[0] >= CHUNK_GAP * (len(CHUNKS) - 1) * 0.8


def test_status_errors_are_responses(sidecar: Sidecar, origin: str) -> None:
    hello(sidecar)
    sidecar.send(request(5, origin + "/unavailable"))
    head = sidecar.read()
    assert head and json.loads(head.payload)["status"] == 503


def test_multiplexed_and_cancel(sidecar: Sidecar, origin: str) -> None:
    hello(sidecar)
    sidecar.send(request(10, origin + "/hang"))
    sidecar.send(request(11, origin + "/echo"))
    sidecar.send(p.Frame(Type.CANCEL, 10))
    seen: dict[int, list[Type]] = {}
    while not (Type.END in seen.get(11, []) and Type.ERROR in seen.get(10, [])):
        f = sidecar.read()
        assert f
        seen.setdefault(f.stream, []).append(f.type)
    assert seen[10] == [Type.ERROR]


def test_cancel_before_start_still_reports(origin: str) -> None:
    # Dispatching REQUEST and CANCEL in one loop step cancels the task
    # before its first step, so its body never runs.
    out = io.BytesIO()
    server = Server(io.BytesIO(), out, None)

    async def scenario() -> None:
        server._dispatch(request(12, origin + "/hang"))
        server._dispatch(p.Frame(Type.CANCEL, 12))
        await asyncio.sleep(0)
        await asyncio.sleep(0)

    asyncio.run(scenario())
    f = p.read(io.BytesIO(out.getvalue()))
    assert f and f.stream == 12 and f.type is Type.ERROR
    assert json.loads(f.payload)["kind"] == "cancelled"


def test_connect_error_and_bad_request(sidecar: Sidecar) -> None:
    hello(sidecar)
    sidecar.send(request(20, "http://127.0.0.1:9/"))
    sidecar.send(p.Frame(Type.REQUEST, 21, p.request_payload({"url": "x"})))
    errors = {}
    while len(errors) < 2:
        f = sidecar.read()
        assert f and f.type is Type.ERROR
        errors[f.stream] = json.loads(f.payload)["kind"]
    assert errors == {20: "connect", 21: "protocol"}


def test_timeout(sidecar: Sidecar, origin: str) -> None:
    hello(sidecar)
    sidecar.send(request(30, origin + "/hang", timeout_ms=200))
    f = sidecar.read()
    assert f and f.type is Type.ERROR and json.loads(f.payload)["kind"] == "timeout"
