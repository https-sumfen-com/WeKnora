"""Parser tests only: no downloaded or fixture build code executes on the host."""
import hashlib
import importlib.util
import io
import json
from pathlib import Path
import tarfile
import tempfile
import unittest

SPEC = importlib.util.spec_from_file_location("trusted_sources", Path(__file__).with_name("python_sources.py"))
helper = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(helper)


def archive_bytes(extra=(), pyproject=None, metadata=b"Metadata-Version: 2.2\nName: example-source\nVersion: 1.0\n"):
    data = io.BytesIO()
    entries = [("example_source-1.0/PKG-INFO", metadata),
               ("example_source-1.0/setup.py", b"raise RuntimeError('MUST NOT EXECUTE IN PLANNER')")]
    if pyproject is not None:
        entries.append(("example_source-1.0/pyproject.toml", pyproject))
    entries.extend(extra)
    with tarfile.open(fileobj=data, mode="w:gz", format=tarfile.PAX_FORMAT) as archive:
        for name, body in entries:
            member = tarfile.TarInfo(name)
            if isinstance(body, tarfile.TarInfo):
                archive.addfile(body)
            else:
                member.size = len(body)
                archive.addfile(member, io.BytesIO(body))
    return data.getvalue()


class SourceParsingTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="weknora-source-parser-")
        self.root = Path(self.temp.name)
        self.original = helper.WORK, helper.get, helper.pip
        helper.WORK = self.root
        (self.root / "python").mkdir()

    def tearDown(self):
        helper.WORK, helper.get, helper.pip = self.original
        self.temp.cleanup()

    def parse(self, raw, destination=None):
        file = self.root / "dependency.tar.gz"
        file.write_bytes(raw)
        return helper.safe_archive(file, "example-source", "1.0", destination)

    def test_static_legacy_and_pep517_without_executing_setup(self):
        _, requires = self.parse(archive_bytes())
        self.assertIn("setuptools>=40.8.0", requires)
        _, requires = self.parse(archive_bytes(pyproject=b'[build-system]\nrequires=["hatchling>=1"]\nbuild-backend="hatchling.build"'))
        self.assertEqual(requires, ["hatchling>=1", "wheel"])

    def test_reject_links_devices_aliases_size_and_metadata_confusion(self):
        link = tarfile.TarInfo("example_source-1.0/link")
        link.type, link.linkname = tarfile.SYMTYPE, "/etc/passwd"
        device = tarfile.TarInfo("example_source-1.0/device")
        device.type = tarfile.CHRTYPE
        for extra in [
            [("../escape", b"x")], [("/escape", b"x")], [("other/file", b"x")],
            [("example_source-1.0/a/../alias", b"x")], [("example_source-1.0/x\\y", b"x")],
            [("link", link)], [("device", device)],
            [("example_source-1.0/a", b"x"), ("example_source-1.0/a/b", b"x")],
            [("example_source-1.0/SETUP.py", b"x")],
        ]:
            with self.subTest(extra=extra), self.assertRaises(Exception):
                self.parse(archive_bytes(extra=extra))
        with self.assertRaises(Exception):
            self.parse(archive_bytes(metadata=b"Name: other\nVersion: 1.0\n"))
        with self.assertRaises(Exception):
            self.parse(archive_bytes(metadata=b"Name: example-source\nVersion: 2.0\n"))

    def test_reject_external_and_in_tree_build_backend_dependencies(self):
        for requires in ['"setuptools @ https://example.invalid/a.whl"', '"./local"', '"git+https://example.invalid/a"']:
            with self.subTest(requires=requires), self.assertRaises(Exception):
                self.parse(archive_bytes(pyproject=('[build-system]\nrequires=[' + requires + ']').encode()))
        with self.assertRaises(Exception):
            self.parse(archive_bytes(pyproject=b'[build-system]\nrequires=["wheel"]\nbackend-path=["."]'))

    def test_select_sdist_download_static_build_requirements_only(self):
        raw = archive_bytes()
        digest = hashlib.sha256(raw).hexdigest()
        entry = {"filename": "example_source-1.0.tar.gz", "url": helper.BASE + "/pypi/files/packages/test/source.tar.gz", "hashes": {"sha256": digest}}
        helper.get = lambda route, limit: json.dumps({"files": [entry]}).encode() if "/simple/" in route else raw
        calls = []
        helper.pip = lambda *args: calls.append(args)
        (self.root / "python/requirements.txt").write_text("example-source==1.0\n")
        helper.plan()
        plan = json.loads((self.root / "python/source-plan.json").read_text())
        self.assertEqual(plan["sources"][0]["sha256"], digest)
        self.assertEqual(len(calls), 1)
        self.assertEqual(calls[0][0], "download")
        self.assertIn("--only-binary=:all:", calls[0])
        self.assertFalse((self.root / "python/build-requirements.txt").exists())

    def test_compatible_wheel_needs_no_source_hook(self):
        entry = {"filename": "example_source-1.0-py3-none-any.whl"}
        helper.get = lambda route, limit: json.dumps({"files": [entry]}).encode()
        result = helper.candidates(helper.requirement("example-source>=1"), [])
        self.assertIsNone(result)

    def test_constraints_and_wrong_hash_fail_closed(self):
        raw = archive_bytes()
        entry = {"filename": "example_source-1.0.tar.gz", "url": helper.BASE + "/pypi/files/packages/test/source.tar.gz", "hashes": {"sha256": "0" * 64}}
        helper.get = lambda route, limit: json.dumps({"files": [entry]}).encode() if "/simple/" in route else raw
        with self.assertRaises(Exception):
            helper.candidates(helper.requirement("example-source>=1"), [helper.requirement("example-source<1")])
        (self.root / "python/requirements.txt").write_text("example-source==1.0\n")
        with self.assertRaises(Exception):
            helper.plan()


if __name__ == "__main__":
    unittest.main()
