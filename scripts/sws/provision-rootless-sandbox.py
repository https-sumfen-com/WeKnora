#!/usr/bin/env python3
"""Provision only the dedicated SN550-10 sandbox user/daemon; run with sudo.

Never calls the rootful Docker API or changes its configuration/context.
The caller must first verify the host and preserve the rootful baseline.
"""
import hashlib
import os
from pathlib import Path
import pwd
import socket
import subprocess
import tarfile


def run(*args):
    return subprocess.run(args, check=True, text=True, capture_output=True).stdout.strip()


def create(path, text, mode=0o600, owner=None):
    path = Path(path)
    if path.exists():
        raise RuntimeError(f"Refusing to overwrite {path}")
    path.write_text(text, encoding="utf-8")
    path.chmod(mode)
    if owner is not None:
        os.chown(path, owner.pw_uid, owner.pw_gid)


def main():
    assert os.geteuid() == 0 and socket.gethostname() == "SN550-10"
    account = "weknora-sandbox"
    root = Path("/data/weknora-rootless")
    archive = Path("/home/dev/weknora-sandbox-ops/20261208-rootless/docker-rootless-extras-29.3.1.tgz")
    assert hashlib.sha256(archive.read_bytes()).hexdigest() == "63da589dc7fbbe252bbd70265f576a12c3372bbc47d8d21bcffd0ff7994fcce5"
    assert not root.exists(), "Provisioning is deliberately non-overwriting"
    try:
        pwd.getpwnam(account)
    except KeyError:
        pass
    else:
        raise RuntimeError("Account already exists")
    run("useradd", "--create-home", "--home-dir", str(root), "--shell", "/usr/sbin/nologin", account)
    owner = pwd.getpwnam(account)
    root.chmod(0o700)
    for filename in ["/etc/subuid", "/etc/subgid"]:
        assert any(line.startswith(account + ":") for line in Path(filename).read_text().splitlines()), filename
    for relative in ["bin", "tls", ".config", ".config/systemd", ".config/systemd/user", "data", "exec"]:
        directory = root / relative
        directory.mkdir(mode=0o700)
        os.chown(directory, owner.pw_uid, owner.pw_gid)
    with tarfile.open(archive) as tar:
        for name in ["dockerd-rootless.sh", "rootlesskit"]:
            member = tar.getmember("docker-rootless-extras/" + name)
            assert member.isfile()
            file = root / "bin" / name
            file.write_bytes(tar.extractfile(member).read())
            file.chmod(0o700)
            os.chown(file, owner.pw_uid, owner.pw_gid)
    dropin = Path(f"/etc/systemd/system/user@{owner.pw_uid}.service.d")
    dropin.mkdir(mode=0o755)
    create(dropin / "90-weknora-sandbox.conf", "[Service]\nDelegate=cpu cpuset io memory pids\nCPUQuota=800%\nMemoryMax=16G\nTasksMax=4096\n", 0o644)
    create(root / ".config/systemd/user/weknora-sandbox.service", f"""[Unit]
Description=Independent WeKnora rootless sandbox Docker
After=default.target

[Service]
Environment=PATH={root}/bin:/usr/bin:/bin:/usr/sbin:/sbin
Environment=DOCKERD_ROOTLESS_ROOTLESSKIT_STATE_DIR=/run/user/{owner.pw_uid}/weknora-rootlesskit
Environment="DOCKERD_ROOTLESS_ROOTLESSKIT_FLAGS=-p 172.16.1.132:2376:2376/tcp"
ExecStart={root}/bin/dockerd-rootless.sh --host=unix:///run/user/{owner.pw_uid}/weknora-docker.sock --host=tcp://0.0.0.0:2376 --tlsverify --tlscacert={root}/tls/ca.pem --tlscert={root}/tls/server-cert.pem --tlskey={root}/tls/server-key.pem --data-root={root}/data --exec-root={root}/exec --pidfile=/run/user/{owner.pw_uid}/weknora-docker.pid --insecure-registry=172.16.1.122 --log-driver=local --log-opt=max-size=10m --log-opt=max-file=3
Restart=on-failure
RestartSec=5
TimeoutStartSec=90
TimeoutStopSec=90
Delegate=yes
KillMode=mixed

[Install]
WantedBy=default.target
""", owner=owner)
    tls = root / "tls"
    create(tls / "ca-ext.cnf", "[req]\ndistinguished_name=dn\nx509_extensions=ca\nprompt=no\n[dn]\nCN=WeKnora Sandbox Private CA\n[ca]\nbasicConstraints=critical,CA:TRUE,pathlen:0\nkeyUsage=critical,keyCertSign,cRLSign\nsubjectKeyIdentifier=hash\nauthorityKeyIdentifier=keyid:always\n", owner=owner)
    common_ext = "basicConstraints=critical,CA:FALSE\nkeyUsage=critical,digitalSignature,keyEncipherment\nsubjectKeyIdentifier=hash\nauthorityKeyIdentifier=keyid,issuer\n"
    create(tls / "server-ext.cnf", common_ext + "subjectAltName=IP:172.16.1.132,IP:127.0.0.1\nextendedKeyUsage=serverAuth\n", owner=owner)
    create(tls / "client-ext.cnf", common_ext + "extendedKeyUsage=clientAuth\n", owner=owner)
    run("openssl", "genrsa", "-out", str(tls / "ca-key.pem"), "4096")
    run("openssl", "req", "-new", "-x509", "-sha256", "-days", "365", "-key", str(tls / "ca-key.pem"), "-config", str(tls / "ca-ext.cnf"), "-out", str(tls / "ca.pem"))
    for role, subject in [("server", "SN550-10-weknora-sandbox"), ("client", "SR850-weknora-app")]:
        run("openssl", "genrsa", "-out", str(tls / f"{role}-key.pem"), "4096")
        run("openssl", "req", "-new", "-sha256", "-key", str(tls / f"{role}-key.pem"), "-subj", "/CN=" + subject, "-out", str(tls / f"{role}.csr"))
        run("openssl", "x509", "-req", "-sha256", "-days", "90", "-in", str(tls / f"{role}.csr"), "-CA", str(tls / "ca.pem"), "-CAkey", str(tls / "ca-key.pem"), "-CAcreateserial", "-extfile", str(tls / f"{role}-ext.cnf"), "-out", str(tls / f"{role}-cert.pem"))
    run("openssl", "verify", "-x509_strict", "-CAfile", str(tls / "ca.pem"), str(tls / "server-cert.pem"), str(tls / "client-cert.pem"))
    for file in tls.iterdir():
        file.chmod(0o600)
        # CA signing key and client key are not readable by the sandbox daemon.
        if file.name not in {"ca-key.pem", "client-key.pem", "client-cert.pem"}:
            os.chown(file, owner.pw_uid, owner.pw_gid)
    run("systemctl", "daemon-reload")
    run("loginctl", "enable-linger", account)
    run("systemctl", "start", f"user@{owner.pw_uid}.service")
    def user_systemctl(*args):
        return run("runuser", "-u", account, "--", "env", f"XDG_RUNTIME_DIR=/run/user/{owner.pw_uid}", f"DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/{owner.pw_uid}/bus", "systemctl", "--user", *args)
    user_systemctl("daemon-reload")
    user_systemctl("enable", "--now", "weknora-sandbox.service")
    print("dedicated_user_uid", owner.pw_uid)
    print("rootless_service", user_systemctl("is-active", "weknora-sandbox.service"))
    print("budget", run("systemctl", "show", f"user@{owner.pw_uid}.service", "-p", "DelegateControllers", "-p", "MemoryMax", "-p", "CPUQuotaPerSecUSec", "-p", "TasksMax"))


if __name__ == "__main__":
    main()
