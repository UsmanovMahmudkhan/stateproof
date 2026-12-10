#!/usr/bin/env bash
set -euo pipefail
umask 077

out=out/dependent-replay
fixture=examples/commerce
mkdir -p "$out"

bin/stateproof snapshot --seed "$fixture/seed.sql" --out "$out/commerce.dump"
bin/stateproof record --config "$fixture/order-config.json" --script "$fixture/order-workflow.json" \
    --snapshot "$out/commerce.dump" --out "$out/recording.json"

status=0
bin/stateproof verify --config "$fixture/order-config.json" --workflow "$out/recording.json" \
    --snapshot "$out/commerce.dump" --out "$out/report.json" || status=$?
if [[ "$status" != 1 ]]; then
    printf 'Expected exact comparison to report differences with exit 1, got %s\n' "$status" >&2
    exit 1
fi

python3 -I - "$out" <<'PY'
import json
import sys
from pathlib import Path

directory = Path(sys.argv[1])
recording = json.loads((directory / "recording.json").read_text())
report = json.loads((directory / "report.json").read_text())

assert recording["version"] == 2, recording
create, lookup = recording["steps"]
assert create["response"]["status"] == 201, create
assert lookup["request"]["path"] == "/orders/{{orderId}}", lookup
assert lookup["response"]["status"] == 200, lookup
assert lookup["response"]["body"] == create["response"]["body"], lookup

assert report["outcome"] == "regression", report
assert report["equivalentInitialState"] and report["comparedSteps"] == 2, report
create_diff, lookup_diff = report["httpDifferences"]
assert create_diff["stepId"] == "create-order" and lookup_diff["stepId"] == "find-order", report
for lane in ("baseline", "candidate"):
    created = create_diff[lane]
    found = lookup_diff[lane]
    assert created["status"] == 201 and found["status"] == 200, report
    assert found["body"] == created["body"] == {"id": f"{lane}-order-1", "totalCents": 1250}, report

assert len(report["databaseDifferences"]) == 2, report
for lane, other in (("baseline", "candidate"), ("candidate", "baseline")):
    order_id = f"{lane}-order-1"
    change, = (difference for difference in report["databaseDifferences"] if difference["key"] == [order_id])
    assert change["table"] == "public.orders" and change[other] is None, change
    assert change[lane] == {"id": order_id, "total_cents": 1250}, change

print("Verified that both lanes retrieved their own generated order ID.")
PY
