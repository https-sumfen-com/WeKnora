#!/usr/bin/env python3
"""Create ONLY the independent personal-skill acceptance environment.

tls: sudo, mint a new client certificate; never change daemon trust/config.
start: weknora-sandbox, new PG/Redis/app/UI; no production DB/queue/secrets.
All containers/network have an exact ownership label and bounded resources.
No production stop/prune/rollout operation is provided by this script.
"""
import argparse
import json
import os
from pathlib import Path
import pwd
import secrets
import shutil
import socket
import subprocess

ROOT = Path("/data/weknora-rootless/personal-canary-20261209")
SOURCE = Path("/data/weknora-rootless/personal-install-20261208")
LABEL = "weknora.personal.fixture=app-canary-20261209"
NET = "weknora-personal-canary-20261209"
PG = NET + "-pg"
REDIS = NET + "-redis"
APP = NET + "-app"
UI = NET + "-ui"
PG_IMAGE = "172.16.1.122/infra/spilo-18-paradedb@sha256:2f800cb4040f2cb040eec544a6dfdbc8537f8ff2e9d314859346db546857c6f7"
SANDBOX = "172.16.1.122/weknora/weknora-sandbox@sha256:a731f1645d95a2ea0422352123311d21fc2233277e45c05076009bb38275dd70"


def run(args, **kwargs):
    return subprocess.run(args, check=True, text=True, capture_output=True, **kwargs).stdout.strip()


def write_new(path, text, mode=0o600):
    with path.open("x", encoding="utf-8") as file:
        os.chmod(path, mode)
        file.write(text)


def tls():
    assert os.geteuid() == 0
    assert not ROOT.exists(), "Never overwrite an existing acceptance environment"
    account = pwd.getpwnam("weknora-sandbox")
    ROOT.mkdir(mode=0o700)
    os.chown(ROOT, account.pw_uid, account.pw_gid)
    pki = ROOT / "pki"
    pki.mkdir(mode=0o711)
    os.chown(pki, account.pw_uid, account.pw_gid)
    ca = Path("/data/weknora-rootless/tls")
    # CA private key stays in place. A fresh serial avoids modifying ca.srl.
    run(["openssl", "genrsa", "-out", str(pki / "key.pem"), "3072"])
    run(["openssl", "req", "-new", "-sha256", "-key", str(pki / "key.pem"),
         "-subj", "/CN=WeKnora-isolated-personal-canary-20261209", "-out", str(pki / "client.csr")])
    run(["openssl", "x509", "-req", "-sha256", "-days", "7", "-in", str(pki / "client.csr"),
         "-CA", str(ca / "ca.pem"), "-CAkey", str(ca / "ca-key.pem"),
         "-set_serial", "0x" + secrets.token_hex(16), "-extfile", str(ca / "client-ext.cnf"),
         "-out", str(pki / "cert.pem")])
    shutil.copyfile(ca / "ca.pem", pki / "ca.pem")
    run(["openssl", "verify", "-x509_strict", "-CAfile", str(pki / "ca.pem"), str(pki / "cert.pem")])
    # Rootless UID mapping: app UID1000 maps to host subordinate UID100999.
    subuid = next(line.split(":") for line in Path("/etc/subuid").read_text().splitlines()
                  if line.startswith("weknora-sandbox:"))
    app_uid = int(subuid[1]) + 999
    subgid = next(line.split(":") for line in Path("/etc/subgid").read_text().splitlines()
                  if line.startswith("weknora-sandbox:"))
    app_gid = int(subgid[1]) + 999
    for name in ["key.pem", "cert.pem", "ca.pem"]:
        os.chown(pki / name, app_uid, app_gid)
        (pki / name).chmod(0o600)
    data = ROOT / "data"
    data.mkdir(mode=0o700)
    os.chown(data, app_uid, app_gid)
    print("isolated_canary_fresh_client_certificate_prepared_no_daemon_change")


def docker(*args):
    return run(["docker", *args])


