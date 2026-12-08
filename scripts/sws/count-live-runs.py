#!/usr/bin/env python3
"""Read-only drain check. Reports counts only, not session IDs or contents."""
import argparse
import json
import socket
import subprocess


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("container")
    args = parser.parse_args()
    assert socket.gethostname() == "SR850" and args.container.startswith("app-")
    details = json.loads(subprocess.check_output(["docker", "inspect", args.container]))[0]
    env = dict(item.split("=", 1) for item in details["Config"]["Env"])
    assert env.get("STREAM_MANAGER_TYPE") == "redis", "Cannot infer memory-backed run state"
    host, port = env["REDIS_ADDR"].rsplit(":", 1)
    with socket.create_connection((host, int(port)), timeout=5) as connection:
        reader = connection.makefile("rb")

        def read():
            line = reader.readline()
            kind, body = line[:1], line[1:-2]
            if kind == b"+":
                return body
            if kind == b"-":
                raise RuntimeError("Read-only Redis inspection failed")
            if kind == b":":
                return int(body)
            if kind == b"$":
                count = int(body)
                if count < 0:
                    return None
                value = reader.read(count)
                reader.read(2)
                return value
            if kind == b"*":
                return [read() for _ in range(int(body))]
            raise RuntimeError("Unexpected Redis protocol")

        def command(*items):
            parts = [item if isinstance(item, bytes) else str(item).encode() for item in items]
            connection.sendall(b"*" + str(len(parts)).encode() + b"\r\n" + b"".join(
                b"$" + str(len(part)).encode() + b"\r\n" + part + b"\r\n" for part in parts))
            return read()

        if env.get("REDIS_PASSWORD"):
            if env.get("REDIS_USERNAME"):
                command("AUTH", env["REDIS_USERNAME"], env["REDIS_PASSWORD"])
            else:
                command("AUTH", env["REDIS_PASSWORD"])
        command("SELECT", env.get("REDIS_DB", "0"))
        assert command("PING") == b"PONG"
        def scan(pattern):
            cursor, found = b"0", set()
            for _ in range(1000):
                cursor, keys = command("SCAN", cursor, "MATCH", pattern, "COUNT", 1000)
                found.update(keys)
                if cursor == b"0":
                    return found
            raise RuntimeError("Bounded inspection did not complete")

        live = scan((env.get("REDIS_PREFIX") or "stream:events") + ":*:live-run")
        active = 0
        count_commands = {b"list": "LLEN", b"zset": "ZCARD", b"set": "SCARD"}
        for key in scan("asynq:*:active"):
            kind = command("TYPE", key)
            if kind == b"none":
                continue
            assert kind in count_commands, "Unexpected active queue type; do not assume drained"
            active += command(count_commands[kind], key)
        print(json.dumps({"redis_ping": True, "live_run_markers": len(live), "asynq_active_tasks": active}))


if __name__ == "__main__":
    main()
