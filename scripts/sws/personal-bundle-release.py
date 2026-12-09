#!/usr/bin/env python3
"""WeKnora-only guarded release. No daemon, shared image or other job writes.

Raw jobs, fixture credentials and DB backups stay in a root-only server folder.
All production registration uses CAS; no automatic old-binary downgrade exists.
"""
import argparse
import copy
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import socket
import subprocess
import sys
import urllib.request

NOMAD = "http://172.16.1.124:4646"
CONSUL = "http://172.16.1.124:8500"
OPS = Path("/home/dev/weknora-sandbox-ops/20261209-personal-bundles")
STORE = Path("/data/weknora/weknora-config/personal-skill-store-20261209")
STORE_CONTAINER = "/app/config/personal-skill-store-20261209"
SANDBOX = "172.16.1.122/weknora/weknora-sandbox@sha256:a731f1645d95a2ea0422352123311d21fc2233277e45c05076009bb38275dd70"
OLD = {
    "weknora-app": "172.16.1.122/weknora/weknora-app@sha256:9df48867accc69981b061da31f6ae82623a8d5cd43153bab91174ca3ef889741",
    "weknora-frontend": "172.16.1.122/weknora/weknora-ui@sha256:602a172c810921c270365a83219998e2e071ed244bcae602dc21cea1696b2fff",
}
BASE_INDEX = {"weknora-app": 418902, "weknora-frontend": 419047}


def api(root, path, body=None):
    request = urllib.request.Request(root + path, headers={"Content-Type": "application/json"},
                                     data=None if body is None else json.dumps(body).encode())
    with urllib.request.urlopen(request, timeout=20) as response:
        return json.load(response)


def run(*args, **kwargs):
    result = subprocess.run(args, text=True, capture_output=True, timeout=60, **kwargs)
    if result.returncode:
        raise RuntimeError("bounded server command failed; inspect private evidence, no release performed")
    return result.stdout.strip()


def task(job):
    assert len(job["TaskGroups"]) == 1
    group = job["TaskGroups"][0]
    assert group["Count"] == 1 and len(group["Tasks"]) == 1
    return group["Tasks"][0]


def current_app():
    rows = api(NOMAD, "/v1/job/weknora-app/allocations")
    active = [row for row in rows if row.get("DesiredStatus") == "run" and row.get("ClientStatus") == "running"]
    assert len(active) == 1
    return "app-" + active[0]["ID"]


def sql(query):
    # Password only expands inside the existing controller container.
    command = 'PGPASSWORD="$DB_PASSWORD" psql -h "$DB_HOST" -p "$DB_PORT" -U "$DB_USER" -d "$DB_NAME" -XqAt -v ON_ERROR_STOP=1'
    return run("docker", "exec", "-i", current_app(), "sh", "-c", command, input=query)


def save(name, value):
    assert OPS.is_dir() and OPS.stat().st_uid == 0 and OPS.stat().st_mode & 0o077 == 0
    fd = os.open(OPS / name, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, "w") as file:
        json.dump(value, file, indent=2)


def private_new_file(path):
    # Path.open has no opener argument. Use the built-in open to preserve
    # exclusive creation and explicit 0600 on all supported Python versions.
    return open(path, "x", opener=lambda p, flags: os.open(p, flags, 0o600))


def self_test():
    path = OPS / ("release-selftest-" + __import__("uuid").uuid4().hex)
    try:
        with private_new_file(path) as file:
            file.write("exclusive-private-fixture\n")
        assert path.stat().st_mode & 0o777 == 0o600
        try:
            private_new_file(path)
        except FileExistsError:
            pass
        else:
            raise AssertionError("exclusive file was overwritten")
    finally:
        path.unlink()  # Exact unique test file only.
    print("release_private_file_creation_and_exclusive_mode_regression_passed")


def drain():
    helper = Path("/home/dev/weknora-sandbox-ops/20261208-rootless/count-active-work.py")
    # This helper was read and reviewed; it only SCANs/counts Redis entries.
    data = json.loads(run("python3", str(helper), current_app()))
    assert data["redis_ping"] and data["live_run_markers"] == data["asynq_active_tasks"] == 0, "active work: wait, never interrupt"
    rows = sql("BEGIN READ ONLY; SET LOCAL statement_timeout='5s'; "
               "SELECT count(*) FROM knowledges WHERE deleted_at IS NULL AND "
               "(parse_status IN ('pending','processing','finalizing') OR summary_status IN ('pending','processing')); COMMIT;")
    assert rows == "0", "knowledge processing not drained: do not clear or rewrite it"
    return data