def start(app_image, ui_image):
    assert pwd.getpwuid(os.geteuid()).pw_name == "weknora-sandbox"
    assert os.environ["DOCKER_HOST"] == "unix:///run/user/1001/weknora-docker.sock"
    assert ROOT.is_dir() and ROOT.resolve() == ROOT and (ROOT / "pki" / "cert.pem").is_file()
    assert not (ROOT / "state.json").exists()
    for port in [28080, 28180]:
        with socket.socket() as check:
            check.bind(("127.0.0.1", port))
    assert not docker("network", "ls", "-q", "--filter", "name=^" + NET + "$")
    for name in [PG, REDIS, APP, UI]:
        assert not docker("ps", "-aq", "--filter", "name=^/" + name + "$")
    # Count all running rootless consumers, including the SDK; never evict one.
    ids = docker("ps", "-q").split()
    live = json.loads(docker("inspect", *ids)) if ids else []
    for item in live:
        assert item["HostConfig"]["Memory"] > 0 and item["HostConfig"]["NanoCpus"] > 0
    assert sum(item["HostConfig"]["Memory"] for item in live) + (3 << 30) <= 14 << 30
    assert sum(item["HostConfig"]["NanoCpus"] for item in live) + 2_750_000_000 <= 7_000_000_000
    app_id = json.loads(docker("image", "inspect", app_image))[0]["Id"]
    ui_id = json.loads(docker("image", "inspect", ui_image))[0]["Id"]
    docker("pull", "--quiet", "172.16.1.122/infra/redis:8.6.2-alpine")
    redis_image = json.loads(docker("image", "inspect", "172.16.1.122/infra/redis:8.6.2-alpine"))[0]["RepoDigests"][0]
    config = ROOT / "config"
    config.mkdir(mode=0o755)
    for name in ["config.yaml", "builtin_agents.yaml"]:
        shutil.copyfile(SOURCE / "config" / name, config / name)
    shutil.copytree(SOURCE / "config" / "prompt_templates", config / "prompt_templates")
    write_new(config / "builtin_models.yaml", "builtin_models: []\n", 0o644)
    market = ROOT / "marketplace"
    (market / "skills").mkdir(parents=True, mode=0o755)
    market.chmod(0o755)
    pg_password = secrets.token_urlsafe(32)
    common = ["--label", LABEL, "--network", NET, "--security-opt", "no-new-privileges",
              "--log-driver", "local", "--log-opt", "max-size=5m", "--log-opt", "max-file=2"]
    env = {
        "DB_DRIVER": "postgres", "DB_HOST": PG, "DB_PORT": "5432", "DB_USER": "postgres",
        "DB_NAME": "weknora_personal_canary", "DB_PASSWORD": pg_password,
        "REDIS_ADDR": REDIS + ":6379", "REDIS_DB": "0", "STORAGE_TYPE": "local",
        "LOCAL_STORAGE_BASE_DIR": "/data/files", "AUTO_MIGRATE": "true", "AUTO_RECOVER_DIRTY": "false",
        "SERVER_PORT": "8080", "GIN_MODE": "release", "LOG_LEVEL": "info", "LOG_PATH": "/tmp/canary.log",
        "JWT_SECRET": secrets.token_urlsafe(48), "SYSTEM_AES_KEY": secrets.token_hex(16),
        "DISABLE_REGISTRATION": "false", "WEKNORA_AUTH_DEFAULT_TENANT_MODE": "create_personal",
        "WEKNORA_AUTH_COMPLEX_PASSWORD_ENABLED": "false", "WEKNORA_TENANT_ENABLE_RBAC": "true",
        "WEKNORA_MARKETPLACE_DIR": "/canary/marketplace", "DOCREADER_ADDR": "", "RETRIEVE_DRIVER": "postgres",
        "WEKNORA_SANDBOX_DOCKER_ENABLED": "true", "WEKNORA_SANDBOX_USER_ALLOCATION": "",
        "WEKNORA_PLATFORM_SANDBOX_TLS_DIR": "/canary/pki",
        "WEKNORA_PERSONAL_SKILL_INSTALL_ENABLED": "true", "WEKNORA_PERSONAL_SKILL_BUILD_ENABLED": "true",
        "WEKNORA_PERSONAL_SKILL_RUNTIME_ENABLED": "true", "WEKNORA_PERSONAL_SKILL_STORE_DIR": "/data/personal-skills",
        "WEKNORA_PERSONAL_SKILL_BASE_IMAGE": SANDBOX,
    }
    write_new(ROOT / "app.env", "".join(f"{key}={value}\n" for key, value in env.items()))
    write_new(ROOT / "pg.env", "PG_BOOTSTRAP_PASSWORD=" + pg_password + "\n")
    docker("network", "create", "--label", LABEL, NET)
    state = {"format": 1, "label": LABEL, "network": NET, "app_image": app_id,
             "ui_image": ui_id, "pg_image": PG_IMAGE, "redis_image": redis_image, "containers": {}}
    write_new(ROOT / "state.json", json.dumps(state, indent=2))
    def create(name, *args):
        cid = docker("run", "-d", "--name", name, *common, *args)
        state["containers"][name] = cid
        # This script owns this private state file; persist after each create.
        (ROOT / "state.json").write_text(json.dumps(state, indent=2))
        return cid
    create(PG, "--memory", "768m", "--memory-swap", "768m", "--cpus", "0.5", "--pids-limit", "128",
           "--read-only", "--cap-drop", "ALL", "--user", "101:103", "--env-file", str(ROOT / "pg.env"),
           "--tmpfs", "/pgdata:rw,nosuid,nodev,noexec,size=512m,uid=101,gid=103,mode=0700",
           "--tmpfs", "/tmp:rw,nosuid,nodev,noexec,size=32m,mode=1777", "--entrypoint", "/bin/sh", PG_IMAGE, "-ec",
           """umask 077; printf '%s' "$PG_BOOTSTRAP_PASSWORD" >/tmp/pw
/usr/lib/postgresql/18/bin/initdb -D /pgdata --no-locale -E UTF8 --auth-local=trust --auth-host=scram-sha-256 --pwfile=/tmp/pw >/tmp/initdb.log
printf '\\nhost all all samenet scram-sha-256\\n' >>/pgdata/pg_hba.conf
exec /usr/lib/postgresql/18/bin/postgres -D /pgdata -k /tmp -c listen_addresses='*' -c shared_buffers=64MB -c max_connections=24""")
    import time
    for _ in range(30):
        try:
            docker("exec", "--user", "101:103", PG, "/usr/lib/postgresql/18/bin/psql", "-h", "/tmp", "-d", "postgres",
                   "-v", "ON_ERROR_STOP=1", "-c", "CREATE DATABASE weknora_personal_canary")
            break
        except subprocess.CalledProcessError:
            time.sleep(1)
    else:
        raise RuntimeError("isolated database did not become ready; own resources retained")
    create(REDIS, "--memory", "128m", "--memory-swap", "128m", "--cpus", "0.125", "--pids-limit", "64",
           "--read-only", "--cap-drop", "ALL", "--user", "999", "--entrypoint", "redis-server", redis_image,
           "--save", "", "--appendonly", "no", "--maxmemory", "64mb", "--maxmemory-policy", "noeviction", "--protected-mode", "no")
    create(APP, "--memory", "2g", "--memory-swap", "2g", "--cpus", "2", "--pids-limit", "512",
           "--read-only", "--cap-drop", "ALL", "--user", "1000:1000", "--env-file", str(ROOT / "app.env"),
           "--tmpfs", "/tmp:rw,nosuid,nodev,noexec,size=128m,uid=1000,gid=1000,mode=1777",
           "--mount", f"type=bind,src={config},dst=/app/config,readonly",
           "--mount", f"type=bind,src={market},dst=/canary/marketplace,readonly",
           "--mount", f"type=bind,src={ROOT / 'pki'},dst=/canary/pki,readonly",
           "--mount", f"type=bind,src={ROOT / 'data'},dst=/data",
           "--publish", "127.0.0.1:28080:8080", "--entrypoint", "/app/WeKnora", app_id)
    create(UI, "--memory", "128m", "--memory-swap", "128m", "--cpus", "0.125", "--pids-limit", "64",
           "--env", "APP_HOST=" + APP, "--env", "APP_PORT=8080", "--publish", "127.0.0.1:28180:80", ui_id)
    print("isolated_personal_canary_created_loopback_only_no_production_changes")


