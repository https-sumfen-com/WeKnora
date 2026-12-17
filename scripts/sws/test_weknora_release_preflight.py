import copy
import json
from pathlib import Path
import runpy
import unittest
from unittest.mock import patch


script = runpy.run_path(str(Path(__file__).with_name("weknora-release-preflight.py")))
profile = json.loads(script["PROFILE"].read_text(encoding="utf-8"))
app_image = "172.16.1.122/weknora/weknora-app@sha256:" + "a" * 64
ui_image = "172.16.1.122/weknora/weknora-ui@sha256:" + "b" * 64
revision = "c" * 40


def job(app=True):
    name, task = ("weknora-app", "app") if app else ("weknora-frontend", "frontend")
    return {"ID": name, "JobModifyIndex": 433890, "TaskGroups": [{"Count": 1,
            "Volumes": {"weknora-config": {"Type": "host", "Source": "weknora-config"}},
            "Tasks": [{"Name": task, "Driver": "docker", "Config": {"image": "before"},
                       "Env": {"EXISTING_SETTING": "unchanged", "WEKNORA_PERSONAL_SKILL_INSTALL_ACCOUNTS": "existing"},
                       "VolumeMounts": [{"Volume": "weknora-config", "Destination": "/app/config", "ReadOnly": False}]}]}]}


class ReleasePreflightTests(unittest.TestCase):
    def test_recreated_job_reports_lost_mount_even_if_docker_is_enabled(self):
        original = job()
        _, _, task = script["job_task"](original)
        task["Env"].update(profile["app_env"])
        self.assertEqual(script["config_errors"](original, profile), ["缺少或不匹配的 weknora-config 只读 TLS 挂载"])

    def test_render_restores_mount_without_mutating_current_job_or_allowlist(self):
        original = job()
        before = copy.deepcopy(original)
        desired = script["render"](original, profile, app_image)
        self.assertEqual(original, before)
        self.assertEqual(desired["JobModifyIndex"], 433890)
        self.assertEqual(script["config_errors"](desired, profile), [])
        _, _, task = script["job_task"](desired)
        self.assertEqual(task["Env"]["EXISTING_SETTING"], "unchanged")
        self.assertEqual(task["Env"]["WEKNORA_PERSONAL_SKILL_INSTALL_ACCOUNTS"], "existing")
        self.assertEqual(script["render"](desired, profile, app_image), desired)

    def test_wrong_tls_mount_and_mutable_image_are_not_silently_accepted(self):
        original = job()
        _, _, task = script["job_task"](original)
        task["VolumeMounts"].append({**profile["tls_mount"], "ReadOnly": False})
        with self.assertRaisesRegex(ValueError, "冲突挂载"):
            script["render"](original, profile, app_image)
        with self.assertRaisesRegex(ValueError, "不可变 digest"):
            script["render"](job(), profile, "172.16.1.122/weknora/weknora-app:2026.12.17.1")

    def test_frontend_only_changes_image(self):
        original = job(app=False)
        expected = copy.deepcopy(original)
        script["job_task"](expected)[2]["Config"]["image"] = ui_image
        self.assertEqual(script["render"](original, profile, ui_image), expected)

    def test_tls_only_does_not_hide_missing_full_release_settings(self):
        candidate = script["render"](job(), profile, app_image)
        _, _, task = script["job_task"](candidate)
        del task["Env"]["WEKNORA_PERSONAL_SKILL_INSTALL_ENABLED"]
        self.assertEqual(script["config_errors"](candidate, profile, tls_only=True), [])
        self.assertTrue(script["config_errors"](candidate, profile))

    def test_build_uses_same_revision_and_no_runtime_secrets(self):
        registry = "172.16.1.122/weknora"
        app, ui = script["build_commands"]("2026.12.17.2", registry, revision)
        for command in (app, ui):
            self.assertIn("org.opencontainers.image.revision=" + revision, command)
            self.assertIn("linux/amd64", command)
            self.assertNotIn("--secret", command)
            self.assertNotIn("--push", command)
            self.assertNotIn(profile["app_env"]["WEKNORA_PLATFORM_SANDBOX_TLS_DIR"], command)
        self.assertIn("WITH_ANYDOC=1", app)
        self.assertIn("VITE_FRONTEND_COMMIT=" + revision, ui)
        self.assertIn(registry + "/weknora-app:2026.12.17.2", app)
        self.assertIn(registry + "/weknora-ui:2026.12.17.2", ui)
        with self.assertRaises(ValueError):
            script["build_commands"]("latest", registry, revision)

    def test_running_app_without_mount_is_rejected_before_file_probe(self):
        name = "app-579b1c75-80de-f4f3-cf7c-8d958659a5da"
        details = json.dumps([{"Name": "/" + name, "State": {"Running": True}, "Mounts": []}])
        fn = script["check_runtime"]
        with patch.dict(fn.__globals__, {"docker": lambda *args: details}):
            with self.assertRaisesRegex(ValueError, "实际容器缺少只读 TLS 挂载"):
                fn(name, profile)

    def test_image_generation_checks_migration_and_provenance(self):
        def metadata(ref, rev=revision):
            return json.dumps([{"RepoDigests": [ref], "Os": "linux", "Architecture": "amd64",
                                "Config": {"Labels": {"org.opencontainers.image.revision": rev}}}])

        fn = script["check_images"]
        for output, error in (([metadata(app_image), metadata(ui_image), "000137_personal_marketplace.up.sql\n"], "138"),
                              ([metadata(app_image, "unknown")], "revision"),
                              ([metadata(app_image), metadata(ui_image), "000139_future.up.sql\n000138_personal_skill_bundles.up.sql\n"], "138")):
            with self.subTest(error=error), patch.dict(fn.__globals__, {"docker": lambda *args: output.pop(0)}):
                with self.assertRaisesRegex(ValueError, error):
                    fn(app_image, ui_image, revision, 138)
        valid = iter([metadata(app_image), metadata(ui_image), "000138_personal_skill_bundles.up.sql\n", ""])
        with patch.dict(fn.__globals__, {"docker": lambda *args: next(valid)}):
            fn(app_image, ui_image, revision, 138)


if __name__ == "__main__":
    unittest.main()
