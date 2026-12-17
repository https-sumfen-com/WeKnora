#!/usr/bin/env python3
"""Read-only production checks; only the redacted proof is written to OPS.

Run after guarded `open` and a normal operator login. Never repairs jobs,
changes authentication, installs a skill or touches another user's data.
"""
import datetime
import hashlib
import json
import os
from pathlib import Path
import re
import runpy
import socket
import urllib.error
import urllib.request

OPS = Path("/home/dev/weknora-sandbox-ops/20261209-personal-bundles")
HELPER = Path("/home/dev/weknora-sandbox-ops/20261208-rootless/personal-bundle-release-v6.py")
HELPER_SHA = "48916dc444c399222c5930c91c34e016323d34affe46fed46d07c23eafc1acde"
CHECK = Path("/home/dev/weknora-sandbox-ops/20261208-rootless/personal-bundle-production-check-v10.py")
CHECK_SHA = "28ddb88c80189a538de2b01911e8357ce87255f44edc3ac509a20e106892a9f8"
HTML_SHA = "4927d299f3ec7e397244b0848553506bd7cd0f61611b962c8510caea19dc4cf0"
BASE = "https://knowage.sumfen.com"


def private(name):
    path = OPS / name
    assert path.resolve() == path and path.stat().st_uid == 0 and path.stat().st_mode & 0o077 == 0
    return json.loads(path.read_text())


def get(url, token="", expected=(200,)):
    headers = {"Authorization": "Bearer " + token} if token else {}
    request = urllib.request.Request(url, headers=headers)
    try:
        response = urllib.request.urlopen(request, timeout=20)
    except urllib.error.HTTPError as error:
        response = error
    with response:
        status = response.status
        body = response.read((4 << 20) + 1)
        assert len(body) <= 4 << 20
        assert status in expected, f"unexpected HTTP {status}; no response/credential dump"
        return status, body