def mock():
    assert pwd.getpwuid(os.geteuid()).pw_name == "weknora-sandbox"
    assert os.environ["DOCKER_HOST"] == "unix:///run/user/1001/weknora-docker.sock"
    state = json.loads((ROOT / "state.json").read_text())
    assert state["network"] == NET and state["label"] == LABEL
    name = NET + "-mock"
    assert not docker("ps", "-aq", "--filter", "name=^/" + name + "$")
    script = SOURCE / "scripts/sws/personal-skill-mock-model.py"
    cid = docker("run", "-d", "--name", name, "--label", LABEL, "--network", NET,
                 "--memory", "128m", "--memory-swap", "128m", "--cpus", "0.125", "--pids-limit", "32",
                 "--read-only", "--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--user", "1000:1000",
                 "--mount", f"type=bind,src={script},dst=/fixture.py,readonly", "--entrypoint", "/usr/bin/python3",
                 state["app_image"], "-I", "/fixture.py")
    state["containers"][name] = cid
    (ROOT / "state.json").write_text(json.dumps(state, indent=2))
    print("isolated_protocol_fixture_created_no_host_port_or_real_model")


def update_ui(image):
    assert pwd.getpwuid(os.geteuid()).pw_name == "weknora-sandbox"
    assert os.environ["DOCKER_HOST"] == "unix:///run/user/1001/weknora-docker.sock"
    state = json.loads((ROOT / "state.json").read_text())
    actual = json.loads(docker("inspect", UI))[0]
    assert state["network"] == NET and state["label"] == LABEL
    assert actual["Id"] == state["containers"][UI] and actual["Config"]["Labels"]["weknora.personal.fixture"] == "app-canary-20261209"
    assert actual["Image"] == state["ui_image"]
    new_image = json.loads(docker("image", "inspect", image))[0]["Id"]
    if new_image == actual["Image"]:
        return
    # Only this stateless fixture UI is replaced; its prior image is retained.
    state.setdefault("ui_history", []).append({"image": actual["Image"], "container": actual["Id"]})
    (ROOT / "state.json").write_text(json.dumps(state, indent=2))
    docker("stop", "--timeout", "15", actual["Id"])
    docker("rm", actual["Id"])
    cid = docker("run", "-d", "--name", UI, "--label", LABEL, "--network", NET,
                 "--memory", "128m", "--memory-swap", "128m", "--cpus", "0.125", "--pids-limit", "64",
                 "--security-opt", "no-new-privileges", "--log-driver", "local", "--log-opt", "max-size=5m",
                 "--log-opt", "max-file=2", "--env", "APP_HOST=" + APP, "--env", "APP_PORT=8080",
                 "--publish", "127.0.0.1:28180:80", new_image)
    state["ui_image"], state["containers"][UI] = new_image, cid
    (ROOT / "state.json").write_text(json.dumps(state, indent=2))
    print("only_isolated_canary_stateless_ui_updated")


