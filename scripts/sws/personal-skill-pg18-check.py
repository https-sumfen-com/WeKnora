#!/usr/bin/env python3
"""Run the real PG18 migration gate in a private, bounded rootless fixture.

Run as weknora-sandbox on SN550-10. Never connects to a production database.
The only removable container is the exact fixture created by this invocation.
"""
import json
import os
from pathlib import Path
import pwd
import socket
import subprocess
import time

IMAGE = "172.16.1.122/infra/spilo-18-paradedb@sha256:2f800cb4040f2cb040eec544a6dfdbc8537f8ff2e9d314859346db546857c6f7"
NAME = "weknora-personal-pg18-check-20261209"
LABEL = "weknora.personal.fixture=pg18-20261209"
SOURCE = Path("/data/weknora-rootless/personal-install-20261208")
SDK = "weknora-personal-app-build-20261208"
SOCKET = "/tmp/weknora-personal-db-18"
DB = "weknora_personal_bundle_test"


def docker(*args, data=None, capture=False):
    result = subprocess.run(["docker", *args], input=data, text=True,
                            capture_output=capture, check=True)
    return result.stdout if capture else None


def main():
    assert socket.gethostname() == "SN550-10"
    assert pwd.getpwuid(os.geteuid()).pw_name == "weknora-sandbox"
    assert os.environ["DOCKER_HOST"] == "unix:///run/user/1001/weknora-docker.sock"
    assert SOURCE.is_dir() and SOURCE.resolve() == SOURCE
    assert not docker("ps", "-aq", "--filter", "name=^/" + NAME + "$", capture=True).strip()
    sdk = json.loads(docker("inspect", SDK, capture=True))[0]
    assert sdk["State"]["Running"] and sdk["HostConfig"]["Memory"] == 6 << 30
    sockets = SOURCE / ".personal-probe-bin" / "pg18-socket-20261209"
    sockets.mkdir(mode=0o777, exist_ok=True)  # Contained by the private 0700 SDK parent.
    sockets.chmod(0o777)
    cid = docker("run", "-d", "--name", NAME, "--label", LABEL,
                 "--network", "none", "--memory", "1g", "--memory-swap", "1g",
                 "--cpus", "0.5", "--pids-limit", "128", "--read-only",
                 "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
                 "--user", "101:103", "--tmpfs", "/pgdata:rw,nosuid,nodev,noexec,size=512m,uid=101,gid=103,mode=0700",
                 "--tmpfs", "/tmp:rw,nosuid,nodev,noexec,size=32m,mode=1777",
                 "--mount", f"type=bind,src={sockets},dst={SOCKET}",
                 "--mount", f"type=bind,src={SOURCE},dst=/fixture,readonly",
                 "--entrypoint", "/bin/sh", IMAGE, "-ec",
                 """/usr/lib/postgresql/18/bin/initdb -D /pgdata --no-locale -E UTF8 --auth-local=trust --auth-host=reject >/tmp/initdb.log
exec /usr/lib/postgresql/18/bin/postgres -D /pgdata -k /tmp/weknora-personal-db-18 -c listen_addresses='' -c shared_buffers=64MB -c max_connections=12""",
                 capture=True).strip()
    try:
        ready = False
        for _ in range(30):
            check = subprocess.run(["docker", "exec", "--user", "101:103", cid,
                                    "/usr/lib/postgresql/18/bin/pg_isready", "-h", SOCKET],
                                   capture_output=True)
            if check.returncode == 0:
                ready = True
                break
            time.sleep(1)
        assert ready, "isolated PostgreSQL did not become ready"
        docker("exec", "--user", "101:103", cid, "/usr/lib/postgresql/18/bin/psql", "-h", SOCKET,
               "-d", "postgres", "-v", "ON_ERROR_STOP=1", "-c", f"CREATE DATABASE {DB}")
        docker("exec", "--user", "0", "-w", "/fixture", cid,
               "/usr/lib/postgresql/18/bin/psql", "-h", SOCKET, "-U", "postgres", "-d", DB,
               "-f", "scripts/sws/test-personal-bundle-migration.sql")
        # The SDK and server share only this private fixture's Unix socket.
        docker("exec", SDK, "/bin/sh", "-ec",
               "if [ -e \"$1\" ] || [ -L \"$1\" ]; then "
               "[ \"$(readlink \"$1\")\" = \"$2\" ]; else ln -s \"$2\" \"$1\"; fi",
               "sh", SOCKET, "/src/.personal-probe-bin/pg18-socket-20261209")
        docker("exec", "-w", "/src", "-e", "CGO_ENABLED=1", "-e", "GOMAXPROCS=2", "-e", "GOPROXY=off",
               "-e", f"WEKNORA_TEST_PERSONAL_PG_DSN=host={SOCKET} user=postgres dbname={DB} sslmode=disable",
               SDK, "/usr/local/go/bin/go", "test", "-p=1", "./internal/application/repository",
               "-run", "^TestPersonalSkillPostgresRealMigrationAndConcurrentClaims$", "-count=1", "-v")
        print("personal_bundle_pg18_migration_concurrency_and_downgrade_guard_passed", flush=True)
    finally:
        actual = json.loads(docker("inspect", cid, capture=True))[0]
        assert actual["Name"] == "/" + NAME
        assert actual["Config"]["Labels"]["weknora.personal.fixture"] == "pg18-20261209"
        docker("stop", "--timeout", "15", cid)
        docker("rm", cid)


if __name__ == "__main__":
    main()
