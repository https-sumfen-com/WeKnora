"""Controller-owned restoration only; never executes package files.

Runs as uid 0 without capabilities. User shell/file/PTY calls in these NEW
containers are uid 1000. The root-owned private receipt is an optimization,
never authorization: the controller rechecks the live account/session grant.
"""
import fcntl
import hashlib
import json
import os
import pathlib
import shutil
import stat
import sys
import tarfile
import tempfile

ROOT = "/opt/weknora/tenant/skills"
CONTROL = "/run/weknora-personal"
mode, name, version, expected_hash, size = sys.argv[1:]
size = int(size)
if mode not in ("check", "restore") or not name or "/" in name or "\\" in name or name in (".", ".."):
    raise ValueError("invalid restoration identity")
for directory in (ROOT, CONTROL):
    info = os.lstat(directory)
    if not stat.S_ISDIR(info.st_mode) or info.st_uid != 0 or info.st_mode & 0o022:
        raise ValueError("unsafe restoration root")
target = os.path.join(ROOT, name)
receipt = os.path.join(CONTROL, name + ".json")
identity = {"version": version, "sha256": expected_hash}


def ready():
    if not os.path.lexists(receipt):
        if os.path.lexists(target):
            raise ValueError("unconfirmed restoration; start a new session")
        return False
    with open(receipt, "r", encoding="utf-8") as handle:
        previous = json.load(handle)
    info = os.lstat(target)
    if previous != identity or not stat.S_ISDIR(info.st_mode) or info.st_uid != 0:
        raise ValueError("a different version is fixed in this session")
    return True


class DigestInput:
    def __init__(self):
        self.count = 0
        self.hash = hashlib.sha256()

    def read(self, amount=-1):
        # tarfile stream mode only needs read(), and never owns stdin.
        body = sys.stdin.buffer.read(min(amount, 65536) if amount >= 0 else 65536)
        self.count += len(body)
        if self.count > size or self.count > 512 * 1024 * 1024:
            raise ValueError("archive byte budget exceeded")
        self.hash.update(body)
        return body


def relative(value):
    p = pathlib.PurePosixPath(value)
    if not value or value.startswith("/") or "\\" in value or ":" in value or str(p) != value or any(x in ("", ".", "..") for x in value.split("/")):
        raise ValueError("invalid archive path")
    return p.parts


with open(os.path.join(CONTROL, "restore.lock"), "a+b") as lock:
    fcntl.flock(lock, fcntl.LOCK_EX)
    if mode == "check":
        print("ready" if ready() else "missing")
        sys.exit(0)
    stream = DigestInput()
    if ready():
        while stream.read(65536):
            pass
        if stream.count != size or stream.hash.hexdigest() != expected_hash:
            raise ValueError("artifact checksum mismatch")
        sys.exit(0)
    temporary = tempfile.mkdtemp(prefix=".prepare-", dir=ROOT)
    try:
        links = []
        seen = set()
        total = 0
        with tarfile.open(fileobj=stream, mode="r|") as archive:
            for member in archive:
                parts = relative(member.name.rstrip("/") if member.isdir() else member.name)
                key = "/".join(parts).casefold()
                if key in seen or len(seen) >= 100000:
                    raise ValueError("duplicate or excessive archive entries")
                seen.add(key)
                destination = os.path.join(temporary, *parts)
                os.makedirs(os.path.dirname(destination), mode=0o700, exist_ok=True)
                # No links are created until all regular files are finished.
                if member.isdir():
                    os.makedirs(destination, mode=0o700, exist_ok=True)
                elif member.isfile():
                    total += member.size
                    if member.size < 0 or member.size > 256 * 1024 * 1024 or total > 512 * 1024 * 1024:
                        raise ValueError("expanded artifact budget exceeded")
                    flags = os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW
                    with os.fdopen(os.open(destination, flags, 0o600), "wb") as out:
                        source = archive.extractfile(member)
                        copied = 0
                        while True:
                            block = source.read(65536)
                            if not block:
                                break
                            copied += len(block)
                            if copied > member.size:
                                raise ValueError("archive size mismatch")
                            out.write(block)
                        if copied != member.size:
                            raise ValueError("incomplete archive file")
                    os.chmod(destination, 0o755 if member.mode & 0o111 else 0o644)
                elif member.issym():
                    if os.path.isabs(member.linkname) or "\\" in member.linkname or not member.linkname:
                        raise ValueError("external artifact link")
                    links.append((destination, member.linkname))
                else:
                    raise ValueError("unsupported archive member")
        while stream.read(65536):
            pass
        if stream.count != size or stream.hash.hexdigest() != expected_hash or not os.path.isfile(os.path.join(temporary, "SKILL.md")):
            raise ValueError("artifact checksum or entry point mismatch")
        for destination, link in links:
            os.symlink(link, destination)
        for destination, _ in links:
            resolved = os.path.realpath(destination, strict=True)
            if os.path.commonpath((temporary, resolved)) != temporary:
                raise ValueError("artifact link leaves skill directory")
        for directory, _, _ in os.walk(temporary, followlinks=False):
            os.chmod(directory, 0o755)
        os.rename(temporary, target)
        temporary = None
        with open(receipt, "x", encoding="utf-8") as handle:
            json.dump(identity, handle)
            handle.flush()
            os.fsync(handle.fileno())
    finally:
        if temporary is not None:
            shutil.rmtree(temporary)
