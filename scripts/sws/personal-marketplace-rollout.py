#!/usr/bin/env python3
"""Personal-install release: isolated canary, CAS plans and scoped registration.

Raw jobs contain secrets and are saved only to the private server ops folder.
There is deliberately no old-binary rollback: it does not enforce MCP ownership.
"""
import argparse
import copy
import json
import os
from pathlib import Path
import secrets
import socket
import subprocess
import urllib.error
import urllib.request

NOMAD = "http://172.16.1.124:4646"
OPS = Path("/home/dev/weknora-sandbox-ops/20261208-rootless")
CANARY = "weknora-app-personal-canary"
OLD = {
    "weknora-app": "172.16.1.122/weknora/weknora-app@sha256:86674544d041dbed01c6e53fdd575d02b51e5d944312f45100d025354ced6aed",
    "weknora-frontend": "172.16.1.122/weknora/weknora-ui@sha256:57445088fdcb9443594f85aa29e2ce3b64b626836837b59defe39d2fe122be15",
}
HEAD = "cd348c6a-a5da-44c2-91d8-f8f845de446b"


def api(path, body=None, method=None):
    req = urllib.request.Request(NOMAD + path, data=None if body is None else json.dumps(body).encode(),
                                 headers={"Content-Type": "application/json"}, method=method)
    with urllib.request.urlopen(req, timeout=15) as response:
        return json.load(response)


def private_save(name, value):
    fd = os.open(OPS / name, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, "w", encoding="utf-8") as file:
        json.dump(value, file)


def task(job):
    assert len(job["TaskGroups"]) == 1
    group = job["TaskGroups"][0]
    assert group["Count"] == 1 and len(group["Tasks"]) == 1
    return group, group["Tasks"][0]


def sql(query):
    # Credentials expand only inside the existing app container.
    cmd = 'PGPASSWORD="$DB_PASSWORD" psql -h "$DB_HOST" -p "$DB_PORT" -U "$DB_USER" -d "$DB_NAME" -qAt -v ON_ERROR_STOP=1'
    r = subprocess.run(["docker", "exec", "-i", current_app(), "sh", "-c", cmd], input=query,
                       text=True, capture_output=True, timeout=25)
    if r.returncode:
        raise RuntimeError("PostgreSQL preflight failed; no rollout performed")
    return r.stdout.strip()


def current_app():
    rows = api("/v1/job/weknora-app/allocations")
    live = [a for a in rows if a.get("DesiredStatus") == "run" and a.get("ClientStatus") == "running"]
    assert len(live) == 1 and live[0]["TaskStates"]["app"]["State"] == "running"
    return "app-" + live[0]["ID"]


def pg_preflight():
    ddl = (OPS / "personal-release-inputs/migrations/versioned/000137_personal_marketplace.up.sql").read_text()
    # No public search path: even ALTER TABLE can only resolve the fixture.
    query = ("BEGIN; SET LOCAL lock_timeout='3s'; SET LOCAL statement_timeout='15s'; "
             "CREATE SCHEMA weknora_personal_preflight_20261208; "
             "SET LOCAL search_path=weknora_personal_preflight_20261208; "
             "CREATE TABLE mcp_services(id VARCHAR(36) PRIMARY KEY); " + ddl +
             "SELECT CASE WHEN EXISTS(SELECT 1 FROM information_schema.columns "
             "WHERE table_schema='weknora_personal_preflight_20261208' AND table_name='mcp_services' "
             "AND column_name='owner_user_id') THEN 'pg137_ok' ELSE 'failed' END; ROLLBACK;")
    assert "pg137_ok" in sql(query).splitlines()
    assert sql("BEGIN READ ONLY; SELECT to_regnamespace('weknora_personal_preflight_20261208') IS NULL; ROLLBACK;") == "t"
    print(json.dumps({"postgres_137_preflight": True, "rolled_back_fixture": True, "business_rows_changed": False}))


