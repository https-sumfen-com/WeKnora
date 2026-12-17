#!/usr/bin/env python3
"""Replay expired-marker reconnect ONLY inside the independent canary.

Restarts exactly its private app (not a Nomad/production app or a daemon).
Keeps the scratch DB/Redis, images, sessions and artifact history intact.
"""
import hashlib
import argparse
import json
import os
from pathlib import Path
import pwd
import runpy
import socket
import subprocess
import time
import urllib.request

SOURCE = Path("/data/weknora-rootless/personal-install-20261208/scripts/sws")
ROOT = Path("/data/weknora-rootless/personal-canary-20261209")
APP = "weknora-personal-canary-20261209-app"
PG = "weknora-personal-canary-20261209-pg"


def docker(*args):
    return subprocess.run(["docker", *args], text=True, capture_output=True, check=True, timeout=60).stdout.strip()


def inspect(cid):
    return json.loads(docker("inspect", cid))[0]


def main(bash=False):
    assert socket.gethostname() == "SN550-10"
    assert pwd.getpwuid(os.geteuid()).pw_name == "weknora-sandbox"
    assert os.environ["DOCKER_HOST"] == "unix:///run/user/1001/weknora-docker.sock"
    state = json.loads((ROOT / "state.json").read_text())
    app, pg = inspect(APP), inspect(PG)
    for item, name in [(app, APP), (pg, PG)]:
        assert item["Id"] == state["containers"][name]
        assert item["Config"]["Labels"]["weknora.personal.fixture"] == "app-canary-20261209"
    assert app["Image"] == state["app_image"]
    assert app["HostConfig"]["PortBindings"]["8080/tcp"] == [{"HostIp": "127.0.0.1", "HostPort": "28080"}]
    database = docker("exec", PG, "/usr/lib/postgresql/18/bin/psql", "-h", "/tmp", "-U", "postgres",
                      "-d", "weknora_personal_canary", "-Atc", "SELECT current_database()")
    assert database == "weknora_personal_canary"
    outstanding = docker("exec", PG, "/usr/lib/postgresql/18/bin/psql", "-h", "/tmp", "-U", "postgres", "-d", database, "-Atc",
                         "SELECT (SELECT count(*) FROM personal_skill_build_leases WHERE task_id <> '') + "
                         "(SELECT count(*) FROM personal_skill_build_tasks WHERE status NOT IN ('ready','failed','cancelled'))")
    assert outstanding == "0", "never interrupt even a private active installation"
    acceptance = json.loads((ROOT / "acceptance.json").read_text())
    account = acceptance["accounts"]["a"]
    assert account["email"] == "personal-a-20261209@example.invalid"
    sid = account["sessions"]["second" if bash else "first"]
    owner = hashlib.sha256(("web_user:" + account["id"]).encode()).hexdigest()
    matches = docker("ps", "-aq", "--filter", "label=weknora_session_id=" + sid,
                     "--filter", "label=weknora_platform_owner=" + owner).split()
    assert len(matches) == 1
    target = inspect(matches[0])
    labels = target["Config"]["Labels"]
    assert labels["weknora_personal_runtime"] == "1" and labels["weknora_session_id"] == sid
    assert labels["weknora_platform_sandbox"] == "true" and target["State"]["Running"]
    assert target["HostConfig"]["NetworkMode"] == "none" and target["HostConfig"]["ReadonlyRootfs"]
    # Stop the private app BEFORE fault injection: an already queued sweep in
    # the old process may otherwise legitimately collect the expired fixture
    # before the reconnect under test even starts.
    docker("stop", "--timeout", "30", app["Id"])
    # Backdate only this test session's normal activity marker, not a daemon
    # timer/config. No user files, artifact blobs or images are changed.
    # The marker is root-owned: uid 1000 can touch "now" for normal activity,
    # but cannot forge an arbitrary timestamp. Only this trusted fixture uses
    # controller uid 0 to simulate expiry; no user/runtime permission changes.
    docker("exec", "--user", "0", target["Id"], "python3", "-I", "-c",
           "import os; os.utime('/var/lib/weknora-sandbox-activity',(0,0))")
    events = ROOT / "ttl-events.jsonl"
    fd = os.open(events, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    stream = os.fdopen(fd, "w")
    observer = subprocess.Popen(["docker", "events", "--since", str(int(time.time())),
                                 "--filter", "container=" + target["Id"], "--format", "{{json .}}"],
                                stdout=stream, stderr=subprocess.DEVNULL)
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
        raise RuntimeError("private canary did not recover after its controlled restart")
    # The newly started process has an empty sweep throttle/cache. The first
    # real reconnect must refresh before sweeping; an old container ID survives.
    helper = runpy.run_path(str(SOURCE / "personal-skill-http-check.py"))
    try:
        if bash:
            helper["runtime"](account_name="a", only_bash=True, bash_body=b"bash reference fixture\n")
        else:
            helper["runtime"](True)
    finally:
        observer.terminate()
        observer.wait(timeout=10)
        stream.close()
        assert events.stat().st_size < 1 << 20
        for line in events.read_text().splitlines():
            event = json.loads(line)
            action = event.get("Action", "")
            print("owned_ttl_event", event.get("time"), action.split(":")[0],
                  "activity_command=" + str("weknora-sandbox-activity" in action), flush=True)
    after = inspect(target["Id"])
    assert after["Id"] == target["Id"] and after["Image"] == target["Image"] and after["State"]["Running"]
    stamp = int(docker("exec", "--user", "0", target["Id"], "stat", "-c", "%Y", "/var/lib/weknora-sandbox-activity"))
    assert 0 <= time.time() - stamp < 30, "successful reconnect must actually refresh the activity marker"
    assert inspect(APP)["Id"] == app["Id"] and inspect(APP)["Image"] == app["Image"]
    if bash:
        # A second process gets an empty sweep throttle. Another account's
        # real execution must not collect the recently used A container.
        docker("restart", "--timeout", "30", app["Id"])
        for _ in range(60):
            try:
                with urllib.request.urlopen("http://127.0.0.1:28080/health", timeout=2) as response:
                    if response.status == 200:
                        break
            except (OSError, TimeoutError):
                pass
            time.sleep(1)
        else:
            raise RuntimeError("private app restart failed")
        helper["runtime"](account_name="b", only_bash=True, bash_body=b"account-isolated immutable version two\n")
        assert inspect(target["Id"])["State"]["Running"]
        print("fresh_marker_and_cross_account_sweep_preserved_recent_owned_session", flush=True)
    print("expired_personal_session_reconnect_survived_real_app_restart_and_fresh_skill_download", flush=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--bash", action="store_true")
    main(parser.parse_args().bash)
