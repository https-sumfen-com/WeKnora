#!/usr/bin/env python3
"""Account/version/recovery matrix, exclusively the owned loopback canary.

Each phase records only its own scratch IDs. No production URL/token/DB input,
daemon/image mutation, broad cleanup, or implicit rollback is accepted.
"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import pwd
import runpy
import socket
import subprocess
import time
import urllib.request

ROOT = Path("/data/weknora-rootless/personal-canary-20261209")
SOURCE = Path("/data/weknora-rootless/personal-install-20261208/scripts/sws")
APP = "weknora-personal-canary-20261209-app"
PG = "weknora-personal-canary-20261209-pg"
MARKET = ROOT / "marketplace/skills/acceptance-bash"
FILE = ROOT / "fault-state.json"
V1 = b"bash reference fixture\n"
V2 = b"account-isolated immutable version two\n"
MISSING = "weknora-canary-no-such-package-5938635c==0.0.1\n"


def docker(*args):
    return subprocess.run(["docker", *args], text=True, capture_output=True, check=True, timeout=60).stdout.strip()


def inspect(cid):
    return json.loads(docker("inspect", cid))[0]


def state():
    return json.loads((ROOT / "acceptance.json").read_text())


def evidence():
    return json.loads(FILE.read_text()) if FILE.exists() else {"format": 1, "completed": [], "retired": []}


def save(data):
    fd = os.open(FILE, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w") as file:
        json.dump(data, file, indent=2)


def guard():
    assert socket.gethostname() == "SN550-10"
    assert pwd.getpwuid(os.geteuid()).pw_name == "weknora-sandbox"
    assert os.environ["DOCKER_HOST"] == "unix:///run/user/1001/weknora-docker.sock"
    control = json.loads((ROOT / "state.json").read_text())
    for name in (APP, PG):
        actual = inspect(name)
        assert actual["Id"] == control["containers"][name]
        assert actual["Config"]["Labels"]["weknora.personal.fixture"] == "app-canary-20261209"
    assert inspect(APP)["Image"] == control["app_image"]
    assert inspect(APP)["HostConfig"]["PortBindings"]["8080/tcp"] == [{"HostIp": "127.0.0.1", "HostPort": "28080"}]
    assert MARKET.resolve() == MARKET and MARKET.is_dir()
    for key in ("a", "b"):
        assert state()["accounts"][key]["email"] == f"personal-{key}-20261209@example.invalid"


H = None


def api(account, method, path, body=None, expected=(200,)):
    return H["api"](method, path, body, state()["accounts"][account]["token"], expected)


def grant(account):
    rows = api(account, "GET", "/marketplace/personal")["data"]
    return next((row for row in rows if row["marketplace_id"] == "acceptance-bash"), None)


def wait_task(account, task_id, wanted, seconds=180):
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        row = api(account, "GET", "/marketplace/personal-skill-tasks/" + task_id)["data"]
        if row["status"] == wanted:
            return row
        if row["status"] in ("ready", "failed", "cancelled"):
            raise RuntimeError(f"unexpected fixture task {row['status']}: {row.get('error_code', '')}")
        time.sleep(1)
    raise RuntimeError("private fixture task deadline exceeded")


def install(account, wanted="ready"):
    result = api(account, "POST", "/marketplace/personal/skill/acceptance-bash", {}, (200, 202))
    assert result.get("task")
    return wait_task(account, result["task"]["id"], wanted, 900)


def file_content(account, version):
    return api(account, "GET", "/marketplace/personal-skill-versions/" + version + "/file?path=references%2Fnote.txt")["data"]["content"].encode()


def session_container(account, key, allow_absent=False):
    owner = state()["accounts"][account]
    sid = owner["sessions"][key]
    digest = hashlib.sha256(("web_user:" + owner["id"]).encode()).hexdigest()
    found = docker("ps", "-aq", "--filter", "label=weknora_session_id=" + sid,
                   "--filter", "label=weknora_platform_owner=" + digest).split()
    if not found and allow_absent:
        # Absence is idempotent only if NO differently-owned container has
        # this session label. Never hide an ownership/filter mismatch.
        assert not docker("ps", "-aq", "--filter", "label=weknora_session_id=" + sid)
        return None
    assert len(found) == 1
    actual = inspect(found[0])
    labels = actual["Config"]["Labels"]
    assert labels["weknora_session_id"] == sid and labels["weknora_platform_owner"] == digest
    assert labels["weknora_personal_runtime"] == "1" and labels["weknora_platform_sandbox"] == "true"
    assert actual["HostConfig"]["NetworkMode"] == "none" and actual["HostConfig"]["ReadonlyRootfs"]
    return actual


def retire_own_fixture(account, key):
    actual = session_container(account, key, allow_absent=True)
    sid = state()["accounts"][account]["sessions"][key]
    messages = api(account, "GET", "/messages/" + sid + "/load?limit=100")["data"]
    assert messages and all(message.get("is_completed") for message in messages)
    data = evidence()
    data["retired"].append({"account": account, "session": sid, "container": actual["Id"] if actual else None,
                            "image": actual["Image"] if actual else None, "already_absent": actual is None})
    save(data)  # Retain exact provenance before removing an ended TEST cache.
    if actual:
        docker("rm", "--force", actual["Id"])
    print("only_completed_owned_fixture_session_cache_released_history_and_blobs_retained", flush=True)


def run_bash(account, body, session="second"):
    H["runtime"](account_name=account, only_bash=True, bash_body=body, bash_session=session)


def versions():
    original = grant("a")
    assert original and file_content("a", original["active_version_id"]) == V1
    published = (MARKET / "references/note.txt").read_bytes()
    assert published in (V1, V2), "unknown source revision: do not overwrite"
    if published == V1:
        (MARKET / "references/note.txt").write_bytes(V2)
    assert file_content("a", original["active_version_id"]) == V1, "market mutation must not change A snapshot"
    existing_b = grant("b")
    b_task = existing_b.get("build_task") if existing_b and existing_b.get("active_version_id") else install("b")
    assert b_task and b_task["status"] == "ready"
    b = grant("b")
    assert b["active_version_id"] != original["active_version_id"]
    assert file_content("b", b["active_version_id"]) == V2
    api("a", "GET", "/marketplace/personal-skill-tasks/" + b_task["id"], expected=(404,))
    api("a", "GET", "/marketplace/personal-skill-versions/" + b["active_version_id"] + "/files", expected=(404,))
    run_bash("b", V2)
    b_runtime = session_container("b", "second")
    # Release only A's already-finished first fixture to keep the SAME global
    # resource budget; no active/other-user container is killed to make room.
    retire_own_fixture("a", "first")
    a_task = install("a")
    a = grant("a")
    assert a["active_version_id"] not in (original["active_version_id"], b["active_version_id"])
    run_bash("a", V1, "second")  # Existing pinned session stays on v1.
    run_bash("a", V2, "upgrade")  # A genuinely new session pins v2.
    assert session_container("b", "second")["Id"] == b_runtime["Id"]
    retire_own_fixture("a", "upgrade")
    data = evidence()
    data.update({"a_v1": original["active_version_id"], "a_v2": a["active_version_id"], "b_v2": b["active_version_id"],
                 "b_container": b_runtime["Id"], "a_upgrade_task": a_task["id"]})
    save(data)
    print("real_account_versions_immutable_market_old_pin_new_session_and_b_peer_passed", flush=True)


def failed():
    assert "versions" in evidence()["completed"]
    assert (MARKET / "references/note.txt").read_bytes() == V2
    requirements = MARKET / "requirements.txt"
    if requirements.exists():
        assert requirements.read_text() == MISSING
    else:
        requirements.write_text(MISSING)
    requirements.chmod(0o644)  # Published fixture is read by the isolated app UID.
    latest = grant("a").get("build_task")
    task = latest if latest and latest["status"] == "failed" else install("a", "failed")
    assert task.get("error_code") and task.get("error_message")
    assert grant("a")["active_version_id"] == evidence()["a_v2"]
    assert task["attempts"] in (1, 2), "never spend another retry merely to replay evidence"
    if task["attempts"] == 1:
        retry = None
        for _ in range(30):
            retry = api("a", "POST", "/marketplace/personal-skill-tasks/" + task["id"] + "/retry", {}, (200, 202, 409))
            if retry.get("success"):
                break
            time.sleep(1)
        assert retry and retry.get("success")
    retried = wait_task("a", task["id"], "failed")
    assert retried["attempts"] == 2 and grant("a")["active_version_id"] == evidence()["a_v2"]
    run_bash("b", V2)
    assert session_container("b", "second")["Id"] == evidence()["b_container"]
    data = evidence()
    data["failed_task"] = task["id"]
    save(data)
    print("failed_upgrade_and_finite_retry_retained_previous_active_and_b_runtime_passed", flush=True)


def scratch_sql(query):
    assert docker("exec", PG, "/usr/lib/postgresql/18/bin/psql", "-h", "/tmp", "-U", "postgres",
                  "-d", "weknora_personal_canary", "-Atc", "SELECT current_database()") == "weknora_personal_canary"
    return docker("exec", PG, "/usr/lib/postgresql/18/bin/psql", "-h", "/tmp", "-U", "postgres",
                  "-d", "weknora_personal_canary", "-v", "ON_ERROR_STOP=1", "-Atc", query)


def wait_clean(task_id):
    import uuid
    assert str(uuid.UUID(task_id)) == task_id
    for _ in range(90):
        containers = docker("ps", "-aq", "--filter", "label=weknora.personal.task=" + task_id)
        leases = scratch_sql("SELECT count(*) FROM personal_skill_build_leases WHERE task_id='" + task_id + "'")
        tokens = scratch_sql("SELECT count(*) FROM personal_skill_build_tasks WHERE id='" + task_id + "' AND lease_token<>''")
        if not containers and leases == "0" and tokens == "0":
            return
        time.sleep(1)
    raise RuntimeError("private task cleanup/lease did not converge")


def waiting_install(phase):
    assert "failed" in evidence()["completed"]
    requirements = MARKET / "requirements.txt"
    if requirements.exists():
        assert requirements.read_text() == MISSING
        requirements.unlink()  # Only the explicitly created missing-dep fixture.
    package = {"name": "acceptance-bash", "version": "1.0.0",
               "scripts": {"postinstall": "node -e \"require('fs').writeFileSync('/workspace/canary-install-wait','" + phase + "');setTimeout(()=>{},180000)\""}}
    target = MARKET / "package.json"
    if target.exists():
        prior = json.loads(target.read_text())
        assert prior.get("name") == "acceptance-bash" and not prior.get("dependencies")
    target.write_text(json.dumps(package))
    target.chmod(0o644)
    result = api("a", "POST", "/marketplace/personal/skill/acceptance-bash", {}, (202,))
    task = result["task"]
    data = evidence()
    assert phase + "_task" not in data, "inspect existing phase before repeating"
    data[phase + "_task"] = task["id"]
    save(data)
    for _ in range(900):
        row = api("a", "GET", "/marketplace/personal-skill-tasks/" + task["id"])["data"]
        assert row["status"] not in ("ready", "failed", "cancelled"), "fixture failed before offline wait"
        ids = docker("ps", "-q", "--filter", "label=weknora.personal.task=" + task["id"],
                     "--filter", "label=weknora.personal.stage=offline").split()
        if ids:
            assert len(ids) == 1
            item = inspect(ids[0])
            assert item["Config"]["Labels"]["weknora.personal.build"] == "true"
            assert item["HostConfig"]["NetworkMode"] == "none" and item["HostConfig"]["ReadonlyRootfs"]
            probe = subprocess.run(["docker", "exec", "--user", "1000", item["Id"], "test", "-f", "/workspace/canary-install-wait"], capture_output=True)
            if probe.returncode == 0:
                assert row["status"] == "building"
                print("real_offline_lifecycle_wait_observed_" + phase, flush=True)
                return task, item
        time.sleep(1)
    raise RuntimeError("offline lifecycle fixture did not start")


def peer_unchanged():
    assert grant("a")["active_version_id"] == evidence()["a_v2"]
    run_bash("b", V2)
    # TTL may legitimately rebuild an old idle cache. Check actual isolation
    # and content rather than requiring an abandoned peer cache to live forever.
    session_container("b", "second")


def cancel():
    task, built = waiting_install("cancel")
    api("b", "POST", "/marketplace/personal-skill-tasks/" + task["id"] + "/cancel", {}, (404,))
    api("a", "POST", "/marketplace/personal-skill-tasks/" + task["id"] + "/cancel", {})
    wait_task("a", task["id"], "cancelled")
    wait_clean(task["id"])
    assert not docker("ps", "-aq", "--filter", "id=" + built["Id"])
    peer_unchanged()
    print("real_offline_install_cancel_cross_owner_denied_exact_cleanup_old_version_and_peer_passed", flush=True)


def restart():
    assert "cancel" in evidence()["completed"]
    task, built = waiting_install("restart")
    app = inspect(APP)
    # Explicit fault injection only for THIS private fixture, not a daemon,
    # production allocation, worker container, shared image or another task.
    docker("kill", "--signal", "KILL", app["Id"])
    assert inspect(built["Id"])["State"]["Running"]
    docker("start", app["Id"])
    for _ in range(60):
        try:
            with urllib.request.urlopen("http://127.0.0.1:28080/health", timeout=2) as response:
                if response.status == 200:
                    break
        except (OSError, TimeoutError):
            pass
        time.sleep(1)
    else:
        raise RuntimeError("private app failed to start")
    row = wait_task("a", task["id"], "failed", 180)
    wait_clean(task["id"])
    row = api("a", "GET", "/marketplace/personal-skill-tasks/" + task["id"])["data"]
    assert row["error_code"] == "build_interrupted"
    assert not docker("ps", "-aq", "--filter", "id=" + built["Id"])
    peer_unchanged()
    print("real_private_app_crash_reaper_fenced_cleanup_released_lease_and_peer_passed", flush=True)


def uninstall():
    assert "restart" in evidence()["completed"]
    record = state()["accounts"]["a"]["downloads"]["acceptance-bash"]
    path = f"/sessions/{record['session_id']}/messages/{record['message_id']}/artifacts/{record['index']}/download"
    api("a", "DELETE", "/marketplace/personal/skill/acceptance-bash")
    assert grant("a") is None
    api("a", "GET", "/marketplace/personal-skill-versions/" + evidence()["a_v2"] + "/files", expected=(404,))
    for key in ("second", "upgrade"):
        rows = api("a", "GET", "/skills?session_id=" + state()["accounts"]["a"]["sessions"][key])["data"]
        assert not any(row["name"] == "acceptance-bash" for row in rows)
    request = urllib.request.Request("http://127.0.0.1:28080/api/v1" + path,
                                     headers={"Authorization": "Bearer " + state()["accounts"]["a"]["token"]})
    with urllib.request.urlopen(request, timeout=30) as response:
        assert response.status == 200 and hashlib.sha256(response.read(1 << 20)).hexdigest() == record["sha256"]
    api("b", "GET", path, expected=(404,))
    run_bash("b", V2)
    print("account_uninstall_revoked_picker_and_version_history_download_and_b_grant_retained", flush=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("phase", choices=("versions", "failed", "cancel", "restart", "uninstall"))
    args = parser.parse_args()
    guard()
    H = runpy.run_path(str(SOURCE / "personal-skill-http-check.py"))
    if args.phase in evidence()["completed"]:
        raise RuntimeError("phase already recorded; inspect evidence instead of replaying mutations")
    {"versions": versions, "failed": failed, "cancel": cancel, "restart": restart, "uninstall": uninstall}[args.phase]()
    record = evidence()
    record["completed"].append(args.phase)
    save(record)
