#!/usr/bin/env python3
"""CAS-only WeKnora app/UI rollout; no Stop/Purge or old-binary rollback."""
import argparse
import copy
import hashlib
import json
import os
from pathlib import Path
import runpy
import socket
import time
import urllib.error
import urllib.request
import uuid

HELPER = Path("/home/dev/weknora-sandbox-ops/20261208-rootless/personal-bundle-release-v6.py")
HELPER_SHA = "48916dc444c399222c5930c91c34e016323d34affe46fed46d07c23eafc1acde"
OPS = Path("/home/dev/weknora-sandbox-ops/20261209-personal-bundles")
NEW = {
    "weknora-app": "172.16.1.122/weknora/weknora-app@sha256:e3dcf16561821bc840df92f8f5cefbd4261e52d6f6c90a65d9ff388727e9a7b7",
    "weknora-frontend": "172.16.1.122/weknora/weknora-ui@sha256:e67e731facac27e3af7da3d069622e55ba659d00af44d55b6fa435c07648a5e4",
}
H = None


def read_private(name):
    path = OPS / name
    assert path.resolve() == path and path.stat().st_uid == 0 and path.stat().st_mode & 0o077 == 0
    return json.loads(path.read_text())


def gate():
    proof = read_private("backup-proof.json")
    assert proof["archive_payload_decoded"] and proof["pg_major"] == 18
    backup = OPS / proof["relative_path"]
    assert backup.resolve().is_relative_to(OPS) and backup.stat().st_size == proof["bytes"]
    assert time.time() - (OPS / "backup-proof.json").stat().st_mtime < 6 * 3600
    with backup.open("rb") as file:
        checksum = hashlib.sha256()
        for block in iter(lambda: file.read(1 << 20), b""):
            checksum.update(block)
    assert checksum.hexdigest() == proof["sha256"]
    account = read_private("production-acceptance.json")
    assert account["auth_verified"]
    owners = [item["id"] for item in account["accounts"].values()]
    assert owners and all(str(uuid.UUID(owner)) == owner for owner in owners)
    source = read_private("release-source-manifest.json")
    assert source["commit"] == "ef7fa4fbdb337c5f88f4d9d5a4b2d6a516e58ad5" and len(source["files"]) == 57
    assert read_private("storage-lock.json")["cross_process_lock"]
    store = Path(H["STORE"])
    assert store.resolve() == store and store.stat().st_uid == 1000 and store.stat().st_mode & 0o777 == 0o700
    return owners


def candidate(before, name, owners, mode="restricted"):
    assert name in NEW and before["ID"] == name
    desired = copy.deepcopy(before)
    task = H["task"](desired)
    assert desired["TaskGroups"][0]["Update"]["AutoRevert"] is False
    assert desired["TaskGroups"][0]["Update"]["Canary"] == 0
    task["Config"]["image"] = NEW[name]
    if name == "weknora-app":
        env = task.setdefault("Env", {})
        env.update({"WEKNORA_PERSONAL_SKILL_RUNTIME_ENABLED": "true", "WEKNORA_PERSONAL_SKILL_BUILD_ENABLED": "true",
                    "WEKNORA_PERSONAL_SKILL_INSTALL_ENABLED": "false" if mode == "disabled" else "true",
                    "WEKNORA_PERSONAL_SKILL_STORE_DIR": H["STORE_CONTAINER"], "WEKNORA_PERSONAL_SKILL_BASE_IMAGE": H["SANDBOX"],
                    "WEKNORA_PERSONAL_SKILL_INSTALL_ACCOUNTS": "" if mode == "open" else ",".join(owners)})
    return desired


def job(name):
    return H["api"](H["NOMAD"], "/v1/job/" + name)


def wait_healthy(name):
    deadline = time.monotonic() + 300
    while time.monotonic() < deadline:
        allocations = H["api"](H["NOMAD"], "/v1/job/" + name + "/allocations")
        active = [item for item in allocations if item.get("DesiredStatus") == "run" and item.get("ClientStatus") == "running"]
        if len(active) == 1:
            allocation = active[0]
            task_name = next(iter(allocation["TaskStates"]))
            container = task_name + "-" + allocation["ID"]
            try:
                actual = json.loads(H["run"]("docker", "inspect", container))[0]
                services = H["api"](H["CONSUL"], "/v1/health/service/" + name + "?passing=true")
                deployments = H["api"](H["NOMAD"], "/v1/job/" + name + "/deployments")
                stable = any(item.get("JobVersion") == job(name)["Version"] and item.get("Status") == "successful" for item in deployments)
                if actual["State"]["Running"] and actual["Config"]["Image"] == NEW[name] and services and stable:
                    port = 8080 if name == "weknora-app" else 18080
                    path = "/health" if name == "weknora-app" else "/"
                    with urllib.request.urlopen(f"http://172.16.1.122:{port}" + path, timeout=10) as response:
                        assert response.status == 200
                    assert H["sql"]("BEGIN READ ONLY; SELECT version::text||':'||dirty::text FROM schema_migrations; COMMIT;") == "138:false"
                    return {"job": name, "image": NEW[name], "allocation": allocation["ID"], "node": allocation["NodeName"],
                            "consul_passing": True, "deployment_successful": True, "migration": 138}
            except (RuntimeError, urllib.error.URLError, AssertionError):
                pass
        time.sleep(2)
    raise RuntimeError("new release did not become healthy; no automatic rollback or unrelated changes")


