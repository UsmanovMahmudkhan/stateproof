#!/usr/bin/env bash
set -euo pipefail
umask 077

out=out/dependent-replay
for artifact in commerce.dump recording.json report.json; do
    if [[ ! -s "$out/$artifact" ]]; then
        printf 'Missing %s. Run bash tests/dependent-replay.sh first.\n' "$out/$artifact" >&2
        exit 1
    fi
done

status=0
bin/stateproof verify --config examples/commerce/order-http-comparison.json \
    --workflow "$out/recording.json" --snapshot "$out/commerce.dump" \
    --out "$out/http-comparison-report.json" || status=$?
if [[ "$status" != 1 ]]; then
    printf 'Expected the PostgreSQL differences to produce exit 1, got %s\n' "$status" >&2
    exit 1
fi

python3 -I - "$out" <<'PY'
import json
import re
import sys
from pathlib import Path

directory = Path(sys.argv[1])
exact = json.loads((directory / "report.json").read_text())
compared = json.loads((directory / "http-comparison-report.json").read_text())
steps = ("create-order", "find-order")
ids = {"baseline": "baseline-order-1", "candidate": "candidate-order-1"}

assert len(exact["httpDifferences"]) == 2, exact
assert {change["stepId"] for change in exact["httpDifferences"]} == set(steps), exact
for change in exact["httpDifferences"]:
    for lane, order_id in ids.items():
        assert change[lane]["body"]["id"] == order_id, change
assert len(exact["databaseDifferences"]) == 2, exact
assert {tuple(change["key"]) for change in exact["databaseDifferences"]} == {
    (order_id,) for order_id in ids.values()
}, exact

assert compared["outcome"] == "regression", compared
assert compared["equivalentInitialState"] and compared["comparedSteps"] == 2, compared
for field in ("snapshotSha256", "baselineImageId", "candidateImageId"):
    assert compared[field] == exact[field], compared
assert compared["httpDifferences"] == [], compared
assert compared["databaseDifferences"] == exact["databaseDifferences"], compared

comparison = compared["comparison"]
assert re.fullmatch(r"[0-9a-f]{64}", comparison["sha256"]), comparison
matches = comparison["generatedIDMatches"]
assert len(matches) == 2 and {match["stepId"] for match in matches} == set(steps), matches
for match in matches:
    assert match["pointer"] == "/id" and match["output"] == "orderId", match
    for lane, order_id in ids.items():
        assert match[lane] == order_id, match

print("Verified both generated-ID HTTP matches with both original PostgreSQL differences intact.")
PY