def reload_mock():
    assert pwd.getpwuid(os.geteuid()).pw_name == "weknora-sandbox"
    assert os.environ["DOCKER_HOST"] == "unix:///run/user/1001/weknora-docker.sock"
    state = json.loads((ROOT / "state.json").read_text())
    name = NET + "-mock"
    actual = json.loads(docker("inspect", name))[0]
    assert state["network"] == NET and state["label"] == LABEL
    assert actual["Id"] == state["containers"][name]
    assert actual["Config"]["Labels"]["weknora.personal.fixture"] == "app-canary-20261209"
    assert not actual["HostConfig"]["PortBindings"]
    docker("restart", "--time", "5", actual["Id"])
    print("only_isolated_fixed_protocol_mock_reloaded_no_real_model_changed")


def update_app(image):
    assert pwd.getpwuid(os.geteuid()).pw_name == "weknora-sandbox"
    assert os.environ["DOCKER_HOST"] == "unix:///run/user/1001/weknora-docker.sock"
    state = json.loads((ROOT / "state.json").read_text())
    actual = json.loads(docker("inspect", APP))[0]
    assert state["network"] == NET and state["label"] == LABEL
    assert actual["Id"] == state["containers"][APP]
    assert actual["Config"]["Labels"]["weknora.personal.fixture"] == "app-canary-20261209"
    assert actual["Image"] == state["app_image"]
    assert not actual["HostConfig"]["Privileged"]
    assert actual["HostConfig"]["PortBindings"]["8080/tcp"] == [{"HostIp": "127.0.0.1", "HostPort": "28080"}]
    # Only the scratch DB, never a network/production DSN. No task is stopped
    # by an update; unfinished fixture builds must finish/cancel normally first.
    database = docker("exec", PG, "/usr/lib/postgresql/18/bin/psql", "-h", "/tmp", "-U", "postgres",
                      "-d", "weknora_personal_canary", "-At", "-c", "SELECT current_database()")
    assert database == "weknora_personal_canary"
    outstanding = docker("exec", PG, "/usr/lib/postgresql/18/bin/psql", "-h", "/tmp", "-U", "postgres",
                         "-d", database, "-At", "-c", "SELECT (SELECT count(*) FROM personal_skill_build_leases WHERE task_id <> '') + "
                         "(SELECT count(*) FROM personal_skill_build_tasks WHERE status NOT IN ('ready','failed','cancelled'))")
    assert outstanding == "0", "canary has unfinished work; not replacing it"
    new_image = json.loads(docker("image", "inspect", image))[0]["Id"]
    if new_image == actual["Image"]:
        return
    state.setdefault("app_history", []).append({"image": actual["Image"], "container": actual["Id"]})
    (ROOT / "state.json").write_text(json.dumps(state, indent=2))
    docker("stop", "--timeout", "30", actual["Id"])
    docker("rm", actual["Id"])
    cid = docker("run", "-d", "--name", APP, "--label", LABEL, "--network", NET,
                 "--memory", "2g", "--memory-swap", "2g", "--cpus", "2", "--pids-limit", "512",
                 "--read-only", "--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--user", "1000:1000",
                 "--log-driver", "local", "--log-opt", "max-size=5m", "--log-opt", "max-file=2",
                 "--env-file", str(ROOT / "app.env"),
                 "--tmpfs", "/tmp:rw,nosuid,nodev,noexec,size=128m,uid=1000,gid=1000,mode=1777",
                 "--mount", f"type=bind,src={ROOT / 'config'},dst=/app/config,readonly",
                 "--mount", f"type=bind,src={ROOT / 'marketplace'},dst=/canary/marketplace,readonly",
                 "--mount", f"type=bind,src={ROOT / 'pki'},dst=/canary/pki,readonly",
                 "--mount", f"type=bind,src={ROOT / 'data'},dst=/data",
                 "--publish", "127.0.0.1:28080:8080", "--entrypoint", "/app/WeKnora", new_image)
    state["app_image"], state["containers"][APP] = new_image, cid
    (ROOT / "state.json").write_text(json.dumps(state, indent=2))
    import time
    import urllib.request
    for _ in range(60):
        try:
            with urllib.request.urlopen("http://127.0.0.1:28080/health", timeout=2) as response:
                if response.status == 200:
                    break
        except (OSError, TimeoutError):
            pass
        time.sleep(1)
    else:
        raise RuntimeError("candidate app not healthy; own fixture retained for diagnosis")
    ui = json.loads(docker("inspect", UI))[0]
    assert ui["Id"] == state["containers"][UI] and ui["Image"] == state["ui_image"]
    assert ui["Config"]["Labels"]["weknora.personal.fixture"] == "app-canary-20261209"
    docker("exec", UI, "nginx", "-s", "reload")  # Only this private UI's Docker DNS.
    print("only_isolated_canary_app_updated_database_redis_sessions_and_secrets_preserved")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("action", choices=["tls", "start", "mock", "reload-mock", "update-ui", "update-app"])
    parser.add_argument("--app-image")
    parser.add_argument("--ui-image")
    args = parser.parse_args()
    assert socket.gethostname() == "SN550-10"
    if args.action == "tls":
        tls()
    elif args.action == "mock":
        mock()
    elif args.action == "reload-mock":
        reload_mock()
    elif args.action == "update-ui":
        assert args.ui_image
        update_ui(args.ui_image)
    elif args.action == "update-app":
        assert args.app_image
        update_app(args.app_image)
    else:
        assert args.app_image and args.ui_image
        start(args.app_image, args.ui_image)
