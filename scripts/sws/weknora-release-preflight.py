#!/usr/bin/env python3
"""Render/check SWS Job configuration; never submit a Nomad Job."""
import argparse
import copy
import json
import os
from pathlib import Path
import posixpath
import re
import stat
import subprocess
import sys
import tarfile
import tempfile
import urllib.request


ROOT = Path(__file__).resolve().parents[2]
PROFILE = ROOT / "deploy/sws/weknora-sandbox.json"
NOMAD = "http://172.16.1.124:4646"
REGISTRIES = ("172.16.1.122/weknora", "registry.cn-shenzhen.aliyuncs.com/sf-work")
DIGEST = re.compile(r"sha256:[0-9a-f]{64}\Z")
APP, UI = "weknora-app", "weknora-frontend"
TLS_ENV = "WEKNORA_PLATFORM_SANDBOX_TLS_DIR"
DOCKER_ENV = "WEKNORA_SANDBOX_DOCKER_ENABLED"


def require(condition, message):
    if not condition:
        raise ValueError(message)


def job_task(job):
    name = job.get("ID")
    require(name in (APP, UI), "只支持 weknora-app 和 weknora-frontend")
    require(job.get("Namespace", "default") in ("", "default"), "非生物所默认命名空间")
    groups = job.get("TaskGroups") or []
    require(len(groups) == 1, "预期只有一个任务组；请核对 Job 拓扑")
    group = groups[0]
    tasks = group.get("Tasks") or []
    expected_task = "app" if name == APP else "frontend"
    require(group.get("Count") == 1 and len(tasks) == 1 and tasks[0].get("Name") == expected_task
            and tasks[0].get("Driver") == "docker", "Job 不是预期的单实例 Docker 任务")
    return name, group, tasks[0]


def require_image(ref, name):
    repo = "weknora-app" if name == APP else "weknora-ui"
    prefix, sep, digest = ref.partition("@")
    require(sep and DIGEST.fullmatch(digest) and prefix in {f"{reg}/{repo}" for reg in REGISTRIES},
            f"{name} 必须使用生物所 Harbor 或 sf-work 对应镜像的不可变 digest")


def check_volume(group, task, profile):
    name = profile["tls_mount"]["Volume"]
    definition = (group.get("Volumes") or {}).get(name, {})
    require(definition.get("Type") == "host" and definition.get("Source") == name,
            "缺少预期的 weknora-config 宿主机卷")
    matches = [m for m in task.get("VolumeMounts") or [] if m.get("Destination") == "/app/config"]
    require(len(matches) == 1 and matches[0].get("Volume") == name and matches[0].get("ReadOnly") is False,
            "必须保留 weknora-config 到 /app/config 的原有读写挂载")


def app_env(profile, tls_only):
    env = profile["app_env"]
    return {k: env[k] for k in (DOCKER_ENV, TLS_ENV)} if tls_only else env


def config_errors(job, profile, tls_only=False):
    name, group, task = job_task(job)
    if name == UI:
        require(not any(m.get("Destination", "").startswith("/run/weknora-platform-sandbox")
                        for m in task.get("VolumeMounts") or []), "前端不得挂载平台 TLS")
        return []
    check_volume(group, task, profile)
    expected = profile["tls_mount"]
    matches = [m for m in task.get("VolumeMounts") or [] if m.get("Destination") == expected["Destination"]]
    errors = []
    if len(matches) != 1 or any(matches[0].get(k) != v for k, v in expected.items()):
        errors.append("缺少或不匹配的 weknora-config 只读 TLS 挂载")
    env = task.get("Env") or {}
    errors.extend(f"缺少或不匹配的变量：{key}" for key, value in app_env(profile, tls_only).items()
                  if env.get(key) != value)
    return errors


def render(job, profile, image):
    desired = copy.deepcopy(job)
    name, group, task = job_task(desired)
    require_image(image, name)
    task["Config"]["image"] = image
    if name == APP:
        check_volume(group, task, profile)
        mount = profile["tls_mount"]
        mounts = task["VolumeMounts"]
        matches = [m for m in mounts if m.get("Destination") == mount["Destination"]]
        require(not matches or (len(matches) == 1 and all(matches[0].get(k) == v for k, v in mount.items())),
                "TLS 目标存在冲突挂载；停止并核对，不覆盖")
        if not matches:
            mounts.append(copy.deepcopy(mount))
        if task.get("Env") is None:
            task["Env"] = {}
        # 只补部署约定，不加/清安装白名单，保留运维侧的访问范围。
        task["Env"].update(profile["app_env"])
    require(not config_errors(desired, profile), "渲染后沙箱配置校验失败")
    return desired


def save_private(path, value):
    parent = path.parent
    require(os.name == "posix" and parent.is_dir() and not parent.is_symlink(),
            "请在 SR850 的受限 Linux 运维目录生成 Job JSON")
    info = parent.stat()
    require(info.st_uid == os.geteuid() and stat.S_IMODE(info.st_mode) & 0o077 == 0,
            "输出目录须属于当前运维用户且仅该用户可访问（0700）")
    require(not path.resolve().is_relative_to(ROOT), "不得把含生产配置的 Job JSON 写入代码仓库")
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, "w", encoding="utf-8") as file:
        json.dump(value, file, ensure_ascii=False, indent=2)