def rollout(name, apply=False, mode="restricted"):
    owners = gate()
    before = job(name)
    initial = mode == "restricted"
    if name == "weknora-app" and initial:
        H["preflight"]()
    elif name == "weknora-frontend":
        assert H["task"](job("weknora-app"))["Config"]["image"] == NEW["weknora-app"]
        assert H["task"](before)["Config"]["image"] == H["OLD"][name] and before["JobModifyIndex"] == H["BASE_INDEX"][name]
        assert job("weknora-app")["JobModifyIndex"] == read_private("app-registration.json")["JobModifyIndex"]
    else:
        assert name == "weknora-app" and H["task"](before)["Config"]["image"] == NEW[name]
        if mode == "open":
            business = read_private("production-business-proof.json")
            assert all(business.get(field) is True for field in ("passed", "zip", "python_dependency", "node_dependency", "offline",
                                                                "references", "http_download", "anonymous_denied", "baseline_preserved",
                                                                "fixture_removed", "fixture_uninstalled"))
            assert H["task"](job("weknora-frontend"))["Config"]["image"] == NEW["weknora-frontend"]
            assert before["JobModifyIndex"] == read_private("app-registration.json")["JobModifyIndex"]
    H["run"]("docker", "image", "inspect", NEW[name])
    H["drain"]()
    desired = candidate(before, name, owners, mode)
    planned = H["api"](H["NOMAD"], "/v1/job/" + name + "/plan", {"Job": desired, "Diff": True})
    assert not planned.get("FailedTGAllocs"), "placement failure; live services unchanged"
    print(json.dumps({"planned": name, "mode": mode, "job_index": before["JobModifyIndex"],
                      "updates": (planned.get("Annotations") or {}).get("DesiredTGUpdates"), "apply": apply}), flush=True)
    if not apply:
        return
    assert job(name)["JobModifyIndex"] == before["JobModifyIndex"], "concurrent operator update"
    H["drain"]()
    if H["sql"]("BEGIN READ ONLY; SELECT version FROM schema_migrations; COMMIT;") == "138":
        assert H["sql"]("BEGIN READ ONLY; SELECT count(*) FROM personal_skill_build_tasks WHERE status NOT IN ('ready','failed','cancelled'); COMMIT;") == "0"
    prefix = ("app" if name == "weknora-app" else "ui") if initial else mode
    H["save"](prefix + "-before.json", before)
    H["save"](prefix + "-desired.json", desired)
    result = H["api"](H["NOMAD"], "/v1/jobs", {"Job": desired, "EnforceIndex": True, "JobModifyIndex": before["JobModifyIndex"]})
    H["save"](prefix + "-registration.json", result)
    print(json.dumps({"registered": name, "mode": mode, "evaluation": result.get("EvalID"), "job_index": result.get("JobModifyIndex")}), flush=True)
    observed = wait_healthy(name)
    H["save"](prefix + "-healthy.json", observed)
    print(json.dumps(observed), flush=True)


def self_test():
    for name in NEW:
        before = job(name)
        original = copy.deepcopy(before)
        result = candidate(before, name, [str(uuid.UUID(int=1))])
        assert before == original
        expected = copy.deepcopy(before)
        H["task"](expected)["Config"]["image"] = NEW[name]
        if name == "weknora-app":
            H["task"](expected)["Env"] = H["task"](result)["Env"]
            assert H["task"](result)["Env"]["WEKNORA_PERSONAL_SKILL_INSTALL_ACCOUNTS"] == str(uuid.UUID(int=1))
            disabled = candidate(before, name, [str(uuid.UUID(int=1))], "disabled")
            assert H["task"](disabled)["Env"]["WEKNORA_PERSONAL_SKILL_RUNTIME_ENABLED"] == "true"
            assert H["task"](disabled)["Env"]["WEKNORA_PERSONAL_SKILL_INSTALL_ENABLED"] == "false"
        assert result == expected, "only the image and dedicated feature environment may change"
    print("real_job_clone_scoped_delta_and_disable_preserves_runtime_regression_passed")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("action", choices=("self-test", "app-plan", "ui-plan", "app-publish", "ui-publish", "open-plan", "open", "disable-installs"))
    args = parser.parse_args()
    assert socket.gethostname() == "SR850" and os.geteuid() == 0
    assert hashlib.sha256(HELPER.read_bytes()).hexdigest() == HELPER_SHA
    H = runpy.run_path(str(HELPER))
    if args.action == "self-test":
        self_test()
    else:
        name = "weknora-frontend" if args.action.startswith("ui-") else "weknora-app"
        mode = "open" if args.action.startswith("open") else "disabled" if args.action == "disable-installs" else "restricted"
        rollout(name, args.action.endswith("publish") or args.action in ("open", "disable-installs"), mode)