def preflight():
    jobs = {}
    for name, image in OLD.items():
        job = api(NOMAD, "/v1/job/" + name)
        assert task(job)["Config"]["image"] == image and job["JobModifyIndex"] == BASE_INDEX[name], "concurrent production change; refresh review"
        jobs[name] = job
    checks = api(CONSUL, "/v1/health/state/any")
    for name in (*OLD, "weknora-docreader"):
        own = [row for row in checks if row.get("ServiceName") == name]
        assert own and all(row["Status"] == "passing" for row in own)
    assert sql("BEGIN READ ONLY; SELECT version::text||':'||dirty::text FROM schema_migrations; COMMIT;") == "137:false"
    assert sql("BEGIN READ ONLY; SELECT count(*) FROM (SELECT owner_user_id,name FROM personal_marketplace_installs "
               "WHERE kind='skill' AND name<>'' GROUP BY owner_user_id,name HAVING count(*)>1) d; COMMIT;") == "0"
    cfg = json.loads(sql("BEGIN READ ONLY; SELECT json_build_object('image',config->'docker'->>'image', "
                         "'enabled',config->'platform_default_enabled','mode',config->>'allocation_mode', "
                         "'network',config->'docker'->>'network_mode') FROM tenant_sandbox_configs "
                         "WHERE tenant_id=0 AND id='cd348c6a-a5da-44c2-91d8-f8f845de446b' AND deleted_at IS NULL; COMMIT;"))
    assert cfg == {"image": SANDBOX, "enabled": True, "mode": "session", "network": "none"}
    info = json.loads(run("docker", "inspect", current_app()))[0]
    # The image entrypoint uses gosu: Config.User and `docker exec id` can
    # both say root while the actual Go process is uid 1000. Inspect PID 1.
    runtime_uid = int(run("docker", "exec", current_app(), "awk", "/^Uid:/ {print $2}", "/proc/1/status"))
    assert runtime_uid == 1000, "unverified runtime identity; do not create a wrongly owned private store"
    assert any(m["Source"] == str(STORE.parent) and m["Destination"] == "/app/config" and m["RW"] for m in info["Mounts"])
    assert STORE.parent.resolve() == STORE.parent and not STORE.is_symlink()
    filesystem = run("findmnt", "-T", str(STORE.parent), "-n", "-o", "FSTYPE")
    assert filesystem in ("xfs", "ext4"), "unverified filesystem: validate locking separately"
    assert os.statvfs(STORE.parent).f_bavail * os.statvfs(STORE.parent).f_frsize > 10 << 30
    data = drain()
    print(json.dumps({"preflight": True, "job_indices": BASE_INDEX, "migration": 137, "dirty": False,
                      "services_passing": True, "filesystem": filesystem, "drain": data, "production_changed": False}))
    return jobs


def prepare():
    preflight()
    if not OPS.exists():
        OPS.mkdir(mode=0o700)
    assert OPS.resolve() == OPS and OPS.stat().st_uid == 0 and OPS.stat().st_mode & 0o077 == 0
    if not STORE.exists():
        STORE.mkdir(mode=0o700)
        os.chown(STORE, 1000, 1000)
    assert STORE.resolve() == STORE and STORE.stat().st_uid == 1000 and STORE.stat().st_mode & 0o077 == 0
    probe = STORE / (".release-lock-check-" + __import__("uuid").uuid4().hex)
    fd = os.open(probe, os.O_RDWR | os.O_CREAT | os.O_EXCL, 0o600)
    try:
        fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
        code = "import fcntl,sys; f=open(sys.argv[1],'r+');\ntry: fcntl.flock(f,fcntl.LOCK_EX|fcntl.LOCK_NB)\nexcept BlockingIOError: sys.exit(0)\nelse: sys.exit(1)"
        run(sys.executable, "-c", code, str(probe))
    finally:
        os.close(fd)
        probe.unlink()  # Only the unique file this invocation created.
    save("storage-lock.json", {"private": True, "cross_process_lock": True, "path": str(STORE)})
    print("private_store_and_cross_process_lock_prepared_no_existing_files_modified")


