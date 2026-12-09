#!/usr/bin/env python3
"""Pin the exact reviewed Linux archive; no trust-on-first-use in the Agent."""
import argparse
import hashlib
import json
from pathlib import Path
import re
import tarfile
from urllib.parse import urlparse

NAME = "ar-imms-otelcol_0.1.0_linux_amd64.tar.gz"
ROOT = Path(__file__).resolve().parents[1]
PIN = ROOT / "internal/runtime/bootstrap/linux_collector_release.json"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("archive", type=Path)
    parser.add_argument("url", help="Immutable HTTPS release asset URL accessible to Agents and CI")
    args = parser.parse_args()
    url = urlparse(args.url)
    if (url.scheme != "https" or not url.hostname or url.username or url.password
            or url.query or url.fragment or not url.path.endswith("/" + NAME)):
        parser.error("Expected an HTTPS release URL ending in /" + NAME)
    archive = args.archive
    if archive.name != NAME or not 0 < archive.stat().st_size <= 256 * 1024 * 1024:
        parser.error("Unexpected archive filename or size")
    checksum = archive.with_name(archive.name + ".sha256").read_text().split()[0].lower()
    if not re.fullmatch(r"[0-9a-f]{64}", checksum):
        parser.error("Invalid build checksum")
    with archive.open("rb") as stream:
        actual = hashlib.file_digest(stream, "sha256").hexdigest()
    if actual != checksum:
        parser.error("Build archive checksum mismatch")
    with tarfile.open(archive, "r:gz") as tar:
        members = tar.getmembers()
        if len(members) != 1 or members[0].name != "ar-imms-otelcol" or not members[0].isfile() or not 0 < members[0].size <= 512 * 1024 * 1024:
            parser.error("Expected a single ar-imms-otelcol binary in the archive")
        binary = tar.extractfile(members[0])
        if binary is None or binary.read(4) != b"\x7fELF":
            parser.error("Expected a Linux ELF binary")
    pin = {"version": "0.1.0", "url": args.url, "archive_sha256": actual,
           "archive_size_bytes": archive.stat().st_size}
    PIN.write_text(json.dumps(pin, indent=2) + "\n", encoding="utf-8")
    print(f"Pinned {actual} in {PIN.relative_to(ROOT)}; review and commit the pin.")


if __name__ == "__main__":
    main()