def drain_check():
    r = subprocess.run(["python3", str(OPS / "count-active-work.py"), current_app()],
                       capture_output=True, text=True, timeout=20, check=True)
    state = json.loads(r.stdout)
    assert state["redis_ping"] and state["live_run_markers"] == 0 and state["asynq_active_tasks"] == 0, "Active work: wait, do not interrupt"


def canary(before, image):
    job = copy.deepcopy(before)
    group, app = task(job)
    for field in ["CreateIndex", "ModifyIndex", "JobModifyIndex", "SubmitTime", "Version", "Status", "StatusDescription", "Stable"]:
        job.pop(field, None)
    job.update({"ID": CANARY, "Name": CANARY, "Stop": False})
    live = [a for a in api("/v1/job/weknora-app/allocations") if a.get("DesiredStatus") == "run" and a.get("ClientStatus") == "running"]
    assert len(live) == 1
    job["Constraints"] = (job.get("Constraints") or []) + [{"LTarget": "${node.unique.id}", "Operand": "=", "RTarget": live[0]["NodeID"]}]
    app["Config"]["image"] = image
    for field in ["volumes", "mounts", "env_file", "env_files"]:
        app["Config"].pop(field, None)
    app["Templates"] = []
    app["Vault"] = None
    # Do not copy production DB/Redis/storage/provider credentials or workers.
    app["Env"] = {
        "DB_DRIVER": "sqlite", "DB_PATH": "/tmp/personal-canary.db", "RETRIEVE_DRIVER": "sqlite",
        "STORAGE_TYPE": "local", "REDIS_ADDR": "", "STREAM_MANAGER_TYPE": "memory",
        "SERVER_PORT": "18081", "GIN_MODE": "release", "DISABLE_REGISTRATION": "true",
        "AUTO_RECOVER_DIRTY": "false", "JWT_SECRET": secrets.token_hex(32),
        "SYSTEM_AES_KEY": secrets.token_hex(16),
    }
    app["VolumeMounts"] = [dict(m, ReadOnly=True) for m in app.get("VolumeMounts", []) if m["Destination"] == "/app/marketplace"]
    for network in group["Networks"]:
        for port in network.get("ReservedPorts", []):
            if port["Label"] == "http":
                port["Value"] = 18081
                if "To" in port:
                    port["To"] = 18081
    for service in (app.get("Services") or []) + (group.get("Services") or []):
        service["Name"] = CANARY
        service["Tags"], service["CanaryTags"] = ["internal", "personal-install-canary"], []
    for update in [job.get("Update"), group.get("Update")]:
        if update:
            update["AutoRevert"] = False
    return job


def publish_runtime(image, publish):
    assert image and image.startswith("172.16.1.122/weknora/weknora-sandbox@sha256:") and len(image.rsplit(":", 1)[1]) == 64
    quote = lambda value: "'" + value.replace("'", "''") + "'"
    before = json.loads(sql("BEGIN READ ONLY; SELECT row_to_json(t) FROM tenant_sandbox_configs t WHERE id=" + quote(HEAD) + " AND tenant_id=0 AND deleted_at IS NULL; ROLLBACK;"))
    cfg = copy.deepcopy(before["config"])
    assert cfg["platform_default_enabled"] and cfg["allocation_mode"] == "session"
    assert cfg["docker"]["network_mode"] == "none" and not cfg.get("env_vars") and not cfg.get("volume_mount")
    assert cfg["docker"]["image"] == "172.16.1.122/weknora/weknora-sandbox@sha256:10d0e8b078986397092354e1ef9522bc6820b20060c350aa3e2efb0d22512991", "Runtime publication changed; do not overwrite"
    cfg.pop("platform_skills", None)
    cfg["docker"]["image"] = image
    print(json.dumps({"runtime_ready": True, "auto_installed_skills": 0, "will_publish": publish}))
    if not publish:
        return
    assert task(api("/v1/job/weknora-app"))[1]["Config"]["image"] != OLD["weknora-app"], "Upgrade ownership checks first"
    private_save("platform-default.pre-personal-runtime.json", before)
    result = sql("BEGIN; SET LOCAL lock_timeout='3s'; SET LOCAL statement_timeout='10s'; UPDATE tenant_sandbox_configs SET config=" +
                 quote(json.dumps(cfg)) + "::jsonb, updated_at=NOW() WHERE id=" + quote(HEAD) + " AND tenant_id=0 AND config=" +
                 quote(json.dumps(before["config"])) + "::jsonb RETURNING id; COMMIT;")
    assert result == HEAD, "Concurrent publication; nothing was overwritten"
    print(json.dumps({"published_runtime": True, "existing_session_configs_changed": False}))


