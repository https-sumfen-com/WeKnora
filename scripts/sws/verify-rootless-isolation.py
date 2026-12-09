#!/usr/bin/env python3
"""Exercise only disposable containers on the dedicated rootless socket."""
import json
from pathlib import Path
import subprocess
import uuid

SOCKET = "unix:///run/user/1001/weknora-docker.sock"
IMAGE = "172.16.1.122/weknora/weknora-sandbox:2026.12.08.2"
CLI = ["sudo", "-n", "runuser", "-u", "weknora-sandbox", "--", "env", "XDG_RUNTIME_DIR=/run/user/1001", "DOCKER_HOST=" + SOCKET, "docker"]


def run(*args):
    return subprocess.check_output(CLI + list(args), text=True).strip()


names = ["weknora-isolation-" + uuid.uuid4().hex for _ in range(2)]
created = []
try:
    for index, name in enumerate(names):
        run("run", "-d", "--name", name, "--network", "none", "--cpus", "0.5", "--memory", "64m", "--pids-limit", "32", "--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--read-only", "--tmpfs", "/workspace:rw,nosuid,nodev,size=16m,mode=1777", "--tmpfs", "/tmp:rw,nosuid,nodev,size=4m,mode=1777", "--tmpfs", "/var/lib:rw,nosuid,nodev,noexec,size=16m,mode=1777", "-e", "ISOLATION_OWNER=" + str(index), IMAGE)
        created.append(name)
        run("exec", name, "python", "-c", "from pathlib import Path; Path('/workspace/private-owner').write_text('owner-" + str(index) + "')")
    results = []
    for index, name in enumerate(names):
        result = json.loads(run("exec", name, "python", "-c", "import os,json; from pathlib import Path; print(json.dumps({'owner':Path('/workspace/private-owner').read_text(),'env':os.environ['ISOLATION_OWNER'],'cpu':Path('/sys/fs/cgroup/cpu.max').read_text().strip(),'memory':Path('/sys/fs/cgroup/memory.max').read_text().strip(),'pids':Path('/sys/fs/cgroup/pids.max').read_text().strip(),'interfaces':sorted(x.name for x in Path('/sys/class/net').iterdir()),'docker_socket':Path('/var/run/docker.sock').exists(),'host_rootless':Path('/data/weknora-rootless').exists(),'skill_calendar':Path('/opt/weknora/tenant/skills/crop-calendar-planner/SKILL.md').is_file(),'skill_cost':Path('/opt/weknora/tenant/skills/farming-cost-profit-analyzer/SKILL.md').is_file()}))"))
        assert result == {"owner": "owner-" + str(index), "env": str(index), "cpu": "50000 100000", "memory": "67108864", "pids": "32", "interfaces": ["lo"], "docker_socket": False, "host_rootless": False, "skill_calendar": True, "skill_cost": True}, result
        results.append(result)
    ids = [run("inspect", "-f", "{{.Id}}", name) for name in names]
    assert ids[0] != ids[1]
    disk_test = run("exec", names[0], "python", "-c", "import errno; from pathlib import Path; f=Path('/workspace/fill'); failed=False\ntry: f.write_bytes(b'x'*(20*1024*1024))\nexcept OSError as e: failed=e.errno==errno.ENOSPC\nfinally: f.unlink(missing_ok=True)\nassert failed; print('disk-quota-enforced')")
    assert disk_test == "disk-quota-enforced"
    assert run("exec", names[1], "cat", "/workspace/private-owner") == "owner-1"
    run("stop", "--time", "1", names[0])
    assert run("inspect", "-f", "{{.State.Running}}", names[1]) == "true"
    assert run("exec", names[1], "cat", "/workspace/private-owner") == "owner-1"
    print(json.dumps({"passed": True, "distinct_containers": True, "private_files_and_env": True, "no_network_or_host_mounts": True, "actual_cgroup_limits": True, "disk_full_a_did_not_affect_b": True, "stopping_a_did_not_stop_b": True, "skills_present": True}))
finally:
    # Targets are exact names created above, never a daemon-wide prune.
    for name in created:
        subprocess.run(CLI + ["rm", "-f", name], check=True, stdout=subprocess.DEVNULL)
