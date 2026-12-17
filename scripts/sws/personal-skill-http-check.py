#!/usr/bin/env python3
"""Real JWT/market/worker acceptance, ONLY against the private loopback canary.

No production URL, user, database, queue or token is accepted as an argument.
Fixture credentials stay in the private canary directory, never stdout.
"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import pwd
import secrets
import socket
import subprocess
import time
import urllib.error
import urllib.request
import zipfile

ROOT = Path("/data/weknora-rootless/personal-canary-20261209")
BASE = "http://127.0.0.1:28080/api/v1"
STATE = ROOT / "acceptance.json"
PG = "weknora-personal-canary-20261209-pg"
LABEL = "app-canary-20261209"
SANDBOX = "172.16.1.122/weknora/weknora-sandbox@sha256:a731f1645d95a2ea0422352123311d21fc2233277e45c05076009bb38275dd70"


def save(state):
    flags = os.O_WRONLY | os.O_CREAT | os.O_TRUNC
    fd = os.open(STATE, flags, 0o600)
    with os.fdopen(fd, "w") as file:
        json.dump(state, file, indent=2)


def api(method, path, body=None, token="", expected=(200,)):
    headers = {"Content-Type": "application/json"}
    if token:
        headers["Authorization"] = "Bearer " + token
    req = urllib.request.Request(BASE + path, headers=headers, method=method,
                                 data=None if body is None else json.dumps(body).encode())
    try:
        response = urllib.request.urlopen(req, timeout=30)
    except urllib.error.HTTPError as error:
        response = error
    with response:
        status = response.status
        data = json.load(response)
    if status not in expected:
        # This projection never prints auth tokens, credentials or file bodies.
        error = data.get("error", {})
        message = error.get("message", "") if isinstance(error, dict) else "request failed"
        raise RuntimeError(f"{method} {path.split('?')[0]}: HTTP {status}: {message}")
    return data


def fixture_market():
    skills = ROOT / "marketplace" / "skills"
    for name in ["acceptance-python", "acceptance-bash", "acceptance-instructions"]:
        target = skills / name
        target.mkdir(mode=0o755)
    py = {
        "SKILL.md": "---\nname: acceptance-python\ndescription: 隔离验收 Python 成本分析\n---\nRun scripts/main.py with shell_exec and skill_name=acceptance-python. Read references/input.csv. Outputs are written to WEKNORA_SKILL_OUTPUT_DIR.\n",
        "manifest.json": json.dumps({"title": "验收成本分析", "version": "1.0.0", "category": "验收"}, ensure_ascii=False),
        "requirements.txt": "six==1.17.0\n",
        "references/input.csv": "item,cost\nseeds,75\nlabor,50\n",
        "scripts/main.py": """import csv, os, pathlib, socket, six
assert six.__version__ == '1.17.0'
assert not any(k in os.environ for k in ('JWT_SECRET','SYSTEM_AES_KEY','REDIS_PASSWORD','DOCKER_HOST'))
for host in ('1.1.1.1','172.16.1.122'):
    try:
        socket.create_connection((host,443),0.5).close()
    except OSError:
        pass
    else:
        raise RuntimeError('runtime must remain offline')
