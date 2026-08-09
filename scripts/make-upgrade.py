#!/usr/bin/env python3
import argparse
import hashlib
import json
import os
import struct
import zipfile


MACHINES = {"amd64": 62, "arm64": 183}


def main() -> None:
    parser = argparse.ArgumentParser(description="Build a PTWatch Pro .ptup package")
    parser.add_argument("--binary", required=True)
    parser.add_argument("--version", required=True)
    parser.add_argument("--os", default="linux")
    parser.add_argument("--arch", required=True, choices=sorted(MACHINES))
    parser.add_argument("--output", required=True)
    args = parser.parse_args()

    with open(args.binary, "rb") as source:
        binary = source.read()
    if len(binary) < 20 or binary[:4] != b"\x7fELF":
        raise SystemExit("input binary is not an ELF executable")
    byte_order = "<" if binary[5] == 1 else ">"
    machine = struct.unpack(byte_order + "H", binary[18:20])[0]
    if machine != MACHINES[args.arch]:
        raise SystemExit(f"ELF machine {machine} does not match {args.arch}")

    manifest = {
        "format": 1,
        "product": "ptwatch-pro",
        "version": args.version,
        "os": args.os,
        "arch": args.arch,
        "sha256": hashlib.sha256(binary).hexdigest(),
    }
    os.makedirs(os.path.dirname(os.path.abspath(args.output)), exist_ok=True)
    timestamp = (2026, 1, 1, 0, 0, 0)
    with zipfile.ZipFile(args.output, "w", compression=zipfile.ZIP_DEFLATED, compresslevel=9) as archive:
        manifest_info = zipfile.ZipInfo("manifest.json", timestamp)
        manifest_info.compress_type = zipfile.ZIP_DEFLATED
        manifest_info.external_attr = 0o600 << 16
        archive.writestr(manifest_info, json.dumps(manifest, ensure_ascii=False, sort_keys=True, separators=(",", ":")) + "\n")
        binary_info = zipfile.ZipInfo("ptwatch", timestamp)
        binary_info.compress_type = zipfile.ZIP_DEFLATED
        binary_info.external_attr = 0o700 << 16
        archive.writestr(binary_info, binary)


if __name__ == "__main__":
    main()