def docker(*args):
    result = subprocess.run(["docker", *args], capture_output=True, text=True, timeout=60)
    require(result.returncode == 0, "镜像检查失败：本机须按 digest 拉取镜像，且有 Docker 检查权限")
    return result.stdout


def build_commands(tag, registry, revision):
    require(re.fullmatch(r"[0-9a-f]{40}", revision), "请提供完整 Git 提交 SHA")
    require(registry in REGISTRIES, "请选择生物所 Harbor 或 sf-work 镜像项目")
    require(re.fullmatch(r"v?[0-9][0-9A-Za-z._-]{0,127}", tag), "请提供具体版本标签，不使用 latest")
    label = "org.opencontainers.image.revision=" + revision
    common = ["docker", "build", "--platform", "linux/amd64", "--label", label]
    return [
        common + ["--file", "docker/Dockerfile.app", "--build-arg", "WITH_ANYDOC=1",
                  "--build-arg", f"VERSION_ARG={tag}", "--build-arg", f"COMMIT_ID_ARG={revision}",
                  "--tag", f"{registry}/weknora-app:{tag}", "."],
        common + ["--file", "frontend/Dockerfile", "--build-arg", f"VITE_FRONTEND_COMMIT={revision}",
                  "--tag", f"{registry}/weknora-ui:{tag}", "frontend"],
    ]


def build_images(tag, registry, revision, migration):
    require(sys.version_info >= (3, 12), "构建入口需要 Python 3.12+；发布预检不受此限制")
    commands = build_commands(tag, registry, revision)
    with tempfile.TemporaryDirectory(prefix="weknora-sws-build-") as work:
        archive = Path(work) / "source.tar"
        source = Path(work) / "source"
        source.mkdir()
        # Only Git objects from the selected revision enter the build contexts.
        # Credentials, local patches and production Job backups stay outside.
        res = subprocess.run(["git", "archive", "--format=tar", "--output", str(archive), revision],
                             cwd=ROOT, capture_output=True, timeout=120)
        require(res.returncode == 0, "无法归档指定 Git 提交；请先拉取该提交")
        with tarfile.open(archive) as data:
            for member in data.getmembers():
                name = posixpath.basename(member.name).lower()
                require(not name.endswith((".pem", ".key", ".crt", ".pfx", ".p12"))
                        and not (name == ".env" or (name.startswith(".env.") and not name.endswith(".example"))),
                        "源码归档包含凭据类文件，已阻止构建")
            data.extractall(source, filter="data")
        archive.unlink()
        migrations = source / "migrations" / "versioned"
        numbers = [int(m.group(1)) for f in migrations.glob("*.up.sql")
                   if (m := re.fullmatch(r"([0-9]+)_.+\.up\.sql", f.name))]
        require(numbers and max(numbers) == migration and
                (migrations / "000138_personal_skill_bundles.up.sql").is_file() and
                (source / "cmd/skill-proxy/main.go").is_file(),
                "所选源码缺少完整技能包组件，或迁移与已验收基线不一致")
        for cmd in commands:
            subprocess.run(cmd, cwd=source, check=True)


def check_images(app, ui, revision, migration):
    require(re.fullmatch(r"[0-9a-f]{40}", revision), "请提供完整 Git 提交 SHA")
    for name, ref in ((APP, app), (UI, ui)):
        require_image(ref, name)
        info = json.loads(docker("image", "inspect", ref))[0]
        require(ref in info.get("RepoDigests", []), f"{name} 本机镜像摘要不匹配")
        rev = (info["Config"].get("Labels") or {}).get("org.opencontainers.image.revision")
        require(rev == revision, f"{name} 镜像缺少正确的源码 revision 标签")
        require(info["Os"] == "linux" and info["Architecture"] == "amd64", f"{name} 必须为 linux/amd64")
    common = ("run", "--rm", "--pull=never", "--network=none", "--read-only", "--cap-drop=ALL",
              "--security-opt=no-new-privileges", "--user=1000:1000", "--pids-limit=32", "--memory=192m",
              "--cpus=0.25", "--entrypoint", "/bin/sh")
    files = docker(*common, app, "-ec", "test -x /app/WeKnora; test -x /app/bin/skill-proxy; "
                   "find /app/migrations/versioned -maxdepth 1 -type f -name '*.up.sql' -exec basename {} \\;")
    numbers = [int(m.group(1)) for m in re.finditer(r"(?m)^([0-9]+)_[^\n]+\.up\.sql$", files)]
    require(migration in numbers and max(numbers) == migration,
            f"app 镜像迁移与生物所已验收基线 {migration} 不一致；不可当作常规镜像更新")
    require("000138_personal_skill_bundles.up.sql" in files.splitlines(), "app 缺少完整技能包迁移")
    docker(*common, ui, "-ec", "test -s /usr/share/nginx/html/index.html; "
           "test -n \"$(find /usr/share/nginx/html/assets -type f -name '*.js' -print -quit)\"")


