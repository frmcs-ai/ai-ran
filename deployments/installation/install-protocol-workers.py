#!/usr/bin/env python3
"""Install explicit capture-only sidecars; no NF privileges or startup changes.

Run as root after staging and reviewing the capture policies. This is a host
installation step, not an application build. Existing artifact files are retained.
"""
import argparse
import grp
import json
import os
from pathlib import Path
import pwd
import re
import subprocess
import yaml


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("manifest", "binary", "unit-template", "install-binary", "policy-dir", "user", "group"):
        parser.add_argument("--" + name, required=True)
    args = parser.parse_args()
    if os.geteuid() != 0:
        raise ValueError("root installation required; worker itself is non-root")
    account, group = pwd.getpwnam(args.user), grp.getgrnam(args.group)
    if account.pw_uid == 0:
        raise ValueError("worker must not run as root")
    for name in ("binary", "unit_template", "install_binary", "policy_dir", "manifest"):
        value = getattr(args, name)
        if not re.fullmatch(r"/[A-Za-z0-9_./-]+", value) or str(Path(value).resolve()) != value:
            raise ValueError("installation paths must be explicit, canonical, and whitespace-free")
    manifest = json.loads(Path(args.manifest).read_text())
    template = Path(args.unit_template).read_text()
    target = Path(args.install_binary)
    target.parent.mkdir(parents=True, exist_ok=True, mode=0o755)
    staged_binary = target.with_name(target.name + ".installing")
    subprocess.run(["install", "-o", "root", "-g", "root", "-m", "0755", args.binary, str(staged_binary)], check=True)
    staged_binary.replace(target)
    policy_dir = Path(args.policy_dir)
    policy_dir.mkdir(parents=True, exist_ok=True, mode=0o755)
    for worker in manifest["workers"]:
        role = worker["role"]
        if role not in ("ocu-cp", "ocu-up", "odu", "ric"):
            raise ValueError("unsupported capture owner")
        policy = yaml.safe_load(Path(worker["policy"]).read_text())
        expected_socket = f"/run/gnb-capture-{role}/control.sock"
        if policy["capture_worker_socket"] != expected_socket:
            raise ValueError("socket must match this worker's RuntimeDirectory")
        artifact = Path(policy["artifact_root"])
        if not artifact.is_absolute() or artifact.resolve() != artifact or artifact == Path("/"):
            raise ValueError("artifact root must be an explicit non-symlink directory")
        artifact.mkdir(parents=True, exist_ok=True, mode=0o750)
        os.chown(artifact, account.pw_uid, group.gr_gid)
        artifact.chmod(0o2750)
        policy_path = policy_dir / f"{role}.yaml"
        subprocess.run(["install", "-o", "root", "-g", args.group, "-m", "0640", worker["policy"], str(policy_path)], check=True)
        # Parse the explicit stop duration (deployment policies use seconds).
        timeout = policy["stop_timeout"]
        if not re.fullmatch(r"[1-9][0-9]*s", timeout):
            raise ValueError("worker installation requires stop_timeout in integral seconds")
        values = {"ROLE": role, "USER": args.user, "GROUP": args.group,
                  "BINARY": str(target), "POLICY": str(policy_path),
                  "ARTIFACT_ROOT": str(artifact), "STOP_TIMEOUT": str(3 * int(timeout[:-1])) + "s"}
        rendered = template
        for name, value in values.items():
            if not re.fullmatch(r"[A-Za-z0-9_./-]+", value):
                raise ValueError("invalid unit parameter")
            rendered = rendered.replace("@" + name + "@", value)
        if re.search(r"@[A-Z_]+@", rendered):
            raise ValueError("unresolved unit parameter")
        unit = Path("/etc/systemd/system") / f"mmt-gnb-capture-{role}.service"
        unit.write_text(rendered)
        unit.chmod(0o644)
    subprocess.run(["systemctl", "daemon-reload"], check=True)
    print("Capture workers installed; not started. NF security settings unchanged.")


if __name__ == "__main__":
    main()
