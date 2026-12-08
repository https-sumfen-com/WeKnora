#!/usr/bin/env python3
"""Frontend-only release. No app, database, runtime or shared proxy changes."""
import argparse
import copy
import hashlib
import json
import os
from pathlib import Path
import runpy
import socket
import urllib.error
import urllib.request

NOMAD = "http://172.16.1.124:4646"
OPS = Path("/home/dev/weknora-sandbox-ops/20261208-rootless")
LIVE = "weknora-frontend"
CANARY = "weknora-frontend-personal-entry-canary"
OLD = "172.16.1.122/weknora/weknora-ui@sha256:6603c525201af28b9ec3c97647f7f546815b0739423de772a06929239d810cd5"
APP = "172.16.1.122/weknora/weknora-app@sha256:9df48867accc69981b061da31f6ae82623a8d5cd43153bab91174ca3ef889741"


def api(path, body=None, method=None):
    request = urllib.request.Request(NOMAD + path, data=None if body is None else json.dumps(body).encode(),
                                     headers={"Content-Type": "application/json"}, method=method)
    with urllib.request.urlopen(request, timeout=15) as response:
        return json.load(response)


def frontend(job):
    assert len(job["TaskGroups"]) == 1
    group = job["TaskGroups"][0]
    assert group["Count"] == 1 and len(group["Tasks"]) == 1
    return group, group["Tasks"][0]


def private_save(name, value):
    # Never overwrite an earlier backup; raw jobs may contain environment secrets.
    fd = os.open(OPS / name, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, "w", encoding="utf-8") as file:
        json.dump(value, file)


def verify_static(port, expected_hash):
    root = f"http://172.16.1.122:{port}"
    with urllib.request.urlopen(root + "/", timeout=10) as response:
        assert response.status == 200 and hashlib.sha256(response.read()).hexdigest() == expected_hash
    try:
        urllib.request.urlopen(root + "/api/v1/marketplace/personal", timeout=10)
    except urllib.error.HTTPError as error:
        assert error.code == 401, "Unauthenticated requests must remain denied"
    else:
        raise AssertionError("Authentication protection missing")


def main():
    assert socket.gethostname() == "SR850" and os.geteuid() == 0 and OPS.is_dir()
    parser = argparse.ArgumentParser()
    parser.add_argument("action", choices=["canary-plan", "canary-run", "canary-check", "canary-stop", "ui-plan", "ui-run", "verify"])
    parser.add_argument("--image", required=True)
    parser.add_argument("--index-sha256", required=True)
    args = parser.parse_args()
    assert args.image.startswith("172.16.1.122/weknora/weknora-ui@sha256:") and len(args.image.rsplit(":", 1)[1]) == 64
    assert len(args.index_sha256) == 64
    assert frontend(api("/v1/job/weknora-app"))[1]["Config"]["image"] == APP, "Backend changed; re-inspect first"
    if args.action in ("canary-check", "verify"):
        if args.action == "verify":
            assert frontend(api("/v1/job/" + LIVE))[1]["Config"]["image"] == args.image
        verify_static(18082 if args.action == "canary-check" else 18080, args.index_sha256)
        print(json.dumps({"verified": args.action, "html_matches_build": True, "unauthenticated_api": 401}))
        return
    if args.action == "canary-stop":
        assert frontend(api("/v1/job/" + CANARY))[1]["Config"]["image"] == args.image
        api("/v1/job/" + CANARY + "?purge=false", method="DELETE")
        print(json.dumps({"stopped": CANARY, "purged": False}))
        return
    before = api("/v1/job/" + LIVE)
    assert frontend(before)[1]["Config"]["image"] == OLD, "Frontend changed; refusing overwrite"
    job = copy.deepcopy(before)
    group, task = frontend(job)
    task["Config"]["image"] = args.image
    is_canary = args.action.startswith("canary-")
    if is_canary:
        try:
            api("/v1/job/" + CANARY)
        except urllib.error.HTTPError as error:
            assert error.code == 404
        else:
            raise RuntimeError("Canary already exists; refusing overwrite")
        for field in ["CreateIndex", "ModifyIndex", "JobModifyIndex", "Version", "SubmitTime", "Status", "StatusDescription", "Stable", "ParentID"]:
            job.pop(field, None)
        job.update(ID=CANARY, Name=CANARY, Stop=False)
        job["Constraints"] = (job.get("Constraints") or []) + [{"LTarget": "${node.unique.name}", "RTarget": "SR850", "Operand": "="}]
        group["Services"] = []
        task["Services"] = []
        for network in group["Networks"]:
            for port in network.get("ReservedPorts", []):
                assert port["Value"] == 18080
                port["Value"] = 18082
        for update in [job.get("Update"), group.get("Update")]:
            if update:
                update.update(HealthCheck="task_states", Canary=0, AutoRevert=False, MinHealthyTime=3000000000)
        task["Resources"].update(CPU=100, MemoryMB=256)
    else:
        # The only intended production delta is this frontend image digest.
        expected = copy.deepcopy(before)
        frontend(expected)[1]["Config"]["image"] = args.image
        assert job == expected
    plan = api("/v1/job/" + job["ID"] + "/plan", {"Job": job, "Diff": True})
    assert not plan.get("FailedTGAllocs"), "Placement failed; live services untouched"
    print(json.dumps({"planned": job["ID"], "isolated_canary": is_canary,
                      "updates": (plan.get("Annotations") or {}).get("DesiredTGUpdates")}))
    if not args.action.endswith("-run"):
        return
    if not is_canary:
        verify_static(18082, args.index_sha256)
        # Reuse the deployed read-only drain check; do not sever active SSE runs.
        helper = OPS / "personal-marketplace-rollout.py"
        assert hashlib.sha256(helper.read_bytes()).hexdigest() == "4ffaaa2294af5207656e3f08639d1b2dcae25bd6dd3faf995a4129325c9605b8"
        runpy.run_path(str(helper))["drain_check"]()
    private_save(job["ID"] + ".pre-entry-fix.json", before)
    private_save(job["ID"] + ".entry-fix-desired.json", job)
    result = api("/v1/jobs", {"Job": job, "EnforceIndex": True, "JobModifyIndex": 0 if is_canary else before["JobModifyIndex"]})
    print(json.dumps({"registered": job["ID"], "evaluation": result.get("EvalID"), "backend_changed": False}))


if __name__ == "__main__":
    main()
