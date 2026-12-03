"""wreq sidecar: one process that performs every HTTP request of the
wandersim CLI through wreq, multiplexed over framed stdio.

The wire format is documented in protocol.py and mirrored by
internal/adapters/wreq/frame.go.
"""
