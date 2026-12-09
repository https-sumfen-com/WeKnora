#!/usr/bin/env python3
"""Pass a hidden TTY password only via stdin to a fresh headless browser."""
import argparse
import getpass
import json
from pathlib import Path
import subprocess
import sys

parser = argparse.ArgumentParser()
parser.add_argument("mode", choices=("install", "downloads", "history"))
parser.add_argument("output")
parser.add_argument("--email", required=True)
parser.add_argument("--info")
args = parser.parse_args()
password = getpass.getpass("WeKnora browser password (hidden): ")
command = ["D:/nodejs/node.exe", str(Path(__file__).with_name("personal-bundle-production-browser.cjs")), args.mode, args.output]
if args.info:
    command.append(args.info)
result = subprocess.run(command, input=json.dumps({"email": args.email, "password": password}), text=True)
password = None
sys.exit(result.returncode)