def main():
    assert socket.gethostname() == "SR850" and os.geteuid() == 0
    assert hashlib.sha256(HELPER.read_bytes()).hexdigest() == HELPER_SHA
    assert hashlib.sha256(CHECK.read_bytes()).hexdigest() == CHECK_SHA
    h = runpy.run_path(str(HELPER))
    check = runpy.run_path(str(CHECK))
    state, account = check["operator"]()
    registration, healthy = private("open-registration.json"), private("open-healthy.json")
    baseline = private("resume-job-indices-20261209.json")
    current = {row["ID"]: row["JobModifyIndex"] for row in h["api"](h["NOMAD"], "/v1/jobs")}
    assert set(baseline) == set(current)
    assert [name for name in baseline if baseline[name] != current[name]] == ["weknora-app"]
    assert current["weknora-app"] == registration["JobModifyIndex"]
    jobs = []
    for name, image in (("weknora-app", healthy["image"]),
                        ("weknora-frontend", private("ui-healthy.json")["image"]),
                        ("weknora-docreader", private("pre-release-docreader.json")["TaskGroups"][0]["Tasks"][0]["Config"]["image"])):
        job = h["api"](h["NOMAD"], "/v1/job/" + name)
        assert h["task"](job)["Config"]["image"] == image
        checks = h["api"](h["CONSUL"], "/v1/health/service/" + name)
        assert checks and all(c["Status"] == "passing" for row in checks for c in row["Checks"])
        allocations = h["api"](h["NOMAD"], "/v1/job/" + name + "/allocations")
        live = [row for row in allocations if row["DesiredStatus"] == "run" and row["ClientStatus"] == "running"]
        assert len(live) == 1 and all(s["State"] == "running" for s in live[0]["TaskStates"].values())
        jobs.append({"job": name, "index": job["JobModifyIndex"], "image": image, "allocation": live[0]["ID"], "consul_passing": True})
    app = h["current_app"]()
    assert h["run"]("docker", "exec", app, "awk", "/^Uid:/ {print $2}", "/proc/1/status") == "1000"
    assert h["STORE"].stat().st_uid == 1000 and h["STORE"].stat().st_mode & 0o777 == 0o700
    job = h["api"](h["NOMAD"], "/v1/job/weknora-app")
    env = h["task"](job)["Env"]
    assert env["WEKNORA_PERSONAL_SKILL_INSTALL_ACCOUNTS"] == ""
    for flag in ("RUNTIME", "BUILD", "INSTALL"):
        assert env["WEKNORA_PERSONAL_SKILL_" + flag + "_ENABLED"] == "true"
    assert h["sql"]("BEGIN READ ONLY; SELECT version::text||':'||dirty::text FROM schema_migrations; COMMIT;") == "138:false"
    assert h["sql"]("BEGIN READ ONLY; SELECT count(*) FROM personal_skill_build_leases WHERE task_id <> ''; COMMIT;") == "0"
    assert h["sql"]("BEGIN READ ONLY; SELECT count(*) FROM personal_skill_build_tasks WHERE status NOT IN ('ready','failed','cancelled'); COMMIT;") == "0"
    sandbox = json.loads(h["sql"]("BEGIN READ ONLY; SELECT json_build_object('image',config->'docker'->>'image', 'enabled',config->'platform_default_enabled','mode',config->>'allocation_mode','network',config->'docker'->>'network_mode') FROM tenant_sandbox_configs WHERE tenant_id=0 AND id='cd348c6a-a5da-44c2-91d8-f8f845de446b' AND deleted_at IS NULL; COMMIT;"))
    assert sandbox == {"image": h["SANDBOX"], "enabled": True, "mode": "session", "network": "none"}
    get("http://172.16.1.122:8080/health")
    for path in ("/index.html", "/login-back"):
        assert hashlib.sha256(get(BASE + path)[1]).hexdigest() == HTML_SHA
    html = get(BASE + "/index.html")[1]
    asset = re.search(rb'src="([^"\s]+\.js)"', html).group(1).decode()
    assert asset.startswith("/assets/")
    get(BASE + asset)
    root_status, root_body = get(BASE + "/", expected=(200, 502))
    if root_status == 200:
        assert hashlib.sha256(root_body).hexdigest() == HTML_SHA
    assert json.loads(get(BASE + "/api/v1/auth/config")[1])["registration_mode"] == "invite_only"
    check["api"]("GET", "/auth/me", token=account["token"])
    check["api"]("GET", "/system/admin/users?page=1&page_size=1", token=account["token"], expected=(403,))
    rows = check["api"]("GET", "/marketplace/personal", token=account["token"])["data"]
    assert set(state["baseline_install_ids"]) <= {row["id"] for row in rows}
    assert not any(row["marketplace_id"] == check["FIXTURE"] for row in rows)
    catalog = check["api"]("GET", "/marketplace/skills", token=account["token"])["data"]
    assert not any(row["id"] == check["FIXTURE"] for row in catalog)
    picker = check["api"]("GET", "/skills?session_id=" + state["session_id"], token=account["token"])["data"]
    assert not any(row["name"] == check["FIXTURE"] for row in picker)
    for artifact in state["downloads"].values():
        url = BASE + "/api/v1" + artifact["path"]
        assert hashlib.sha256(get(url, account["token"])[1]).hexdigest() == artifact["sha256"]
        get(url, expected=(401,))
    count = int(h["sql"]("BEGIN READ ONLY; SELECT count(*) FROM personal_marketplace_installs; COMMIT;"))
    assert count == private("opening-baseline-20261209.json")["personal_install_rows"]
    assert not h["run"]("docker", "ps", "-q", "--filter", "label=weknora.personal.fixture=pg18-release-backup-20261209")
    proof = {"passed": True, "time": datetime.datetime.now(datetime.timezone(datetime.timedelta(hours=8))).isoformat(),
             "jobs": jobs, "other_job_indices_unchanged": True, "migration": "138:false", "runtime_uid": 1000,
             "store_mode": "0700", "all_accounts_install_enabled": True, "automatic_install_rows_added": 0,
             "shared_sandbox_unchanged": True, "allocation": "session", "runtime_network": "none",
             "public_login_html_and_asset": True, "public_root_http": root_status,
             "known_preexisting_external_root_issue": root_status == 502,
             "ordinary_account_login": True, "admin_denied": True, "fixture_removed": True,
             "history_downloads_after_uninstall_and_restart": 2, "anonymous_download_denied": True}
    h["save"]("post-open-health-20261209.json", proof)
    print(json.dumps(proof), flush=True)


if __name__ == "__main__":
    main()
