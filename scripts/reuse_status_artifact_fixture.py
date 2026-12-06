"""Create a regular archive for an offline protected workflow fixture."""

import io
import json
import zipfile


def encoded(document, filename):
    output = io.BytesIO()
    with zipfile.ZipFile(output, "w", compression=zipfile.ZIP_DEFLATED) as archive:
        archive.writestr(filename, (json.dumps(document, sort_keys=True) + "\n").encode())
    return output.getvalue()
