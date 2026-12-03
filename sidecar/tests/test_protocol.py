import io

import pytest

from wreq_sidecar import protocol as p


def test_round_trip() -> None:
    frames = [p.Frame(p.Type.DATA, 7, b"abc"), p.Frame(p.Type.END, 7)]
    buf = io.BytesIO(b"".join(p.encode(f) for f in frames))
    assert [p.read(buf), p.read(buf), p.read(buf)] == [*frames, None]


def test_request_payload() -> None:
    meta, body = p.split_request(p.request_payload({"url": "u"}, b"\x00body"))
    assert meta == {"url": "u"} and body == b"\x00body"


@pytest.mark.parametrize(
    "raw",
    [b"\x00\x00\x00\x01x", b"\x00\x00\x00\x09\x63\x00\x00\x00\x01xxxx", b"\x00\x00"],
)
def test_bad_frames(raw: bytes) -> None:
    with pytest.raises(p.ProtocolError):
        p.read(io.BytesIO(raw))


def test_short_request() -> None:
    with pytest.raises(p.ProtocolError):
        p.split_request(b"\x00\x00\x00\x09{}")
