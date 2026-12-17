"""Trusted, bounded sdist planner/builder; NEVER execute plan mode with skills.

Only direct registry requirements whose selected release lacks a compatible
wheel are bootstrapped. Build-only dependencies must have wheels. Transitive
source-only/dynamic/system dependencies fail explicitly rather than opening
network access or running a build hook in the download environment.
"""
import email.parser
import hashlib
import json
from pathlib import Path, PurePosixPath
import re
import shutil
import subprocess
import sys
import tarfile
import tempfile
import tomllib
import urllib.parse
import urllib.request

from pip._vendor.packaging.requirements import Requirement
from pip._vendor.packaging.specifiers import SpecifierSet
from pip._vendor.packaging.tags import sys_tags
from pip._vendor.packaging.utils import canonicalize_name, parse_sdist_filename, parse_wheel_filename
from pip._vendor.packaging.version import Version

BASE = "http://127.0.0.1:8080"
WORK = Path("/workspace")


class SourceError(Exception):
    pass


def require(condition):
    if not condition:
        raise SourceError("unsupported or invalid Python source dependency")


def requirement(value):
    require(isinstance(value, str) and len(value) <= 2048)
    result = Requirement(value)
    require(result.url is None and len(result.name) <= 214)
    require(re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9._-]*", result.name))
    return result


def lines(name):
    file = WORK / "python" / name
    if not file.exists():
        return []
    require(file.stat().st_size <= 1 << 20)
    result = []
    for line in file.read_text().splitlines():
        if line.strip():
            # The controller already flattened and validated includes/options.
            parts = line.split(" --hash=")
            req = requirement(parts[0].strip())
            if req.marker is None or req.marker.evaluate():
                result.append((req, len(parts) > 1))
    require(len(result) <= 256)
    return result


def get(route, limit):
    require(isinstance(route, str) and route.startswith("/pypi/") and len(route) <= 2048)
    with urllib.request.urlopen(BASE + route, timeout=180) as response:
        data = response.read(limit + 1)
        require(len(data) <= limit)
        return data


def candidates(req, constraints):
    spec = SpecifierSet(",".join([str(req.specifier)] + [str(r.specifier) for r in constraints]))
    document = json.loads(get("/pypi/simple/" + canonicalize_name(req.name) + "/", 8 << 20))
    files = document.get("files")
    require(isinstance(files, list) and len(files) <= 100000)
    tags = set(sys_tags())
    choices = {}
    for entry in files:
        require(isinstance(entry, dict))
        filename = entry.get("filename", "")
        if not isinstance(filename, str) or entry.get("yanked"):
            continue
        python = entry.get("requires-python")
        if python and not SpecifierSet(python).contains(".".join(map(str, sys.version_info[:3]))):
            continue
        try:
            if filename.endswith(".whl"):
                name, version, _, wheel_tags = parse_wheel_filename(filename)
                kind = "wheel" if tags.intersection(wheel_tags) else "incompatible"
            elif filename.endswith((".tar.gz", ".zip")):
                name, version = parse_sdist_filename(filename)
                kind = "source" if filename.endswith(".tar.gz") else "unsupported"
            else:
                continue
        except ValueError:
            continue
        if name != canonicalize_name(req.name) or kind == "incompatible":
            continue
        choices.setdefault(version, []).append((kind, entry))
    versions = list(spec.filter(choices))
    require(versions)
    version = max(versions)
    options = choices[version]
    if any(kind == "wheel" for kind, _ in options):
        return None
    sources = [entry for kind, entry in options if kind == "source"]
    require(len(sources) == 1)
    return version, sources[0]


def safe_archive(file, expected_name, expected_version, destination=None):
    """Validate every entry before extraction; no links/devices/aliases."""
    root = None
    entries = {}
    metadata = {}
    total = 0
    with tarfile.open(file, "r:gz") as archive:
        for index, member in enumerate(archive):
            require(index < 20000)
            name = member.name.rstrip("/") if member.isdir() else member.name
            parts = PurePosixPath(name).parts
            require(name and len(name) <= 1024 and not name.startswith("/") and "\\" not in name and ":" not in name)
            require(PurePosixPath(name).as_posix() == name and all(p not in (".", "..") and len(p) <= 255 for p in parts))
            require(not any(ord(c) < 32 or ord(c) == 127 for c in name))
            require(member.isdir() or member.isfile())
            require(not member.linkname and not member.issparse())
            require(0 <= member.size <= 32 << 20)
            total += member.size
            require(total <= 128 << 20)
            key = name.casefold()
            require(key not in entries)
            entries[key] = member.isdir()
            root = root or parts[0]
            require(parts[0] == root and (len(parts) > 1 or member.isdir()))
            if name in (root + "/pyproject.toml", root + "/PKG-INFO"):
                require(member.isfile() and member.size <= 256 << 10)
                with archive.extractfile(member) as stream:
                    metadata[name.rsplit("/", 1)[1]] = stream.read()
        for name in entries:
            for parent in PurePosixPath(name).parents:
                require(entries.get(parent.as_posix(), True))
        require("PKG-INFO" in metadata)
        info = email.parser.BytesParser().parsebytes(metadata["PKG-INFO"])
        require(canonicalize_name(info.get("Name", "")) == canonicalize_name(expected_name))
        require(Version(info.get("Version", "")) == Version(expected_version))
        if destination is not None:
            # Python 3.12 in the digest-pinned base. Never use fully_trusted.
            archive.extractall(destination, filter="data")
    requires = ["setuptools>=40.8.0", "wheel"]
    if "pyproject.toml" in metadata:
        document = tomllib.loads(metadata["pyproject.toml"].decode("utf-8"))
        system = document.get("build-system")
        if system is not None:
            require(isinstance(system, dict) and "backend-path" not in system)
            requires = system.get("requires")
            require(isinstance(requires, list) and 0 < len(requires) <= 64)
            for value in requires:
                requirement(value)  # Never forward URLs, VCS or local paths.
            requires = requires + ["wheel"]
    return root, requires


