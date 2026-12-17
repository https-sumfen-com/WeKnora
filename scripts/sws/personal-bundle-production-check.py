#!/usr/bin/env python3
"""Explicit operator login and account-owned release verification.

Never resets existing users, changes registration policy, writes SQL or uses
the isolated canary's credentials. Password input is a hidden TTY prompt.
"""
import argparse
import getpass
import hashlib
import io
import json
import os
from pathlib import Path
import secrets
import socket
import sys
import time
import urllib.error
import urllib.request
import zipfile

BASE = "https://knowage.sumfen.com/api/v1"
LOCAL = "http://172.16.1.122:18080/api/v1"  # Nomad binds the advertised node address, not host loopback.
OPS = Path("/home/dev/weknora-sandbox-ops/20261209-personal-bundles")
ADMIN = OPS / "admin-session.private.json"
STATE = OPS / "production-acceptance.json"
FIXTURE = "weknora-bundle-release-check-20261209"
TITLE = "平台安装验收（临时）"
MARKET = Path("/data/weknora/marketplace/skills")


def save(path, value):
    assert path.parent == OPS and OPS.resolve() == OPS
    assert not path.is_symlink()
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    os.fchmod(fd, 0o600)
    with os.fdopen(fd, "w") as file:
        json.dump(value, file, indent=2)


def api(method, path, body=None, token="", expected=(200,), local=False):
    assert path.startswith("/") and "?token=" not in path
    headers = {"Content-Type": "application/json"}
    if token:
        headers["Authorization"] = "Bearer " + token
    request = urllib.request.Request((LOCAL if local else BASE) + path, method=method, headers=headers,
                                     data=None if body is None else json.dumps(body).encode())
    try:
        response = urllib.request.urlopen(request, timeout=40)
    except urllib.error.HTTPError as error:
        response = error
    with response:
        status = response.status
        result = {} if status == 204 else json.load(response)
    if status not in expected:
        raise RuntimeError(f"{method} {path.split('?')[0]} HTTP {status}; no response/credential dump")
    return result


def auth(email):
    assert email and "@" in email
    password = getpass.getpass("WeKnora operator password (hidden): ")
    login = api("POST", "/auth/login", {"email": email, "password": password})
    password = None
    # Confirm the public HTTPS login belongs to the exact production backend.
    api("GET", "/auth/me", token=login["token"], local=True)
    if not login["user"]["is_system_admin"]:
        api("GET", "/system/admin/users?page=1&page_size=1", token=login["token"], expected=(403,))
        if STATE.exists():
            state = json.loads(STATE.read_text())
            assert state["account_mode"] == "provided-ordinary-account" and state["accounts"]["a"]["id"] == login["user"]["id"]
            state["accounts"]["a"]["token"] = login["token"]
            save(STATE, state)
            print("same_ordinary_operator_session_refreshed_without_changing_fixture_or_existing_grants", flush=True)
            return
        rows = api("GET", "/marketplace/personal", token=login["token"])["data"]
        save(STATE, {"format": 1, "account_mode": "provided-ordinary-account", "auth_verified": True,
                     "accounts": {"a": {"id": login["user"]["id"], "email": login["user"]["email"],
                                           "token": login["token"], "tenant_id": login["active_tenant"]["id"],
                                           "is_system_admin": False}},
                     "baseline_install_ids": [row["id"] for row in rows]})
        print("explicit_ordinary_operator_login_verified_admin_api_denied_no_password_saved", flush=True)
        return
    api("GET", "/system/admin/users?page=1&page_size=1", token=login["token"])
    save(ADMIN, {"format": 1, "user_id": login["user"]["id"], "is_system_admin": True, "token": login["token"]})
    print("explicit_operator_login_and_system_admin_authorization_verified_no_password_saved", flush=True)


