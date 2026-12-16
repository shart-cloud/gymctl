#!/usr/bin/env python3
"""Offline stream-json response for the README cockpit recording."""
import json
import time

parts = [
    "### Read one line first\n\n",
    "The log mixes **accepted** and **failed** sign-ins. Filter before counting.\n\n",
    "```bash\ngrep Failed artifacts/auth.log | head -1\n```\n\n",
    "Which column contains the **account name**?\n\n",
    "> Count each account separately. Add the counts to check your total.",
]
for part in parts:
    time.sleep(0.5)
    block = {"type": "text", "text": part}
    print(json.dumps({"type": "assistant", "message": {"content": [block]}}), flush=True)
print(json.dumps({"type": "result", "result": "".join(parts)}))
