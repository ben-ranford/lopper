#!/usr/bin/env python3
"""Check or regenerate the fixed Prism WASM payload from the pinned npm archive."""
import argparse
import base64
import hashlib
import io
from pathlib import Path
import sys
import tarfile
import textwrap
import zlib

ARCHIVE_SHA512 = "E9tbneFW3uLCYX7unyctcMOtRniAtAJdQdVVUf71jvZmYTTdF9dge7DBWo8o3P8r5mgy72fZfz6HbVkoAQbe5g=="
WASM_SHA256 = "91bca0368f95850975819921a8f1a74c7ec4891545e1e3061b25055d2fd30fd5"
WASM_BYTES = 490430
COMPRESSED_BYTES = 171598
COMPRESSED_SHA256 = "be14a85169cc5bcd1f9c845735d04f882636876050f19948f407866d79cf408d"
ARCHIVE_LIMIT = 1024 * 1024
BEGIN = "// BEGIN GENERATED PRISM WASM PAYLOAD"
END = "// END GENERATED PRISM WASM PAYLOAD"


def verified_wasm(raw: bytes) -> bytes:
    if len(raw) > ARCHIVE_LIMIT:
        raise ValueError("Prism npm archive exceeds size bound")
    if base64.b64encode(hashlib.sha512(raw).digest()).decode() != ARCHIVE_SHA512:
        raise ValueError("Prism npm archive identity mismatch")
    with tarfile.open(fileobj=io.BytesIO(raw), mode="r:gz") as tar:
        entry = tar.getmember("package/src/prism.wasm")
        if not entry.isfile() or entry.size != WASM_BYTES:
            raise ValueError("Prism WASM is not the expected regular archive entry")
        stream = tar.extractfile(entry)
        if stream is None:
            raise ValueError("Prism WASM archive entry missing")
        wasm = stream.read(WASM_BYTES + 1)
    if len(wasm) != WASM_BYTES or hashlib.sha256(wasm).hexdigest() != WASM_SHA256:
        raise ValueError("Prism WASM identity mismatch")
    return wasm


def render_payload(wasm: bytes) -> str:
    compressed = zlib.compress(wasm, 9)
    if len(compressed) != COMPRESSED_BYTES or hashlib.sha256(compressed).hexdigest() != COMPRESSED_SHA256:
        raise ValueError("Compressed Prism artifact does not reproduce")
    rows = textwrap.wrap(base64.b64encode(compressed).decode(), 240)
    return (
        BEGIN + " (zlib level 9, base64; deterministic; do not hand-edit).\n"
        "function rubyPrismPayload() {\n  return [\n"
        + "".join(f"    '{row}',\n" for row in rows)
        + "  ].join('');\n}\n" + END
    )


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--write", action="store_true", help="regenerate the exact payload")
    args = parser.parse_args()
    detector = Path(__file__).with_name("inline_suppression_tracker.js")
    source = detector.read_text(encoding="utf-8")
    if source.count(BEGIN) != 1 or source.count(END) != 1:
        raise ValueError("expected exactly one generated payload region")
    start = source.index(BEGIN)
    finish = source.index(END, start) + len(END)
    expected = source[:start] + render_payload(verified_wasm(sys.stdin.buffer.read(ARCHIVE_LIMIT + 1))) + source[finish:]
    if len(expected.encode()) > 512 * 1024:
        raise ValueError("detector exceeds existing complete patchless source limit")
    if args.write:
        detector.write_bytes(expected.encode("utf-8"))
    elif expected != source:
        raise ValueError("embedded Prism payload does not reproduce")


if __name__ == "__main__":
    main()