def accounts():
    admin = json.loads(ADMIN.read_text())
    assert admin["format"] == 1 and admin["is_system_admin"]
    mode = api("GET", "/auth/config")["registration_mode"]
    assert mode == "invite_only"
    state = json.loads(STATE.read_text()) if STATE.exists() else {"format": 1, "accounts": {}}
    assert state["format"] == 1
    for key in ("a", "b"):
        account = state["accounts"].get(key)
        if account is None:
            account = {"email": f"bundle-release-{key}-20261209@example.invalid",
                       "username": f"bundle-release-{key}-20261209", "password": secrets.token_urlsafe(24) + "Aa1!"}
            state["accounts"][key] = account
            save(STATE, state)  # Persist ONLY our random fixture password before a potentially ambiguous HTTP commit.
        assert account["email"] == f"bundle-release-{key}-20261209@example.invalid"
        if not account.get("id"):
            created = api("POST", "/system/admin/users/create", {k: account[k] for k in ("email", "username", "password")},
                          admin["token"], (200, 201))
            assert created["user"]["email"] == account["email"] and not created["user"]["is_system_admin"]
            account["id"] = created["user"]["id"]
            save(STATE, state)
        login = api("POST", "/auth/login", {"email": account["email"], "password": account["password"]})
        assert login["user"]["id"] == account["id"] and not login["user"]["is_system_admin"]
        account["token"], account["tenant_id"] = login["token"], login["active_tenant"]["id"]
        api("GET", "/system/admin/users?page=1&page_size=1", token=account["token"], expected=(403,))
        # Baseline must have no implicit marketplace grants. Later replays
        # retain explicit grants from this same fixture instead of deleting them.
        rows = api("GET", "/marketplace/personal", token=account["token"])["data"]
        if not state.get("auth_verified"):
            assert rows == [], "ordinary fixture unexpectedly received automatic grants"
        save(STATE, state)
        print("ordinary_release_account_" + key + "_created_and_authenticated_admin_api_denied", flush=True)
    assert api("GET", "/auth/config")["registration_mode"] == mode
    assert state["accounts"]["a"]["id"] != state["accounts"]["b"]["id"]
    state["auth_verified"] = True
    save(STATE, state)
    print("two_ordinary_production_fixtures_ready_registration_policy_unchanged", flush=True)


def operator():
    state = json.loads(STATE.read_text())
    assert state["account_mode"] == "provided-ordinary-account" and state["auth_verified"]
    account = state["accounts"]["a"]
    assert not account["is_system_admin"] and account["id"]
    return state, account