def backup():
    jobs = preflight()
    assert json.loads((OPS / "storage-lock.json").read_text())["cross_process_lock"]
    image = "172.16.1.122/infra/spilo-18-paradedb@sha256:2f800cb4040f2cb040eec544a6dfdbc8537f8ff2e9d314859346db546857c6f7"
    run("docker", "image", "inspect", image)
    info = json.loads(run("docker", "inspect", current_app()))[0]
    env = dict(item.split("=", 1) for item in info["Config"]["Env"])
    assert env["DB_HOST"] == "pg-master.service.consul" and env["DB_NAME"] and env["DB_USER"]
    if not (OPS / "pre-release-jobs.json").exists():
        save("pre-release-jobs.json", jobs)
        save("pre-release-docreader.json", api(NOMAD, "/v1/job/weknora-docreader"))
    else:
        original = json.loads((OPS / "pre-release-jobs.json").read_text())
        assert all(original[name]["JobModifyIndex"] == jobs[name]["JobModifyIndex"] for name in OLD)
    attempt = OPS / ("backup-" + __import__("uuid").uuid4().hex)
    attempt.mkdir(mode=0o700)
    credentials = attempt / "pg18-backup.env"
    fd = os.open(credentials, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    try:
        with os.fdopen(fd, "w") as file:
            file.write("PGCONNECT_TIMEOUT=10\n")
            for pg, app in (("PGHOST", "DB_HOST"), ("PGPORT", "DB_PORT"), ("PGUSER", "DB_USER"),
                            ("PGDATABASE", "DB_NAME"), ("PGPASSWORD", "DB_PASSWORD")):
                value = env[app]
                assert "\n" not in value and "\r" not in value
                file.write(pg + "=" + value + "\n")
        dump = attempt / "database-before-138.dump"
        out = os.open(dump, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
        err = os.open(attempt / "pg18-backup.stderr", os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
        name = "weknora-personal-backup-" + __import__("uuid").uuid4().hex
        common = ["docker", "run", "--rm", "--name", name, "--label", "weknora.personal.fixture=pg18-release-backup-20261209",
                  "--network", "host", "--read-only", "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
                  "--memory", "1g", "--memory-swap", "1g", "--cpus", "0.5", "--pids-limit", "128", "--user", "101:103"]
        assert info["HostConfig"]["Dns"] == ["172.16.1.122"]
        common += ["--dns", "172.16.1.122"]  # Same Consul resolver as the app, not a daemon setting.
        try:
            result = subprocess.run(common + ["--env-file", str(credentials), "--entrypoint", "/usr/lib/postgresql/18/bin/pg_dump", image,
                                              "--format=custom", "--compress=1", "--no-owner", "--lock-wait-timeout=3s"], stdout=out, stderr=err, timeout=1800)
            assert result.returncode == 0, "PG18 backup failed; inspect private stderr, no release"
        finally:
            os.close(out)
            os.close(err)
            remaining = run("docker", "ps", "-aq", "--filter", "name=^/" + name + "$")
            if remaining:
                actual = json.loads(run("docker", "inspect", remaining))[0]
                assert actual["Name"] == "/" + name and actual["Config"]["Labels"]["weknora.personal.fixture"] == "pg18-release-backup-20261209"
                run("docker", "rm", "--force", actual["Id"])
        with dump.open("rb") as file:
            assert file.read(5) == b"PGDMP" and dump.stat().st_size > 1024
        # Parse the actual archive with the same major tool; do NOT restore it
        # into any database. The schema/table listing remains private.
        try:
            with dump.open("rb") as file, private_new_file(attempt / "pg18-archive-list.private") as listing:
                result = subprocess.run(common + ["-i", "--entrypoint", "/usr/lib/postgresql/18/bin/pg_restore", image, "--list"],
                                        stdin=file, stdout=listing, stderr=subprocess.DEVNULL, timeout=60)
                assert result.returncode == 0, "backup archive could not be parsed"
            # Decode ALL data blocks without connecting to a database. TOC
            # listing alone would not detect a truncated compressed payload.
            with dump.open("rb") as file:
                result = subprocess.run(common + ["-i", "--entrypoint", "/usr/lib/postgresql/18/bin/pg_restore", image,
                                                  "--file=/dev/null", "--no-owner", "--no-privileges"],
                                        stdin=file, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=1800)
                assert result.returncode == 0, "backup payload could not be fully decoded"
        finally:
            remaining = run("docker", "ps", "-aq", "--filter", "name=^/" + name + "$")
            if remaining:
                actual = json.loads(run("docker", "inspect", remaining))[0]
                assert actual["Name"] == "/" + name and actual["Config"]["Labels"]["weknora.personal.fixture"] == "pg18-release-backup-20261209"
                run("docker", "rm", "--force", actual["Id"])
        with dump.open("rb") as file:
            checksum = hashlib.sha256()
            for block in iter(lambda: file.read(1 << 20), b""):
                checksum.update(block)
            digest = checksum.hexdigest()
        save("backup-proof.json", {"pg_major": 18, "bytes": dump.stat().st_size, "sha256": digest, "archive_parsed": True,
                                   "archive_payload_decoded": True, "relative_path": str(dump.relative_to(OPS))})
        print(json.dumps({"private_pg18_backup": True, "archive_parsed": True, "archive_payload_decoded": True,
                          "bytes": dump.stat().st_size, "sha256": digest}))
    finally:
        credentials.unlink()  # Only the temporary root-only credential file.


def verify_existing(attempt_name):
    # Recovery is for a completed pg_dump whose following Python validation
    # failed. Both TOC and ALL data must still decode before any proof exists.
    preflight()
    assert re.fullmatch(r"backup-[a-f0-9]{32}", attempt_name or "")
    attempt = OPS / attempt_name
    assert attempt.resolve() == attempt and attempt.stat().st_uid == 0 and attempt.stat().st_mode & 0o077 == 0
    dump = attempt / "database-before-138.dump"
    assert not dump.is_symlink() and dump.stat().st_uid == 0 and dump.stat().st_mode & 0o077 == 0 and dump.stat().st_size > 1024
    assert not list(attempt.glob("*.env")), "temporary credentials must already be gone"
    image = "172.16.1.122/infra/spilo-18-paradedb@sha256:2f800cb4040f2cb040eec544a6dfdbc8537f8ff2e9d314859346db546857c6f7"
    name = "weknora-personal-backup-verify-" + __import__("uuid").uuid4().hex
    args = ["docker", "run", "--rm", "-i", "--name", name, "--label", "weknora.personal.fixture=pg18-release-backup-20261209",
            "--network", "none", "--read-only", "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
            "--memory", "1g", "--memory-swap", "1g", "--cpus", "0.5", "--pids-limit", "128", "--user", "101:103",
            "--entrypoint", "/usr/lib/postgresql/18/bin/pg_restore", image]
    try:
        with dump.open("rb") as file, private_new_file(attempt / "pg18-archive-list-recovered.private") as listing:
            result = subprocess.run(args + ["--list"], stdin=file, stdout=listing, stderr=subprocess.DEVNULL, timeout=60)
            assert result.returncode == 0, "archive TOC failed"
        with dump.open("rb") as file:
            result = subprocess.run(args + ["--file=/dev/null", "--no-owner", "--no-privileges"], stdin=file,
                                    stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=1800)
            assert result.returncode == 0, "full archive payload failed; not a valid backup"
    finally:
        remaining = run("docker", "ps", "-aq", "--filter", "name=^/" + name + "$")
        if remaining:
            actual = json.loads(run("docker", "inspect", remaining))[0]
            assert actual["Name"] == "/" + name and actual["Config"]["Labels"]["weknora.personal.fixture"] == "pg18-release-backup-20261209"
            run("docker", "rm", "--force", actual["Id"])
    checksum = hashlib.sha256()
    with dump.open("rb") as file:
        for block in iter(lambda: file.read(1 << 20), b""):
            checksum.update(block)
    proof = {"pg_major": 18, "bytes": dump.stat().st_size, "sha256": checksum.hexdigest(), "archive_parsed": True,
             "archive_payload_decoded": True, "relative_path": str(dump.relative_to(OPS)), "validation_recovered": True}
    save("backup-proof.json", proof)
    print(json.dumps({"private_pg18_backup_verified": True, "archive_payload_decoded": True,
                      "bytes": proof["bytes"], "sha256": proof["sha256"]}))


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("action", choices=("preflight", "prepare", "backup", "verify-existing", "self-test"))
    parser.add_argument("--attempt")
    args = parser.parse_args()
    assert socket.gethostname() == "SR850" and os.geteuid() == 0
    {"preflight": preflight, "prepare": prepare, "backup": backup, "self-test": self_test,
     "verify-existing": lambda: verify_existing(args.attempt)}[args.action]()
