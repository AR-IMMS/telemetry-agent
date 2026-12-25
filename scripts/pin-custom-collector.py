#!/usr/bin/env python3
"""Pin the exact reviewed custom Collector archive; no trust-on-first-use in the Agent."""
import argparse
import hashlib
import json
from pathlib import Path
import re
import tarfile
from urllib.parse import urlparse

ROOT = Path(__file__).resolve().parents[1]
BUILDER_CONFIG = ROOT / "packaging/collector/builder-config.yaml"


def read_builder_version() -> str:
    content = BUILDER_CONFIG.read_text(encoding="utf-8")
    match = re.search(r"(?m)^\s*version:\s*([0-9]+\.[0-9]+\.[0-9]+)\s*$", content)
    if not match:
        raise ValueError(f"Unable to parse dist.version from {BUILDER_CONFIG}")
    return match.group(1)


def build_targets(version: str) -> dict:
    return {
        "linux": {
            "archive": f"ar-imms-otelcol_{version}_linux_amd64.tar.gz",
            "binary": "ar-imms-otelcol",
            "magic": b"\x7fELF",
            "magic_label": "Linux ELF",
            "pin": ROOT / "internal/runtime/provisioning/linux_collector_release.json",
        },
        "windows": {
            "archive": f"ar-imms-otelcol_{version}_windows_amd64.tar.gz",
            "binary": "ar-imms-otelcol.exe",
            "magic": b"MZ",
            "magic_label": "Windows PE",
            "pin": ROOT / "internal/runtime/provisioning/windows_collector_release.json",
        },
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("archive", type=Path)
    parser.add_argument("url", help="Immutable HTTPS release asset URL accessible to Agents and CI")
    parser.add_argument("--os", choices=["linux", "windows"], default="linux", help="Target OS release pin to update")
    parser.add_argument("--version", default=None, help="Collector release version (defaults to dist.version in builder-config.yaml)")
    args = parser.parse_args()

    version = args.version or read_builder_version()
    if not re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+", version):
        parser.error(f"Invalid version {version!r}; expected X.Y.Z")
    target = build_targets(version)[args.os]
    expected_archive = target["archive"]
    expected_binary = target["binary"]
    expected_magic = target["magic"]
    pin_path = target["pin"]

    url = urlparse(args.url)
    if (url.scheme != "https" or not url.hostname or url.username or url.password
            or url.query or url.fragment or not url.path.endswith("/" + expected_archive)):
        parser.error("Expected an HTTPS release URL ending in /" + expected_archive)
    archive = args.archive
    if archive.name != expected_archive or not 0 < archive.stat().st_size <= 256 * 1024 * 1024:
        parser.error("Unexpected archive filename or size")
    checksum = archive.with_name(archive.name + ".sha256").read_text().split()[0].lower()
    if not re.fullmatch(r"[0-9a-f]{64}", checksum):
        parser.error("Invalid build checksum")
    digest = hashlib.sha256()
    with archive.open("rb") as stream:
        for chunk in iter(lambda: stream.read(1024 * 1024), b""):
            digest.update(chunk)
    actual = digest.hexdigest()
    if actual != checksum:
        parser.error("Build archive checksum mismatch")
    with tarfile.open(archive, "r:gz") as tar:
        members = tar.getmembers()
        if len(members) != 1 or members[0].name != expected_binary or not members[0].isfile() or not 0 < members[0].size <= 512 * 1024 * 1024:
            parser.error(f"Expected a single {expected_binary} binary in the archive")
        binary = tar.extractfile(members[0])
        if binary is None or binary.read(len(expected_magic)) != expected_magic:
            parser.error(f"Expected a {target['magic_label']} binary")
    pin = {"version": version, "url": args.url, "archive_sha256": actual,
           "archive_size_bytes": archive.stat().st_size}
    pin_path.write_text(json.dumps(pin, indent=2) + "\n", encoding="utf-8")
    print(f"Pinned {actual} in {pin_path.relative_to(ROOT)}; review and commit the pin.")


if __name__ == "__main__":
    main()