def main():
    assert socket.gethostname() == "SR850" and os.geteuid() == 0 and OPS.is_dir()
    p = argparse.ArgumentParser()
    p.add_argument("action", choices=["inspect", "pg-preflight", "runtime-plan", "runtime-publish", "canary-plan", "canary-run", "canary-stop", "app-plan", "app-run", "ui-plan", "ui-run"])
    p.add_argument("--image")
    args = p.parse_args()
    if args.action.startswith("runtime-"):
        publish_runtime(args.image, args.action == "runtime-publish")
        return
    if args.action == "pg-preflight":
        pg_preflight()
        return
    if args.action == "inspect":
        for name in OLD:
            job = api("/v1/job/" + name)
            print(json.dumps({"job": name, "image": task(job)[1]["Config"]["image"], "index": job["JobModifyIndex"]}))
        return
    if args.action == "canary-stop":
        desired = json.loads((OPS / (CANARY + ".personal-desired.json")).read_text())
        assert task(api("/v1/job/" + CANARY))[1]["Config"]["image"] == task(desired)[1]["Config"]["image"]
        api("/v1/job/" + CANARY + "?purge=false", method="DELETE")
        print(json.dumps({"stopped": CANARY, "purged": False}))
        return
    is_canary = args.action.startswith("canary")
    name = "weknora-frontend" if args.action.startswith("ui") else "weknora-app"
    repo = "weknora-ui" if name == "weknora-frontend" else "weknora-app"
    assert args.image and args.image.startswith("172.16.1.122/weknora/" + repo + "@sha256:") and len(args.image.rsplit(":", 1)[1]) == 64
    before = api("/v1/job/" + name)
    assert task(before)[1]["Config"]["image"] == OLD[name], "Live release changed; refusing overwrite"
    if is_canary:
        try:
            api("/v1/job/" + CANARY)
        except urllib.error.HTTPError as error:
            assert error.code == 404
        else:
            raise RuntimeError("Canary already exists; refusing overwrite")
        job = canary(before, args.image)
    else:
        job = copy.deepcopy(before)
        group, app = task(job)
        app["Config"]["image"] = args.image
        if name == "weknora-app":
            app.setdefault("Env", {})["AUTO_RECOVER_DIRTY"] = "false"
            for update in [job.get("Update"), group.get("Update")]:
                if update:
                    update["AutoRevert"] = False
    plan = api("/v1/job/" + job["ID"] + "/plan", {"Job": job, "Diff": True})
    assert not plan.get("FailedTGAllocs"), "Placement failure; do not touch the live job"
    print(json.dumps({"job": job["ID"], "planned": True, "isolated_canary": is_canary,
                      "updates": (plan.get("Annotations") or {}).get("DesiredTGUpdates")}))
    if not args.action.endswith("-run"):
        return
    if not is_canary:
        drain_check()
        if name == "weknora-app":
            with urllib.request.urlopen("http://172.16.1.122:18081/health", timeout=5) as response:
                assert response.status == 200, "Isolated canary must be healthy first"
        else:
            assert task(api("/v1/job/weknora-app"))[1]["Config"]["image"] != OLD["weknora-app"]
    private_save(job["ID"] + ".pre-personal.json", before)
    private_save(job["ID"] + ".personal-desired.json", job)
    result = api("/v1/jobs", {"Job": job, "EnforceIndex": True, "JobModifyIndex": 0 if is_canary else before["JobModifyIndex"]})
    print(json.dumps({"registered": job["ID"], "evaluation": result.get("EvalID")}))


if __name__ == "__main__":
    main()