def check_runtime(container, profile, tls_only=False):
    require(re.fullmatch(r"app-[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}", container),
            "请指定 Nomad 的 app-<allocation UUID> 容器")
    info = json.loads(docker("inspect", "--type=container", container))[0]
    require(info["Name"] == "/" + container and info["State"]["Running"], "目标 app 容器未运行")
    target = profile["tls_mount"]["Destination"]
    mounts = [m for m in info.get("Mounts") or [] if m.get("Destination") == target]
    require(len(mounts) == 1 and mounts[0].get("RW") is False, "实际容器缺少只读 TLS 挂载")
    env = dict(v.split("=", 1) for v in info["Config"]["Env"] if "=" in v)
    require(all(env.get(key) == value for key, value in app_env(profile, tls_only).items()), "配置未进入实际 app 容器")
    uid = docker("exec", container, "awk", "/^Uid:/ {print $2}", "/proc/1/status").strip()
    require(uid == "1000", "预期 app 主进程以 UID 1000 运行；请核对镜像入口")
    tls_dir = env[TLS_ENV]
    require(posixpath.commonpath([tls_dir, target]) == target, "TLS 路径不在指定挂载下")
    for filename in ("ca.pem", "cert.pem", "key.pem"):
        probe = subprocess.run(["docker", "exec", "--user", uid, container, "test", "-r",
                                posixpath.join(tls_dir, filename)], capture_output=True, timeout=10)
        require(probe.returncode == 0, f"实际 app UID {uid} 不能读取 {filename}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="action", required=True)
    check = sub.add_parser("check-job", help="只输出沙箱配置校验结果")
    check.add_argument("--job-file", type=Path, help="省略时只读查询生物所现网 app Job")
    check.add_argument("--tls-only", action="store_true", help="仅验收 TLS 修复，不验证完整技能包能力")
    prepare = sub.add_parser("render-job", help="由私有 Job JSON 生成私有候选，不提交 Job")
    prepare.add_argument("--job-file", required=True, type=Path)
    prepare.add_argument("--image", required=True)
    prepare.add_argument("--out", required=True, type=Path)
    images = sub.add_parser("check-images", help="离线检查镜像来源、迁移和运行文件，不启动应用")
    for name in ("app", "ui", "revision"):
        images.add_argument("--" + name, required=True)
    runtime = sub.add_parser("check-runtime", help="检查运行中 app 的真实挂载和证书可读性")
    runtime.add_argument("--container", required=True)
    runtime.add_argument("--tls-only", action="store_true", help="仅验收 TLS 修复，不验证完整技能包能力")
    build = sub.add_parser("build-images", help="从同一个 Git 提交构建 app/UI，不推送或部署")
    build.add_argument("--tag", required=True)
    build.add_argument("--registry", required=True, choices=REGISTRIES)
    build.add_argument("--revision", required=True)
    build.add_argument("--plan", action="store_true", help="只显示命令，不调用 Git 归档或 Docker")
    args = parser.parse_args()
    try:
        profile = json.loads(PROFILE.read_text(encoding="utf-8"))
        if args.action == "build-images":
            if args.plan:
                print(json.dumps(build_commands(args.tag, args.registry, args.revision), indent=2))
            else:
                build_images(args.tag, args.registry, args.revision, profile["migration"])
                print("app/UI 镜像已在本机生成，未推送或部署")
            return
        if args.action == "check-images":
            check_images(args.app, args.ui, args.revision, profile["migration"])
            print("app/UI 来源一致，迁移和镜像文件校验通过")
            return
        if args.action == "check-runtime":
            check_runtime(args.container, profile, args.tls_only)
            print("实际 app 已挂载 TLS，进程 UID 1000 可读取三份文件")
            return
        if args.job_file:
            job = json.loads(args.job_file.read_text(encoding="utf-8"))
        else:
            client = urllib.request.build_opener(urllib.request.ProxyHandler({}))
            with client.open(f"{NOMAD}/v1/job/{APP}", timeout=8) as response:
                job = json.load(response)
        if args.action == "check-job":
            errors = config_errors(job, profile, args.tls_only)
            require(not errors, "；".join(errors))
            print("Job 沙箱挂载与环境变量校验通过（不替代运行时 TLS 检查）")
        else:
            save_private(args.out, render(job, profile, args.image))
            print("私有候选 Job 已生成，未提交到 Nomad")
    except (ValueError, KeyError, TypeError, OSError, subprocess.SubprocessError, tarfile.TarError) as error:
        # No raw Job, docker environment, exception payload or certificate is printed.
        message = str(error) if type(error) is ValueError else "无法读取配置或完成检查，请核对输入与运维权限"
        print("发布预检未通过：" + message, file=sys.stderr)
        sys.exit(1)


if __name__ == "__main__":
    main()
