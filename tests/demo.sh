#!/usr/bin/env bash
set -euo pipefail
umask 077

out=out/demo
fixture=examples/commerce
mkdir -p "$out"

python3 -I - "$fixture/config.json" "$out/control-config.json" <<'PY'
import json
import sys
from pathlib import Path

config = json.loads(Path(sys.argv[1]).read_text())
config["candidateImage"] = config["baselineImage"]
Path(sys.argv[2]).write_text(json.dumps(config))
PY

bin/stateproof snapshot --seed "$fixture/seed.sql" --out "$out/commerce.dump"
bin/stateproof record --config "$fixture/config.json" --script "$fixture/refund-workflow.json" \
    --snapshot "$out/commerce.dump" --out "$out/recording.json"

verify() {
    local expected="$1" config="$2" report="$3" status=0
    bin/stateproof verify --config "$config" --workflow "$out/recording.json" \
        --snapshot "$out/commerce.dump" --out "$report" || status=$?
    if [[ "$status" != "$expected" ]]; then
        printf 'Expected verification exit %s, got %s\n' "$expected" "$status" >&2
        return 1
    fi
}

verify 0 "$out/control-config.json" "$out/control.json"
verify 1 "$fixture/config.json" "$out/regression.json"
verify 1 "$fixture/config.json" "$out/repeated.json"

python3 -I - "$out" <<'PY'
import json
import sys
from pathlib import Path

directory = Path(sys.argv[1])
def load(name):
    return json.loads((directory / name).read_text())

control, regression, repeated = map(load, ("control.json", "regression.json", "repeated.json"))
recording = load("recording.json")
assert [step["response"]["status"] for step in recording["steps"]] == [201, 200], recording
assert all(step["response"]["body"]["amountCents"] == 300 for step in recording["steps"]), recording
for report in (control, regression, repeated):
    assert report["equivalentInitialState"], report
    assert report["comparedSteps"] == 2, report
    assert report["httpDifferences"] == [], report
    assert report["snapshotSha256"] == recording["snapshotSha256"], report
    assert report["baselineImageId"] == recording["baselineImageId"], report
assert control["outcome"] == "equivalent" and control["databaseDifferences"] == [], control
assert control["candidateImageId"] == control["baselineImageId"], control
assert regression["outcome"] == "regression", regression
assert regression["candidateImageId"] != regression["baselineImageId"], regression
assert regression == repeated, repeated
change, = regression["databaseDifferences"]
assert change["table"] == "public.payments" and change["key"] == ["payment-1"], change
assert change["keyColumns"] == ["payment_id"], change
assert change["baselineOperation"] == change["candidateOperation"] == "update", change
assert [change[version]["refunded_cents"] for version in ("before", "baseline", "candidate")] == [0, 300, 600], change
print("Verified matching HTTP responses and the repeated payment regression (300 vs 600 cents).")
PY
