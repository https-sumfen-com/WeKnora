#!/usr/bin/env python3
"""Scoped Nomad plans/registration; raw Jobs stay in the private server ops dir.

Default is read-only inspection. Never touches Docker/WebODM or docreader Jobs.
"""
import argparse
import copy
import json
import os
from pathlib import Path
import socket
import urllib.error
import urllib.request

NOMAD = "http://172.16.1.124:4646"
OPS = Path("/home/dev/weknora-sandbox-ops/20261208-rootless")
CANARY = "weknora-app-platform-canary"
TLS = "/run/weknora-platform-sandbox/platform-sandbox-tls-20261208"
IMAGES = {
    "weknora-app": "172.16.1.122/weknora/weknora-app@sha256:86674544d041dbed01c6e53fdd575d02b51e5d944312f45100d025354ced6aed",
    "weknora-frontend": "172.16.1.122/weknora/weknora-ui@sha256:57445088fdcb9443594f85aa29e2ce3b64b626836837b59defe39d2fe122be15",
}
OLD = {
    "weknora-app": "172.16.1.122/weknora/weknora-app:2026.12.2.1",
    "weknora-frontend": "172.16.1.122/weknora/weknora-ui:2026.12.2.1",
}


def api(path, data=None):
    req = urllib.request.Request(NOMAD + path, data=None if data is None else json.dumps(data).encode(), headers={"Content-Type": "application/json"})
    with urllib.request.urlopen(req, timeout=15) as response:
        return json.load(response)


def save(name, data):
    path = OPS / name
    # All operations remain versioned private backups, never stdout dumps.
    with path.open("x", encoding="utf-8") as file:
        os.chmod(path, 0o600)
        json.dump(data, file)


def main_task(job):
    assert len(job["TaskGroups"]) == 1
    group = job["TaskGroups"][0]
    assert group["Count"] == 1 and len(group["Tasks"]) == 1
    return group, group["Tasks"][0]


def desired(name, canary=False):
    assert name in IMAGES
    current = api("/v1/job/" + name)
    group, task = main_task(current)
    assert task["Config"]["image"] == OLD[name], "Live release changed; refusing overwrite"
    job = copy.deepcopy(current)
    group, task = main_task(job)
    task["Config"]["image"] = IMAGES[name]
    if name == "weknora-app":
        task.setdefault("Env", {}).update({"WEKNORA_SANDBOX_DOCKER_ENABLED": "true", "WEKNORA_PLATFORM_SANDBOX_TLS_DIR": TLS})
        mount = next(m for m in task["VolumeMounts"] if m["Destination"] == "/app/config")
        extra = copy.deepcopy(mount)
        extra.update({"Destination": "/run/weknora-platform-sandbox", "ReadOnly": True})
        assert all(m["Destination"] != extra["Destination"] for m in task["VolumeMounts"])
        task["VolumeMounts"].append(extra)
    if canary:
        assert name == "weknora-app"
        try:
            api("/v1/job/" + CANARY)
        except urllib.error.HTTPError as error:
            assert error.code == 404
        else:
            raise RuntimeError("Canary Job already exists; refusing overwrite")
        for field in ["CreateIndex", "ModifyIndex", "JobModifyIndex", "SubmitTime", "Version", "Status", "StatusDescription", "Stable"]:
            job.pop(field, None)
        job.update({"ID": CANARY, "Name": CANARY, "Stop": False})
        task["Env"]["SERVER_PORT"] = "18081"
        for network in group["Networks"]:
            for port in network.get("ReservedPorts", []):
                if port["Label"] == "http":
                    port["Value"] = 18081
                    if "To" in port:
                        port["To"] = 18081
        for service in (task.get("Services") or []) + (group.get("Services") or []):
            service["Name"] = CANARY
            service["Tags"] = ["internal", "sandbox-canary"]
            service["CanaryTags"] = []
    return current, job


def main():
    assert socket.gethostname() == "SR850" and OPS.is_dir()
    parser = argparse.ArgumentParser()
    parser.add_argument("action", choices=["inspect", "canary-plan", "canary-run", "app-plan", "app-run", "ui-plan", "ui-run"], default="inspect", nargs="?")
    action = parser.parse_args().action
    if action == "inspect":
        for name in OLD:
            job = api("/v1/job/" + name)
            _, task = main_task(job)
            print(json.dumps({"job": name, "image": task["Config"]["image"], "index": job["JobModifyIndex"]}))
        return
    canary = action.startswith("canary")
    name = "weknora-frontend" if action.startswith("ui") else "weknora-app"
    before, job = desired(name, canary)
    plan = api("/v1/job/" + job["ID"] + "/plan", {"Job": job, "Diff": True})
    failed = plan.get("FailedTGAllocs") or {}
    print(json.dumps({"job": job["ID"], "placement_failures": list(failed), "updates": (plan.get("Annotations") or {}).get("DesiredTGUpdates")}))
    assert not failed, "Plan has placement failures"
    if not action.endswith("-run"):
        return
    save(job["ID"] + ".pre-rollout.json", before)
    save(job["ID"] + ".desired.json", job)
    body = {"Job": job, "EnforceIndex": True, "JobModifyIndex": 0 if canary else before["JobModifyIndex"]}
    result = api("/v1/jobs", body)
    print(json.dumps({"registered_job": job["ID"], "evaluation": result.get("EvalID"), "job_index": result.get("JobModifyIndex")}))


if __name__ == "__main__":
    main()