def pip(*args):
    result = subprocess.run([sys.executable, "-I", "-m", "pip", *args],
                            stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    require(result.returncode == 0)


def plan():
    requests = lines("requirements.txt")
    constraints = {}
    for req, _ in lines("constraints.txt"):
        constraints.setdefault(canonicalize_name(req.name), []).append(req)
    result = {"format": 1, "sources": []}
    chosen = {}
    for req, has_hash in requests:
        name = canonicalize_name(req.name)
        related = [r for r, _ in requests if canonicalize_name(r.name) == name]
        candidate = candidates(req, constraints.get(name, []) + related)
        if candidate is None:
            continue
        # A source hash cannot be silently reinterpreted as its built-wheel
        # hash. Hash-locked source bootstraps are explicitly unsupported.
        require(not has_hash and not any(h for _, h in requests))
        version, entry = candidate
        require(len(result["sources"]) < 8)
        if name in chosen:
            require(chosen[name] == str(version))
            continue
        chosen[name] = str(version)
        digest = entry.get("hashes", {}).get("sha256", "")
        require(isinstance(digest, str) and re.fullmatch(r"[a-f0-9]{64}", digest))
        url = urllib.parse.urlsplit(entry.get("url", ""))
        require(url.scheme == "http" and url.netloc == "127.0.0.1:8080" and not url.query)
        require(url.path.startswith("/pypi/files/packages/"))
        sources = WORK / "python-sources"
        sources.mkdir(exist_ok=True)
        file = sources / (digest + ".tar.gz")
        # Download bytes only, never pip metadata hooks in this environment.
        data = get(url.path, 64 << 20)
        require(hashlib.sha256(data).hexdigest() == digest)
        with file.open("xb") as output:
            output.write(data)
        _, requires = safe_archive(file, name, str(version))
        result["sources"].append({"name": name, "version": str(version), "sha256": digest, "build_requires": requires})
    if result["sources"]:
        (WORK / "build-wheels").mkdir()
        requires = sorted({value for source in result["sources"] for value in source["build_requires"]})
        declarations = WORK / "python" / "build-requirements.txt"
        declarations.write_text("\n".join(requires) + "\n")
        pip("download", "--only-binary=:all:", "--dest", str(WORK / "build-wheels"),
            "--index-url", BASE + "/pypi/simple/", "--trusted-host", "127.0.0.1", "-r", str(declarations))
        declarations.unlink()
        (WORK / "python" / "source-plan.json").write_text(json.dumps(result))
    print(json.dumps(result), flush=True)


def build():
    file = WORK / "python" / "source-plan.json"
    require(file.stat().st_size <= 256 << 10)
    plan = json.loads(file.read_text())
    require(plan.get("format") == 1 and 0 < len(plan.get("sources", [])) <= 8)
    (WORK / "wheels").mkdir(exist_ok=True)
    for source in plan["sources"]:
        digest = source["sha256"]
        require(re.fullmatch(r"[a-f0-9]{64}", digest))
        archive = WORK / "python-sources" / (digest + ".tar.gz")
        require(archive.is_file() and archive.stat().st_size <= 64 << 20)
        with archive.open("rb") as stream:
            require(hashlib.file_digest(stream, "sha256").hexdigest() == digest)
        # This entire container has network=none and no helper/control keys.
        # It has only dependency sources, not the skill or reference inputs.
        with tempfile.TemporaryDirectory(prefix="weknora-sdist-") as temporary:
            root, _ = safe_archive(archive, source["name"], source["version"], temporary)
            pip("wheel", "--no-index", "--find-links", str(WORK / "build-wheels"), "--no-deps",
                "--wheel-dir", str(WORK / "wheels"), str(Path(temporary) / root))
    # Export nothing except bounded wheel files. Unrecognized leftovers cause
    # the controller normalizer to reject the whole result.
    for name in ("python", "python-sources", "build-wheels"):
        shutil.rmtree(WORK / name)


if __name__ == "__main__":
    try:
        require(len(sys.argv) == 2 and sys.argv[1] in ("plan", "build"))
        plan() if sys.argv[1] == "plan" else build()
    except Exception:
        print("Python source dependency is unsupported, unavailable or failed offline validation", file=sys.stderr)
        sys.exit(2)
