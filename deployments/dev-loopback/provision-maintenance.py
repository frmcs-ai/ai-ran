#!/usr/bin/env python3
"""Provision deployment-owned private console credentials from explicit YAML paths.

Never prints/rotates existing credentials or changes runtime logging policies.
Run during installation as root with the selected service account's numeric IDs.
"""
import argparse
import os
from pathlib import Path
import secrets
import stat
import yaml


def policies(value):
    if not isinstance(value, dict):
        return
    if "maintenance_credential_file" in value and value.get("enabled"):
        yield value
    for child in value.values():
        yield from policies(child)


def provision(configs, uid, gid):
    if os.geteuid() != 0 or uid <= 0 or gid <= 0:
        raise ValueError("root installer and explicit non-root runtime UID/GID required")
    for config in configs:
        for policy in policies(yaml.safe_load(config.read_text())):
            credential = Path(policy["maintenance_credential_file"])
            history = Path(policy["history_dir"])
            for path in (credential, history):
                if not path.is_absolute() or path.resolve() != path:
                    raise ValueError("maintenance paths must be absolute and symlink-free")
            history.mkdir(mode=0o750, parents=True, exist_ok=True)
            os.chown(history, uid, gid)
            credential.parent.mkdir(mode=0o750, parents=True, exist_ok=True)
            if credential.exists():
                info = credential.lstat()
                if not stat.S_ISREG(info.st_mode) or len(credential.read_text().strip()) < 32:
                    raise ValueError("existing maintenance credential is invalid; refusing replacement")
                if info.st_uid != uid or info.st_gid != gid or info.st_mode & 0o077:
                    raise ValueError("existing maintenance credential ownership/mode must be reconciled explicitly")
            else:
                fd = os.open(credential, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600)
                with os.fdopen(fd, "w") as target:
                    target.write(secrets.token_hex(32) + "\n")
                    target.flush()
                    os.fsync(target.fileno())
                    os.fchown(target.fileno(), uid, gid)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--uid", type=int, required=True)
    parser.add_argument("--gid", type=int, required=True)
    parser.add_argument("configs", nargs="+", type=Path)
    args = parser.parse_args()
    provision(args.configs, args.uid, args.gid)
