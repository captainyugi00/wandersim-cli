"""Frame codec shared by the sidecar and its tests.

Every frame is::

    u32 length (big endian, of everything after this field)
    u8  type
    u32 stream id
    ... payload

A REQUEST payload is a u32 JSON length, the JSON metadata, then the raw
request body. HEAD and ERROR payloads are JSON; DATA is raw body bytes.
"""

from __future__ import annotations

import enum
import json
import struct
from dataclasses import dataclass
from typing import BinaryIO

VERSION = 1
"""Protocol version announced in HELLO; bump on incompatible changes."""

MAX_FRAME = 16 << 20
"""Largest frame either side accepts."""

_LEN = struct.Struct(">I")
_HEAD = struct.Struct(">BI")


class Type(enum.IntEnum):
    HELLO = 1
    REQUEST = 2
    CANCEL = 3
    HEAD = 4
    DATA = 5
    END = 6
    ERROR = 7


class ErrorKind(enum.StrEnum):
    CONNECT = "connect"
    TIMEOUT = "timeout"
    TLS = "tls"
    PROTOCOL = "protocol"
    CANCELLED = "cancelled"
    INTERNAL = "internal"


class ProtocolError(Exception):
    """The peer sent something that is not a valid frame."""


@dataclass(frozen=True, slots=True)
class Frame:
    type: Type
    stream: int
    payload: bytes = b""


def encode(frame: Frame) -> bytes:
    body = _HEAD.pack(frame.type, frame.stream) + frame.payload
    return _LEN.pack(len(body)) + body


def read(stream: BinaryIO) -> Frame | None:
    """Read one frame; None on a clean end of stream."""
    raw = _read_exact(stream, _LEN.size)
    if raw is None:
        return None
    (length,) = _LEN.unpack(raw)
    if length < _HEAD.size or length > MAX_FRAME:
        raise ProtocolError(f"bad frame length {length}")
    body = _read_exact(stream, length)
    if body is None:
        raise ProtocolError("stream ended inside a frame")
    kind, stream_id = _HEAD.unpack_from(body)
    try:
        frame_type = Type(kind)
    except ValueError as exc:
        raise ProtocolError(f"unknown frame type {kind}") from exc
    return Frame(frame_type, stream_id, body[_HEAD.size :])


def _read_exact(stream: BinaryIO, n: int) -> bytes | None:
    buf = bytearray()
    while len(buf) < n:
        chunk = stream.read(n - len(buf))
        if not chunk:
            if buf:
                raise ProtocolError("stream ended inside a frame")
            return None
        buf += chunk
    return bytes(buf)


def json_payload(value: object) -> bytes:
    return json.dumps(value, separators=(",", ":")).encode()


def request_payload(meta: dict, body: bytes = b"") -> bytes:
    raw = json_payload(meta)
    return _LEN.pack(len(raw)) + raw + body


def split_request(payload: bytes) -> tuple[dict, bytes]:
    if len(payload) < _LEN.size:
        raise ProtocolError("short request payload")
    (n,) = _LEN.unpack_from(payload)
    end = _LEN.size + n
    if end > len(payload):
        raise ProtocolError("request metadata overruns the frame")
    return json.loads(payload[_LEN.size : end]), payload[end:]
