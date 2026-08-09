#!/usr/bin/env python3
import hashlib
import io
import json
import tarfile
from datetime import datetime, timezone
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
BINARY = ROOT / "dist" / "ptwatch-linux-arm64"
OUT = ROOT / "dist" / "ptwatch-arm64-v2.0.1.tar"
TAG = "ptwatch:arm64-v2.0.1"

if not BINARY.exists():
    raise SystemExit("missing dist/ptwatch-linux-arm64; run scripts/build-arm64.sh first")

binary = BINARY.read_bytes()
now = datetime.now(timezone.utc)
created = now.isoformat().replace("+00:00", "Z")
mtime = int(now.timestamp())

layer_buf = io.BytesIO()
with tarfile.open(fileobj=layer_buf, mode="w") as tf:
    info = tarfile.TarInfo("ptwatch")
    info.mode = 0o755
    info.size = len(binary)
    info.mtime = mtime
    tf.addfile(info, io.BytesIO(binary))
layer = layer_buf.getvalue()
layer_id = hashlib.sha256(layer).hexdigest()
diff_id = "sha256:" + hashlib.sha256(layer).hexdigest()

config = {
    "created": created,
    "architecture": "arm64",
    "os": "linux",
    "config": {
        "Env": [
            "PTWATCH_DATA=/data",
            "PTWATCH_LISTEN=:8000",
            "PTWATCH_UTC_OFFSET_HOURS=8",
            "PTWATCH_TRUST_PROXY=false"
        ],
        "Entrypoint": ["/ptwatch"],
        "ExposedPorts": {"8000/tcp": {}},
        "Volumes": {"/data": {}},
        "WorkingDir": "/"
    },
    "rootfs": {"type": "layers", "diff_ids": [diff_id]},
    "history": [{"created": created, "created_by": "PTWatch Pro source build v2.0.1"}]
}
config_raw = json.dumps(config, separators=(",", ":")).encode()
config_id = hashlib.sha256(config_raw).hexdigest()
manifest = [{
    "Config": config_id + ".json",
    "RepoTags": [TAG],
    "Layers": [layer_id + "/layer.tar"]
}]
repositories = {"ptwatch": {"arm64-v2.0.1": layer_id}}
layer_meta = {
    "id": layer_id,
    "created": created,
    "container_config": {},
    "config": config["config"],
    "architecture": "arm64",
    "os": "linux"
}

OUT.parent.mkdir(parents=True, exist_ok=True)
with tarfile.open(OUT, "w") as tf:
    def add_bytes(name, data, mode=0o644):
        info = tarfile.TarInfo(name)
        info.mode = mode
        info.size = len(data)
        info.mtime = mtime
        tf.addfile(info, io.BytesIO(data))

    add_bytes("manifest.json", json.dumps(manifest, separators=(",", ":")).encode())
    add_bytes("repositories", json.dumps(repositories, separators=(",", ":")).encode())
    add_bytes(config_id + ".json", config_raw)
    add_bytes(layer_id + "/VERSION", b"1.0")
    add_bytes(layer_id + "/json", json.dumps(layer_meta, separators=(",", ":")).encode())
    add_bytes(layer_id + "/layer.tar", layer)

print(OUT)
