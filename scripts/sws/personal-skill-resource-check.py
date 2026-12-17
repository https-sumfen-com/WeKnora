#!/usr/bin/env python3
"""Bounded fault injection, ONLY new private Rootless fixture containers.

Never changes a daemon, image, existing container, host sysctl or resource cap.
"""
import json
import os
import pwd
import socket
import subprocess
import time
import uuid

IMAGE = "172.16.1.122/weknora/weknora-sandbox@sha256:a731f1645d95a2ea0422352123311d21fc2233277e45c05076009bb38275dd70"
LABEL = "weknora.personal.fixture=resource-fault-20261209"


def docker(*args, check=True):
    return subprocess.run(["docker", *args], text=True, capture_output=True, check=check, timeout=30)


def view(cid):
    return json.loads(docker("inspect", cid).stdout)[0]


def main():
    assert socket.gethostname() == "SN550-10"
    assert pwd.getpwuid(os.geteuid()).pw_name == "weknora-sandbox"
    assert os.environ["DOCKER_HOST"] == "unix:///run/user/1001/weknora-docker.sock"
    info = json.loads(docker("info", "--format", "{{json .}}").stdout)
    assert "name=rootless" in info["SecurityOptions"] and info["CgroupVersion"] == "2" and info["MemoryLimit"]
    baseline = {}
    memory, cpu = 0, 0
    for cid in docker("ps", "-q").stdout.split():
        item = view(cid)
        baseline[cid] = item["Image"]
        cfg = item["HostConfig"]
        assert cfg["Memory"] > 0 and cfg["NanoCpus"] > 0
        memory += cfg["Memory"]
        cpu += cfg["NanoCpus"]
    assert memory + (256 << 20) <= 14 << 30 and cpu + 500000000 <= 7000000000
    created = []

    def create(phase, command):
        name = "weknora-personal-resource-" + phase + "-" + uuid.uuid4().hex
        cid = docker("run", "-d", "--name", name, "--label", LABEL, "--network", "none",
                     "--read-only", "--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--user", "1000:1000",
                     "--memory", "128m", "--memory-swap", "128m", "--cpus", "0.25", "--pids-limit", "32",
                     "--oom-score-adj", "750", "--log-driver", "none",
                     "--tmpfs", "/workspace:rw,nosuid,nodev,noexec,size=16m,mode=1777",
                     "--tmpfs", "/tmp:rw,nosuid,nodev,noexec,size=16m,mode=1777",
                     "--entrypoint", "python3", IMAGE, "-I", "-B", "-c", command).stdout.strip()
        created.append(cid)
        item = view(cid)
        assert item["Config"]["Labels"]["weknora.personal.fixture"] == "resource-fault-20261209"
        cfg = item["HostConfig"]
        assert cfg["NetworkMode"] == "none" and cfg["ReadonlyRootfs"] and not cfg["Privileged"]
        assert not cfg.get("Binds") and not cfg.get("Mounts") and not cfg.get("PortBindings")
        return cid

    def wait(cid, code):
        for _ in range(100):
            state = view(cid)["State"]
            if not state["Running"]:
                assert state["ExitCode"] == code
                return state
            time.sleep(0.1)
        raise RuntimeError("own bounded fault fixture did not finish")

    try:
        peer = create("peer", "import pathlib,time; pathlib.Path('/workspace/sentinel').write_text('other-session-intact'); time.sleep(300)")
        actor = create("disk-pids-cpu", """import errno,os,pathlib,subprocess,time
assert not pathlib.Path('/workspace/sentinel').exists()
assert pathlib.Path('/sys/fs/cgroup/pids.max').read_text().strip() == '32'
assert pathlib.Path('/sys/fs/cgroup/memory.max').read_text().strip() == str(128 << 20)
assert pathlib.Path('/sys/fs/cgroup/cpu.max').read_text().split()[0] != 'max'
try:
    pathlib.Path('/workspace/fill').write_bytes(b'x' * (20 << 20))
except OSError as error:
    assert error.errno == errno.ENOSPC
else:
    raise RuntimeError('tmpfs was not bounded')
children=[]
limited=False
try:
    for _ in range(64):
        try:
            children.append(subprocess.Popen(['sleep','3']))
        except OSError as error:
            assert error.errno == errno.EAGAIN
            limited=True
            break
    assert limited and len(children) <= 31
finally:
    for child in children:
        child.terminate()
    for child in children:
        child.wait(timeout=3)
# CPU busy work is short, cgroup-throttled and entirely inside this fixture.
before=int(dict(line.split() for line in pathlib.Path('/sys/fs/cgroup/cpu.stat').read_text().splitlines())['nr_throttled'])
end=time.monotonic()+2
while time.monotonic()<end:
    pass
after=int(dict(line.split() for line in pathlib.Path('/sys/fs/cgroup/cpu.stat').read_text().splitlines())['nr_throttled'])
assert after > before
""")
        wait(actor, 0)
        assert docker("exec", peer, "python3", "-I", "-c", "from pathlib import Path; assert Path('/workspace/sentinel').read_text()=='other-session-intact'").returncode == 0
        print("bounded_tmpfs_pid_cpu_faults_did_not_change_peer_files_or_process", flush=True)
        # Each actor remains in the same fixed 128 MiB cgroup. Allocating 300
        # MiB cannot consume host memory without limit or kill the peer.
        # Reuse the same two-container peak: actor has already exited.
        oom = create("oom", "value=bytearray(300 << 20)")
        assert wait(oom, 137)["OOMKilled"]
        assert view(peer)["State"]["Running"]
        assert docker("exec", peer, "python3", "-I", "-c", "from pathlib import Path; assert Path('/workspace/sentinel').read_text()=='other-session-intact'").returncode == 0
        print("cgroup_oom_contained_to_own_actor_peer_and_existing_services_alive", flush=True)
        for cid, image in baseline.items():
            current = view(cid)
            assert current["State"]["Running"] and current["Image"] == image
        print("personal_resource_fault_matrix_passed_no_existing_container_restarted", flush=True)
    finally:
        for cid in reversed(created):
            item = view(cid)
            assert item["Id"] == cid and item["Config"]["Labels"]["weknora.personal.fixture"] == "resource-fault-20261209"
            # Exact fresh IDs only, never global prune/name glob/all containers.
            docker("rm", "--force", cid)


if __name__ == "__main__":
    main()
