#!/usr/bin/env python3
"""Check or regenerate the fixed Prism WASM payload from the pinned npm archive."""
import argparse
import base64
import hashlib
from pathlib import Path
import tarfile
import textwrap

ARCHIVE_SHA512 = "E9tbneFW3uLCYX7unyctcMOtRniAtAJdQdVVUf71jvZmYTTdF9dge7DBWo8o3P8r5mgy72fZfz6HbVkoAQbe5g=="
WASM_SHA256 = "91bca0368f95850975819921a8f1a74c7ec4891545e1e3061b25055d2fd30fd5"
WASM_BYTES = 490430
BEGIN = "// BEGIN GENERATED PRISM WASM PAYLOAD"
END = "// END GENERATED PRISM WASM PAYLOAD"


def verified_wasm(archive: Path) -> bytes:
    if archive.stat().st_size > 1024 * 1024:
        raise ValueError("Prism npm archive exceeds size bound")
    raw = archive.read_bytes()
    if base64.b64encode(hashlib.sha512(raw).digest()).decode() != ARCHIVE_SHA512:
        raise ValueError("Prism npm archive identity mismatch")
    with tarfile.open(archive, mode="r:gz") as tar:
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
    rows = textwrap.wrap(base64.b64encode(wasm).decode(), 240)
    return (
        BEGIN + " (base64; deterministic; do not hand-edit).\n"
        "function rubyPrismPayload() {\n  return [\n"
        + "".join(f"    '{row}',\n" for row in rows)
        + "  ].join('');\n}\n" + END
    )


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("archive", type=Path)
    parser.add_argument("--write", action="store_true", help="regenerate the exact payload")
    args = parser.parse_args()
    detector = Path(__file__).with_name("inline_suppression_tracker.js")
    source = detector.read_text(encoding="utf-8")
    if source.count(BEGIN) != 1 or source.count(END) != 1:
        raise ValueError("expected exactly one generated payload region")
    start = source.index(BEGIN)
    finish = source.index(END, start) + len(END)
    expected = source[:start] + render_payload(verified_wasm(args.archive)) + source[finish:]
    if len(expected.encode()) > 1024 * 1024:
        raise ValueError("detector exceeds authenticated loader source limit")
    if args.write:
        detector.write_text(expected, encoding="utf-8", newline="\n")
    elif expected != source:
        raise ValueError("embedded Prism payload does not reproduce")


if __name__ == "__main__":
    main()
