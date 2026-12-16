"""Write a week of sample practice to the recording directory only."""
from datetime import datetime, timedelta
import json
import os
from pathlib import Path

root = Path(os.environ["DEMO_HOME"]) / "dashboard" / ".gym"
root.mkdir(parents=True, exist_ok=True)
(root / "config.yaml").write_text("practice:\n  target: docker-fundamentals\n  minutes: 45\n")
now = datetime.now().astimezone()
state = {"version": 2, "exercises": {}, "attemptLog": []}
names = ["jerry-root-container", "jerry-fat-image", "jerry-broken-layers"]
for day, count in enumerate([1, 2, 0, 2, 3, 1, 2]):
    for i in range(count):
        name = names[(day+i) % len(names)]
        at = (now - timedelta(days=6-day, minutes=count-i)).isoformat(timespec="seconds")
        state["attemptLog"].append({
            "id": f"demo-{day}-{i}", "exercise": name, "passed": True,
            "coldSolve": True, "completedAt": at, "durationSeconds": 420,
        })
        state["exercises"][name] = {
            "status": "completed", "completedAt": at, "lastAttemptAt": at,
            "score": 100, "coldPasses": 2, "attempts": 2, "medianColdSeconds": 420,
        }
(root / "progress.yaml").write_text(json.dumps(state))