def publish_fixture():
    state, account = operator()
    with urllib.request.urlopen("http://172.16.1.124:4646/v1/job/weknora-app", timeout=15) as response:
        deployed = json.load(response)
    assert deployed["TaskGroups"][0]["Tasks"][0]["Config"]["image"] == "172.16.1.122/weknora/weknora-app@sha256:e3dcf16561821bc840df92f8f5cefbd4261e52d6f6c90a65d9ff388727e9a7b7"
    assert MARKET.resolve() == MARKET and MARKET.is_dir()
    assert not (MARKET / (FIXTURE + ".zip")).exists() and not (MARKET / (FIXTURE + ".json")).exists()
    csv = "item,cost\nseeds,75\nlabor,50\n"
    files = {
        "SKILL.md": "---\nname: " + FIXTURE + "\ndescription: 临时发布验收，仅执行固定测试脚本，无真实业务数据。\n---\nUse shell_exec with skill_name=" + FIXTURE + ". Run python3 scripts/main.py NONCE && node scripts/main.js NONCE with the exact 32-hex NONCE provided by the user. Do not access knowledge bases, memory, networks or MCP. The scripts write two result files to WEKNORA_SKILL_OUTPUT_DIR.\n",
        "requirements.txt": "six==1.17.0\n",
        "package.json": json.dumps({"name": FIXTURE, "version": "1.0.0", "dependencies": {"ms": "2.1.3"}}),
        "references/input.csv": csv,
        "templates/report.txt": "duration={{value}}\n",
        "scripts/main.py": """import csv,os,pathlib,re,six,socket,sys
nonce=sys.argv[1]
assert re.fullmatch('[a-f0-9]{32}',nonce) and os.getuid()==1000 and six.__version__=='1.17.0'
assert not any(k in os.environ for k in ('JWT_SECRET','DB_PASSWORD','REDIS_PASSWORD','DOCKER_HOST'))
for host,port in [('1.1.1.1',443),('172.16.1.122',18080),('169.254.169.254',80),('127.0.0.1',8080)]:
    try: socket.create_connection((host,port),.3).close()
    except OSError: pass
    else: raise RuntimeError('execution must remain offline')
value=sum(int(row['cost']) for row in csv.DictReader(open('references/input.csv')))
assert value==125
out=pathlib.Path(os.environ['WEKNORA_SKILL_OUTPUT_DIR']);out.mkdir(parents=True,exist_ok=True)
(out/('release-cost-'+nonce+'.csv')).write_text('total\\n125\\n')
print('production_bundle_python_passed')
""",
        "scripts/main.js": "const fs=require('fs'),ms=require('ms'),n=process.argv[2];if(!/^[a-f0-9]{32}$/.test(n)||process.getuid()!==1000||ms('2h')!==7200000)throw Error('bad fixture');const out=process.env.WEKNORA_SKILL_OUTPUT_DIR;fs.mkdirSync(out,{recursive:true});fs.writeFileSync(out+'/release-calendar-'+n+'.txt',fs.readFileSync('templates/report.txt','utf8').replace('{{value}}','7200000'));console.log('production_bundle_node_passed');\n",
    }
    buffer = io.BytesIO()
    with zipfile.ZipFile(buffer, "w", zipfile.ZIP_DEFLATED) as archive:
        for name, body in files.items():
            archive.writestr("published/" + name, body)
    metadata = json.dumps({"title": TITLE, "version": "1.0.0", "category": "平台验收", "description": "临时技术验收包，验收后撤下"}, ensure_ascii=False).encode()
    state["fixture_files"] = {}
    for suffix, body in ((".zip", buffer.getvalue()), (".json", metadata)):
        name = FIXTURE + suffix
        backup = OPS / ("published-" + name)
        fd = os.open(backup, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
        with os.fdopen(fd, "wb") as file:
            file.write(body)
        staging = MARKET / (".release-" + secrets.token_hex(16) + ".part")
        fd = os.open(staging, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o644)
        try:
            with os.fdopen(fd, "wb") as file:
                file.write(body)
                file.flush()
                os.fsync(file.fileno())
            os.link(staging, MARKET / name)  # Atomic publication with NO overwrite.
        finally:
            staging.unlink()
        state["fixture_files"][name] = hashlib.sha256(body).hexdigest()
        save(STATE, state)
    rows = api("GET", "/marketplace/skills", token=account["token"])["data"]
    assert any(item["id"] == FIXTURE and item["source_kind"] == "zip" for item in rows)
    print("temporary_controlled_market_zip_published_existing_market_entries_unchanged", flush=True)


def installed():
    state, account = operator()
    rows = api("GET", "/marketplace/personal", token=account["token"])["data"]
    row = next(item for item in rows if item["marketplace_id"] == FIXTURE)
    assert row["active_version_id"] and row["build_task"]["status"] == "ready"
    state["fixture_install_id"], state["fixture_version_id"] = row["id"], row["active_version_id"]
    state["fixture_task_id"] = row["build_task"]["id"]
    files = api("GET", "/marketplace/personal-skill-versions/" + row["active_version_id"] + "/files", token=account["token"])["data"]
    assert files
    content = api("GET", "/marketplace/personal-skill-versions/" + row["active_version_id"] + "/file?path=references%2Finput.csv", token=account["token"])["data"]["content"]
    assert content == "item,cost\nseeds,75\nlabor,50\n"
    save(STATE, state)
    print("production_ready_zip_and_immutable_private_reference_verified", flush=True)


def runtime():
    installed()
    state, account = operator()
    if not state.get("agent_id"):
        models = api("GET", "/models", token=account["token"])["data"]
        models = [model for model in models if model["type"] == "KnowledgeQA" and model.get("status") not in ("disabled", "inactive")]
        assert models, "no usable existing chat model; do not modify platform models"
        model = sorted(models, key=lambda item: (item["id"] != "builtin-kb-default", not item.get("is_default", False)))[0]
        agent = api("POST", "/agents", {"name": "完整包发布验收（临时）", "config": {
                    "agent_mode": "smart-reasoning", "agent_type": "custom", "model_id": model["id"],
                    "kb_selection_mode": "none", "mcp_selection_mode": "none", "skills_selection_mode": "all",
                    "max_iterations": 4, "allowed_tools": ["shell_exec"],
                    "system_prompt": "只执行用户明确选择的临时技术验收技能。不得访问知识库、记忆、网络或连接器。"}}, account["token"], (200, 201))
        state["agent_id"], state["model_id"] = agent["data"]["id"], model["id"]
        save(STATE, state)
    if not state.get("session_id"):
        state["session_id"] = api("POST", "/sessions", {"title": "完整技能包发布验收（临时，无业务数据）"}, account["token"], (201,))["data"]["id"]
        save(STATE, state)
    sid = state["session_id"]
    nonce = secrets.token_hex(16)
    state["nonce"] = nonce
    save(STATE, state)
    before = {row["id"] for row in api("GET", "/messages/" + sid + "/load?limit=100", token=account["token"])["data"]}
    picker = api("GET", "/skills?session_id=" + sid, token=account["token"])["data"]
    assert any(item["name"] == FIXTURE for item in picker)
    query = f"这是固定技术验收，不需要业务分析。请仅调用 shell_exec，skill_name={FIXTURE}，command 精确为 python3 scripts/main.py {nonce} && node scripts/main.js {nonce}。两个脚本会验证隔离、读取参考数据并生成文件，成功后简短回复即可。不要调用知识库、网络、记忆或连接器。"
    request = urllib.request.Request(BASE + "/agent-chat/" + sid,
                                    data=json.dumps({"query": query, "agent_id": state["agent_id"], "agent_enabled": True,
                                                     "skill_names": [FIXTURE], "disable_title": True}).encode(),
                                    headers={"Authorization": "Bearer " + account["token"], "Content-Type": "application/json"})
    with urllib.request.urlopen(request, timeout=240) as response:
        transcript = response.read((2 << 20) + 1)
        assert len(transcript) <= 2 << 20
    fd = os.open(OPS / "production-chat-stream.private", os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "wb") as file:
        file.write(transcript)
    assert b"production_bundle_python_passed" in transcript and b"production_bundle_node_passed" in transcript, "fresh successful tool stdout missing"
    expected = {"release-cost-" + nonce + ".csv": b"total\n125\n", "release-calendar-" + nonce + ".txt": b"duration=7200000\n"}
    found = {}
    for _ in range(30):
        messages = api("GET", "/messages/" + sid + "/load?limit=30", token=account["token"])["data"]
        for message in messages:
            if message["id"] in before:
                continue
            for index, artifact in enumerate(message.get("artifacts") or []):
                name = artifact["file_name"]
                if name not in expected:
                    continue
                results = [call.get("result") or {} for step in message.get("agent_steps") or [] for call in step.get("tool_calls") or [] if call.get("name") == "shell_exec"]
                assert any(result.get("success") is True and (result.get("data") or {}).get("exit_code") == 0 for result in results)
                path = f"/sessions/{sid}/messages/{message['id']}/artifacts/{index}/download"
                request = urllib.request.Request(BASE + path, headers={"Authorization": "Bearer " + account["token"]})
                with urllib.request.urlopen(request, timeout=30) as response:
                    assert response.status == 200 and name in response.headers.get("Content-Disposition", "")
                    body = response.read(1 << 20)
                assert body == expected[name]
                api("GET", path, expected=(401,))
                found[name] = {"path": path, "name": name, "sha256": hashlib.sha256(body).hexdigest()}
        if len(found) == 2:
            break
        time.sleep(1)
    assert len(found) == 2, "both new runtime artifacts must be really downloadable"
    state["downloads"] = found
    save(STATE, state)
    proof = {"passed": True, "zip": True, "python_dependency": True, "node_dependency": True, "offline": True,
             "references": True, "http_download": True, "anonymous_denied": True, "baseline_preserved": False,
             "fixture_removed": False, "fixture_uninstalled": False, "session_id": sid, "task_id": state["fixture_task_id"]}
    save(OPS / "production-business-proof.json", proof)
    print("real_production_model_tool_python_node_offline_reference_and_authenticated_download_passed", flush=True)


def cleanup_fixture():
    state, account = operator()
    proof = json.loads((OPS / "production-business-proof.json").read_text())
    assert proof["passed"]
    api("DELETE", "/marketplace/personal/skill/" + FIXTURE, token=account["token"], expected=(200, 404))
    rows = api("GET", "/marketplace/personal", token=account["token"])["data"]
    assert not any(row["marketplace_id"] == FIXTURE for row in rows)
    assert set(state["baseline_install_ids"]) <= {row["id"] for row in rows}
    api("GET", "/marketplace/personal-skill-versions/" + state["fixture_version_id"] + "/files", token=account["token"], expected=(404,))
    picker = api("GET", "/skills?session_id=" + state["session_id"], token=account["token"])["data"]
    assert not any(row["name"] == FIXTURE for row in picker)
    for name, checksum in state["fixture_files"].items():
        assert name in (FIXTURE + ".zip", FIXTURE + ".json")
        path = MARKET / name
        backup = OPS / ("published-" + name)
        assert hashlib.sha256(backup.read_bytes()).hexdigest() == checksum
        if path.exists():
            assert path.resolve() == path and hashlib.sha256(path.read_bytes()).hexdigest() == checksum
            path.unlink()  # Only our exact immutable fixture; backup remains in OPS.
    # Keep the user's test conversation/artifact audit. Only the temporary
    # account-owned agent is removed, not a model or any existing agent.
    api("DELETE", "/agents/" + state["agent_id"], token=account["token"], expected=(200, 204, 404))
    for artifact in state["downloads"].values():
        request = urllib.request.Request(BASE + artifact["path"], headers={"Authorization": "Bearer " + account["token"]})
        with urllib.request.urlopen(request, timeout=30) as response:
            assert response.status == 200 and hashlib.sha256(response.read(1 << 20)).hexdigest() == artifact["sha256"]
    proof.update({"fixture_removed": True, "fixture_uninstalled": True, "baseline_preserved": True})
    save(OPS / "production-business-proof.json", proof)
    print("only_temporary_fixture_and_agent_removed_existing_grants_models_agents_and_history_retained", flush=True)


def ui_info():
    state, account = operator()
    assert len(state["downloads"]) == 2
    save(OPS / "production-browser-info.json", {"format": 1, "email": account["email"], "downloads": state["downloads"]})
    print("production_browser_download_metadata_exported_without_token_or_password", flush=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("action", choices=("auth", "accounts", "publish-fixture", "installed", "runtime", "cleanup-fixture", "ui-info"))
    parser.add_argument("--email")
    args = parser.parse_args()
    assert socket.gethostname() == "SR850" and os.geteuid() == 0
    assert OPS.is_dir() and OPS.stat().st_uid == 0 and OPS.stat().st_mode & 0o077 == 0
    try:
        {"auth": lambda: auth(args.email), "accounts": accounts, "publish-fixture": publish_fixture,
         "installed": installed, "runtime": runtime, "cleanup-fixture": cleanup_fixture, "ui-info": ui_info}[args.action]()
    except Exception as error:
        print("production_fixture_check_failed: " + str(error), file=sys.stderr)
        sys.exit(1)