value=sum(int(row['cost']) for row in csv.DictReader(open('references/input.csv')))
assert value == 125
out=pathlib.Path(os.environ['WEKNORA_SKILL_OUTPUT_DIR'])
out.mkdir(parents=True,exist_ok=True)
(out/'cost-summary.csv').write_text('total\\n'+str(value)+'\\n')
print('personal_python_runtime_passed total='+str(value))
""",
    }
    bash = {
        "SKILL.md": "---\nname: acceptance-bash\ndescription: 隔离验收 Bash\n---\nRun scripts/main.sh with shell_exec and skill_name=acceptance-bash.\n",
        "references/note.txt": "bash reference fixture\n",
        "scripts/main.sh": "set -eu\nmkdir -p \"$WEKNORA_SKILL_OUTPUT_DIR\"\ncp references/note.txt \"$WEKNORA_SKILL_OUTPUT_DIR/bash-result.txt\"\n",
    }
    for name, files in [("acceptance-python", py), ("acceptance-bash", bash)]:
        for relative, body in files.items():
            path = skills / name / relative
            path.parent.mkdir(mode=0o755, parents=True, exist_ok=True)
            with path.open("x") as file:
                file.write(body)
            path.chmod(0o644)
    instruction = skills / "acceptance-instructions" / "SKILL.md"
    instruction.write_text("---\nname: acceptance-instructions\ndescription: 纯指令兼容验收\n---\nReturn the exact text personal-instruction-ok.\n")
    instruction.chmod(0o644)
    node = {
        "SKILL.md": "---\nname: acceptance-node\ndescription: 隔离验收 Node ZIP 和模板\n---\nRun scripts/main.js with shell_exec and skill_name=acceptance-node. Read templates/report.txt and references/input.csv.\n",
        "package.json": '{"name":"acceptance-node","version":"1.0.0","dependencies":{"ms":"2.1.3"}}',
        "templates/report.txt": "duration={{value}}\n",
        "references/input.csv": "crop,cost\nrice,125\n",
        "scripts/main.js": "const fs=require('fs'),ms=require('ms');const value=ms('2h');if(value!==7200000||!fs.readFileSync('references/input.csv','utf8').includes('rice'))throw Error('bad fixture');fs.mkdirSync(process.env.WEKNORA_SKILL_OUTPUT_DIR,{recursive:true});fs.writeFileSync(process.env.WEKNORA_SKILL_OUTPUT_DIR+'/calendar-report.txt',fs.readFileSync('templates/report.txt','utf8').replace('{{value}}',String(value)));console.log('personal_node_runtime_passed');\n",
    }
    with zipfile.ZipFile(skills / "acceptance-node.zip", "x", zipfile.ZIP_DEFLATED) as archive:
        for name, body in node.items():
            archive.writestr("published/" + name, body)
    (skills / "acceptance-node.zip").chmod(0o644)


def setup():
    if STATE.exists():
        state = json.loads(STATE.read_text())
        assert state["format"] == 1
    else:
        fixture_market()
        state = {"format": 1, "accounts": {}}
        save(state)
    for name in ["a", "b"]:
        if name in state["accounts"]:
            continue
        password = secrets.token_urlsafe(18) + "Aa1!"
        email = f"personal-{name}-20261209@example.invalid"
        user = api("POST", "/auth/register", {"username": "personal-canary-" + name,
                   "email": email, "password": password}, expected=(201,))["user"]
        state["accounts"][name] = {"email": email, "password": password, "id": user["id"]}
        save(state)
    # Fixture bootstrap only: guard engine, label and exact scratch database.
    pg = json.loads(subprocess.check_output(["docker", "inspect", PG], text=True))[0]
    assert pg["Config"]["Labels"]["weknora.personal.fixture"] == LABEL
    check = subprocess.check_output(["docker", "exec", "--user", "101:103", PG,
                                    "/usr/lib/postgresql/18/bin/psql", "-h", "/tmp", "-d", "weknora_personal_canary",
                                    "-Atc", "SELECT current_database()"], text=True).strip()
    assert check == "weknora_personal_canary"
    sql = "UPDATE users SET is_system_admin=TRUE WHERE email='personal-a-20261209@example.invalid';"
    subprocess.run(["docker", "exec", "-i", "--user", "101:103", PG, "/usr/lib/postgresql/18/bin/psql",
                    "-h", "/tmp", "-d", check, "-v", "ON_ERROR_STOP=1"], input=sql, text=True, check=True, capture_output=True)
    for account in state["accounts"].values():
        login = api("POST", "/auth/login", {"email": account["email"], "password": account["password"]})
        account["token"] = login["token"]
        account["tenant_id"] = login["active_tenant"]["id"]
        save(state)
    api("PUT", "/sandbox-configs/platform-default", {"enabled": True, "config": {
        "sandbox_type": "docker", "allocation_mode": "session", "allow_private_endpoints": True,
        "docker": {"image": SANDBOX, "host": "tcp://172.16.1.132:2376", "tls_cert_path": "/canary/pki",
                   "network_mode": "none", "cpu_limit": 1, "memory_limit_mb": 1024, "pids_limit": 256}}}, state["accounts"]["a"]["token"])
    api("GET", "/marketplace/personal", expected=(401,))
    print("personal_canary_real_registration_login_platform_config_passed")


def install():
    state = json.loads(STATE.read_text())
    a, b = state["accounts"]["a"], state["accounts"]["b"]
    assert api("GET", "/marketplace/personal", token=b["token"])["data"] == []
    for skill in ["acceptance-python", "acceptance-node", "acceptance-bash", "acceptance-instructions"]:
        result = api("POST", "/marketplace/personal/skill/" + skill, {}, a["token"], (200, 201, 202))
        row = result["data"]
        task = result.get("task")
        if task:
            a.setdefault("tasks", {})[skill] = task["id"]
            if task["status"] != "ready":
                assert not row.get("active_version_id")
            api("GET", "/marketplace/personal-skill-tasks/" + task["id"], token=b["token"], expected=(404,))
            repeat = api("POST", "/marketplace/personal/skill/" + skill, {}, a["token"], (200, 202))
            assert repeat["task"]["id"] == task["id"]
        else:
            assert not row.get("skill_bundle"), "plain instructions must preserve their old immediate grant"
        a.setdefault("installs", {})[skill] = row["id"]
        save(state)
    for skill, task_id in a.get("tasks", {}).items():
        deadline = time.monotonic() + 16 * 60
        while time.monotonic() < deadline:
            task = api("GET", "/marketplace/personal-skill-tasks/" + task_id, token=a["token"])["data"]
            if task["status"] == "ready":
                a.setdefault("versions", {})[skill] = task["version_id"]
                save(state)
                break
            if task["status"] in ["failed", "cancelled"]:
                raise RuntimeError(f"{skill}: {task['status']}: {task.get('error_code', '')}: {task.get('error_message', '')}")
            time.sleep(2)
        else:
            raise RuntimeError(skill + ": fixture installation timed out")
        version = a["versions"][skill]
        files = api("GET", "/marketplace/personal-skill-versions/" + version + "/files", token=a["token"])
        assert files.get("data"), "ready version must expose its immutable files"
        api("GET", "/marketplace/personal-skill-versions/" + version + "/files", token=b["token"], expected=(404,))
        print(skill + "_real_http_install_redis_worker_ready_and_cross_account_denied", flush=True)
    assert api("GET", "/marketplace/personal", token=b["token"])["data"] == []
    print("personal_canary_market_install_http_acceptance_passed")


def runtime(source_only=False, account_name="a", only_bash=False, bash_body=b"bash reference fixture\n", bash_session="second"):
    state = json.loads(STATE.read_text())
    assert account_name in ("a", "b")
    a = state["accounts"][account_name]
    b = state["accounts"]["b" if account_name == "a" else "a"]
    mock_host = "weknora-personal-canary-20261209-mock"
    if account_name == "a":
        api("PUT", "/system/admin/settings/ssrf.whitelist", {"value": [mock_host]}, a["token"])
    if "model_id" not in a:
        model = api("POST", "/models", {"name": "gpt-4.1-mini", "display_name": "仅限协议验收，不是真实模型",
                    "type": "KnowledgeQA", "source": "remote", "parameters": {
                        "provider": "openai", "base_url": "http://" + mock_host + ":8000/v1",
                        "api_key": "fixture-only", "interface_type": "openai"}}, a["token"], (200, 201))
        a["model_id"] = model["data"]["id"]
        save(state)
    if "agent_id" not in a:
        agent = api("POST", "/agents", {"name": "完整技能包隔离验收", "config": {
                    "agent_mode": "smart-reasoning", "agent_type": "custom", "model_id": a["model_id"],
                    "kb_selection_mode": "none", "mcp_selection_mode": "none", "skills_selection_mode": "all",
                    "max_iterations": 4, "allowed_tools": [],
                    "system_prompt": "Run the selected installed fixture skill with shell_exec. Do not access other services."}}, a["token"], (200, 201))
        a["agent_id"] = agent["data"]["id"]
        save(state)
    for key in ["first", "second"]:
        if key not in a.setdefault("sessions", {}):
            session = api("POST", "/sessions", {"title": "个人技能隔离验收 " + key}, a["token"], (201,))
            a["sessions"][key] = session["data"]["id"]
            save(state)
    checks = [("first", "acceptance-python", "cost-summary.csv", b"total\n125\n"),
              ("second", "acceptance-node", "calendar-report.txt", b"duration=7200000\n"),
              ("second", "acceptance-bash", "bash-result.txt", b"bash reference fixture\n")]
    rows = api("GET", "/marketplace/personal", token=a["token"])["data"]
    source = next((row for row in rows if row["marketplace_id"] == "acceptance-source"), None)
    if source:
        assert source.get("active_version_id"), "source dependency must finish installation first"
        a.setdefault("versions", {})["acceptance-source"] = source["active_version_id"]
        a.setdefault("installs", {})["acceptance-source"] = source["id"]
        # Keep the existing per-account TWO-session cap. Different skills in
        # the same session still use separate immutable directories/venvs.
        old_source = a["sessions"].get("source")
        if old_source and old_source != a["sessions"]["first"]:
            a.setdefault("unused_source_sessions", []).append(old_source)
        a["sessions"]["source"] = a["sessions"]["first"]
        save(state)
        checks.append(("source", "acceptance-source", "source-result.js", b"var answer=40+2;\n"))
    if source_only:
        assert source is not None
        checks = [check for check in checks if check[1] == "acceptance-source"]
    if only_bash:
        assert isinstance(bash_body, bytes) and len(bash_body) < 1024
        if bash_session not in a["sessions"]:
            session = api("POST", "/sessions", {"title": "个人版本隔离验收 " + bash_session}, a["token"], (201,))
            a["sessions"][bash_session] = session["data"]["id"]
            save(state)
        checks = [(bash_session, "acceptance-bash", "bash-result.txt", bash_body)]
    for session_key, skill, filename, expected_body in checks:
        sid = a["sessions"][session_key]
        nonce = secrets.token_hex(16)
        original = Path(filename)
        filename = original.stem + "-" + nonce + original.suffix
        before = {message["id"] for message in api("GET", "/messages/" + sid + "/load?limit=100", token=a["token"])["data"]}
        picker = api("GET", "/skills?session_id=" + sid, token=a["token"])
        assert any(item["name"] == skill for item in picker["data"]), "installed skill missing from session @ picker"
        api("GET", "/skills?session_id=" + sid, token=b["token"], expected=(404,))
        request = urllib.request.Request(BASE + "/agent-chat/" + sid,
                    data=json.dumps({"query": "CANARY_RUN " + skill + " RUN_NONCE=" + nonce, "agent_id": a["agent_id"], "agent_enabled": True,
                                     "skill_names": [skill], "disable_title": True}).encode(),
                    headers={"Authorization": "Bearer " + a["token"], "Content-Type": "application/json"}, method="POST")
        with urllib.request.urlopen(request, timeout=240) as response:
            transcript = response.read((2 << 20) + 1)
            assert len(transcript) <= 2 << 20
        transcript_path = ROOT / (skill + "-chat-stream.txt")
        fd = os.open(transcript_path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
        with os.fdopen(fd, "wb") as file:
            file.write(transcript)
        marker = {"acceptance-python": b"personal_python_runtime_passed total=125",
                  "acceptance-node": b"personal_node_runtime_passed",
                  "acceptance-source": b"personal_source_runtime_passed"}.get(skill)
        if marker:
            assert marker in transcript, "fresh tool stdout missing; old artifacts cannot prove current execution"
        found = None
        for _ in range(30):
            messages = api("GET", "/messages/" + sid + "/load?limit=20", token=a["token"])["data"]
            for message in messages:
                if message["id"] in before:
                    continue  # Old downloads must not mask a failed new execution.
                for index, artifact in enumerate(message.get("artifacts") or []):
                    if artifact["file_name"] == filename:
                        results = [(call.get("result") or {}) for step in message.get("agent_steps", [])
                                   for call in step.get("tool_calls", []) if call.get("name") == "shell_exec"]
                        assert results and any(result.get("success") is True and
                                               (result.get("data") or {}).get("exit_code") == 0 and
                                               not (result.get("data") or {}).get("killed") for result in results), "fresh artifact must follow a successful zero-exit tool invocation"
                        found = (message["id"], index)
            if found:
                break
            time.sleep(1)
        assert found, f"{skill}: real chat did not publish the expected artifact; inspect private stream and canary logs"
        path = f"/sessions/{sid}/messages/{found[0]}/artifacts/{found[1]}/download"
        download = urllib.request.Request(BASE + path, headers={"Authorization": "Bearer " + a["token"]})
        with urllib.request.urlopen(download, timeout=30) as response:
            assert response.status == 200 and "attachment" in response.headers.get("Content-Disposition", "")
            assert filename in response.headers.get("Content-Disposition", "")
            body = response.read(1 << 20)
        assert body == expected_body and hashlib.sha256(body).digest() == hashlib.sha256(expected_body).digest()
        api("GET", path, token=b["token"], expected=(404,))
        api("GET", path, expected=(401,))
        a.setdefault("downloads", {})[skill] = {"session_id": sid, "message_id": found[0], "index": found[1],
                                               "name": filename, "sha256": hashlib.sha256(body).hexdigest()}
        save(state)
        print(skill + "_real_agent_tool_execution_and_authenticated_http_download_passed", flush=True)
    print("personal_canary_agent_runtime_and_http_download_passed")


def source_fixture():
    """New published market ZIP for real UI installation, not a user upload."""
    path = ROOT / "marketplace/skills/acceptance-source.zip"
    assert not path.exists(), "do not overwrite a published test source"
    files = {
        "SKILL.md": "---\nname: acceptance-source\ndescription: Python 源码依赖隔离验收\n---\nRun scripts/main.py with skill_name=acceptance-source and read references/input.js.\n",
        "manifest.json": json.dumps({"title": "验收源码依赖", "version": "1.0.0", "category": "验收"}, ensure_ascii=False),
        "requirements.txt": "jsmin==3.0.1\n",
        "references/input.js": "var answer = 40 + 2; // fixture only\n",
        "scripts/main.py": "import jsmin,pathlib,os\nvalue=jsmin.jsmin(pathlib.Path('references/input.js').read_text())\nassert value == 'var answer=40+2;'\nout=pathlib.Path(os.environ['WEKNORA_SKILL_OUTPUT_DIR'])\nout.mkdir(parents=True,exist_ok=True)\n(out/'source-result.js').write_text(value+'\\n')\nprint('personal_source_runtime_passed')\n",
    }
    with zipfile.ZipFile(path, "x", zipfile.ZIP_DEFLATED) as archive:
        for name, body in files.items():
            archive.writestr("published/" + name, body)
    path.chmod(0o644)
    source_metadata()
    print("isolated_published_source_zip_fixture_created_no_personal_upload")


def source_metadata():
    path = ROOT / "marketplace/skills/acceptance-source.zip"
    with zipfile.ZipFile(path) as archive:
        assert archive.read("published/requirements.txt") == b"jsmin==3.0.1\n"
    # Existing market ZIP convention reads its display metadata from the
    # published sidecar, unlike directory packages' internal manifest.json.
    metadata = path.with_suffix(".json")
    value = {"title": "验收源码依赖", "version": "1.0.0", "category": "验收"}
    if metadata.exists():
        assert json.loads(metadata.read_text()) == value
    else:
        with metadata.open("x") as file:
            json.dump(value, file, ensure_ascii=False)
        metadata.chmod(0o644)
    print("isolated_zip_market_display_metadata_verified")


def ui_info():
    state = json.loads(STATE.read_text())
    a = state["accounts"]["a"]
    assert a["email"] == "personal-a-20261209@example.invalid"
    info = {"format": 1, "base_url": "http://127.0.0.1:28180", "email": a["email"],
            "password": a["password"], "agent_id": a["agent_id"], "sessions": a["sessions"], "downloads": a["downloads"]}
    target = ROOT / "ui-credentials.json"
    fd = os.open(target, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w") as file:
        json.dump(info, file)
    print("isolated_ui_fixture_metadata_exported_to_private_file_no_credentials_printed")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("action", choices=["setup", "install", "runtime", "source-runtime", "ui-info", "source-fixture", "source-metadata"])
    args = parser.parse_args()
    assert socket.gethostname() == "SN550-10" and pwd.getpwuid(os.geteuid()).pw_name == "weknora-sandbox"
    assert os.environ["DOCKER_HOST"] == "unix:///run/user/1001/weknora-docker.sock"
    assert ROOT.is_dir() and ROOT.resolve() == ROOT
    {"setup": setup, "install": install, "runtime": runtime, "source-runtime": lambda: runtime(True), "ui-info": ui_info, "source-fixture": source_fixture, "source-metadata": source_metadata}[args.action]()
