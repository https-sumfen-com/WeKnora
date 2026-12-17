#!/usr/bin/env python3
"""Deterministic protocol fixture, not a real model or quality evaluation.

Only CANARY_RUN + fixed published fixtures can request a tool. It never
accepts arbitrary commands, logs prompts, downloads packages, or holds secrets.
"""
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import re
import time

SCRIPTS = {"acceptance-python": "python scripts/main.py",
           "acceptance-node": "node scripts/main.js",
           "acceptance-bash": "bash scripts/main.sh",
           "acceptance-source": "python scripts/main.py"}
OUTPUTS = {"acceptance-python": "cost-summary.csv", "acceptance-node": "calendar-report.txt",
           "acceptance-bash": "bash-result.txt", "acceptance-source": "source-result.js"}


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_POST(self):
        if self.path != "/v1/chat/completions":
            self.send_error(404)
            return
        length = int(self.headers.get("Content-Length", "0"))
        if length <= 0 or length > 2 << 20:
            self.send_error(413)
            return
        request = json.loads(self.rfile.read(length))
        messages = request.get("messages", [])
        last_user = max((i for i, message in enumerate(messages) if message.get("role") == "user"), default=-1)
        content = json.dumps(messages[last_user].get("content", "")) if last_user >= 0 else ""
        called = last_user >= 0 and any(message.get("role") == "tool" for message in messages[last_user + 1:])
        selected = next((name for name in SCRIPTS if "CANARY_RUN " + name in content), "")
        available = [tool.get("function", {}).get("name") for tool in request.get("tools", [])]
        tool_call = None
        if selected and not called and "shell_exec" in available:
            command = 'cd "$WEKNORA_SKILL_DIR" && ' + SCRIPTS[selected]
            nonce = re.search(r"RUN_NONCE=([a-f0-9]{32})(?![a-f0-9])", content)
            if nonce:
                # Per-run output path proves a fresh collection/download even
                # when the normal collector correctly deduplicates equal bytes.
                original = OUTPUTS[selected]
                stem, suffix = original.rsplit(".", 1)
                destination = stem + "-" + nonce.group(1) + "." + suffix
                command += ' && cp "$WEKNORA_SKILL_OUTPUT_DIR/' + original + '" "$WEKNORA_SKILL_OUTPUT_DIR/' + destination + '"'
            tool_call = {"id": "call_personal_canary", "type": "function", "function": {
                "name": "shell_exec", "arguments": json.dumps({"command": command, "skill_name": selected, "timeout_sec": 60})}}
            print("canary_protocol_fixture_requested_" + selected, flush=True)
        text = "验收协议返回；请以工具日志及鉴权产物下载结果判定成功。"
        if selected and not called and "shell_exec" not in available:
            text = "canary_fixture_missing_required_shell_exec_tool"
        meta = {"id": "chatcmpl-personal-canary", "created": int(time.time()), "model": request.get("model", "fixture")}
        self.send_response(200)
        if request.get("stream"):
            self.send_header("Content-Type", "text/event-stream")
            self.end_headers()
            delta = {"role": "assistant"}
            if tool_call:
                delta["tool_calls"] = [{"index": 0, **tool_call}]
            else:
                delta["content"] = text
            chunks = [{**meta, "object": "chat.completion.chunk", "choices": [{"index": 0, "delta": delta, "finish_reason": None}]},
                      {**meta, "object": "chat.completion.chunk", "choices": [{"index": 0, "delta": {}, "finish_reason": "tool_calls" if tool_call else "stop"}]}]
            for chunk in chunks:
                self.wfile.write(("data: " + json.dumps(chunk, ensure_ascii=False) + "\n\n").encode())
            self.wfile.write(b"data: [DONE]\n\n")
            self.wfile.flush()
        else:
            self.send_header("Content-Type", "application/json")
            self.end_headers()
            message = {"role": "assistant", "content": None if tool_call else text}
            if tool_call:
                message["tool_calls"] = [tool_call]
            result = {**meta, "object": "chat.completion", "choices": [{"index": 0, "message": message,
                      "finish_reason": "tool_calls" if tool_call else "stop"}], "usage": {"prompt_tokens": 10, "completion_tokens": 10, "total_tokens": 20}}
            self.wfile.write(json.dumps(result, ensure_ascii=False).encode())


ThreadingHTTPServer(("0.0.0.0", 8000), Handler).serve_forever()
