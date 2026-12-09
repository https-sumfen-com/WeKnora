#!/usr/bin/env python3
"""Initial operator publication on SR850; dry-run unless --publish is supplied.

Uses the running app's existing database environment inside its container.
Never exports passwords, reads browser tokens, or changes account privileges.
Later generations should use the system-administrator API.
"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import socket
import subprocess
import urllib.request

import yaml

OPS = Path("/home/dev/weknora-sandbox-ops/20261208-rootless")
APP = "app-d4a3e204-3211-88ce-5ce1-9468a63fb41f"
HEAD = "cd348c6a-a5da-44c2-91d8-f8f845de446b"
IMAGE = "172.16.1.122/weknora/weknora-sandbox@sha256:10d0e8b078986397092354e1ef9522bc6820b20060c350aa3e2efb0d22512991"
SKILLS = {
    "crop-calendar-planner": "082f565d3d69a11368ad07d833447d1f4decc9dd74ba3c48bb78bdaa99ebc6fc",
    "farming-cost-profit-analyzer": "8b1be718dc1deab9a73e732602ad35cb3bb39c12a93c8936a66f42924c1b20b0",
}


def private_save(name, value):
    path = OPS / name
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, "w", encoding="utf-8") as file:
        json.dump(value, file, ensure_ascii=False)


def sql(query):
    # Password expansion happens only inside the existing app container.
    command = 'PGPASSWORD="$DB_PASSWORD" psql -h "$DB_HOST" -p "$DB_PORT" -U "$DB_USER" -d "$DB_NAME" -qAt -v ON_ERROR_STOP=1'
    result = subprocess.run(["docker", "exec", "-i", APP, "sh", "-c", command],
                            input=query, capture_output=True, text=True, timeout=20)
    if result.returncode:
        raise RuntimeError("Database operation failed; transaction was not committed")
    return result.stdout.strip()


def quote(value):
    return "'" + value.replace("'", "''") + "'"


def read_head():
    value = sql("BEGIN READ ONLY; SELECT row_to_json(t) FROM tenant_sandbox_configs t WHERE id=" + quote(HEAD) + "; ROLLBACK;")
    return json.loads(value) if value else None


def desired_config():
    skills = []
    for name, expected in SKILLS.items():
        text = (Path("/data/weknora/marketplace/skills") / name / "SKILL.md").read_text().replace("\r\n", "\n")
        assert hashlib.sha256(text.encode()).hexdigest() == expected, "Skill differs from tested release"
        parts = text.split("---", 2)
        assert len(parts) == 3 and not parts[0].strip()
        metadata = yaml.safe_load(parts[1])
        assert metadata["name"] == name and metadata["description"]
        skills.append({"name": name, "description": metadata["description"], "instructions": parts[2].strip()})
    return {
        "sandbox_type": "docker", "platform_default_enabled": True,
        "allow_private_endpoints": True, "allocation_mode": "session",
        "default_timeout_sec": 120, "terminal_idle_disconnect_sec": 900,
        "platform_skills": skills,
        "docker": {
            "image": IMAGE, "host": "tcp://172.16.1.132:2376",
            "tls_cert_path": "/run/weknora-platform-sandbox/platform-sandbox-tls-20261208",
            "cpu_limit": 2, "memory_limit_mb": 2048, "pids_limit": 512,
            "network_mode": "none", "idle_ttl_seconds": 900, "http_timeout_sec": 60,
        },
    }


def main():
    assert socket.gethostname() == "SR850" and os.geteuid() == 0 and OPS.is_dir()
    parser = argparse.ArgumentParser()
    parser.add_argument("--publish", action="store_true")
    args = parser.parse_args()
    with urllib.request.urlopen("http://172.16.1.122:18081/health", timeout=5) as response:
        assert response.status == 200
    before = read_head()
    assert before is None, "Head already exists; refusing to overwrite a later publication"
    cfg = desired_config()
    print(json.dumps({"ready": True, "skills": list(SKILLS), "allocation": "session",
                      "network": "none", "per_container": "2 CPU / 2048 MiB / 512 PIDs",
                      "will_publish": args.publish}))
    if not args.publish:
        return
    private_save("platform-default.pre-publication.json", before)
    private_save("platform-default.initial-config.json", cfg)
    query = (
        "BEGIN; SET LOCAL lock_timeout='3s'; SET LOCAL statement_timeout='10s'; "
        "SELECT pg_advisory_xact_lock(733802608); "
        "INSERT INTO tenant_sandbox_configs(id,tenant_id,name,description,sandbox_type,config,created_at,updated_at) VALUES("
        + quote(HEAD) + ",0,'__platform_default_sandbox__','平台默认沙箱发布指针','docker',"
        + quote(json.dumps(cfg, ensure_ascii=False)) + "::jsonb,NOW(),NOW()) RETURNING id; COMMIT;"
    )
    result = sql(query)
    assert HEAD in result.splitlines(), "Publication did not return the expected row"
    after = read_head()
    assert after["tenant_id"] == 0 and after["config"] == cfg and after["deleted_at"] is None
    print(json.dumps({"published": True, "head": HEAD, "skill_count": 2, "changed_account_permissions": False}))


if __name__ == "__main__":
    main()
