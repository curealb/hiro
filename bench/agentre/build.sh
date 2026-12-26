#!/usr/bin/env bash
# Build both trial executables from the same working tree, replacing only
# the agent package for the PiG control. No edits to the checkout or index.
set -euo pipefail
out=${1:?pass a new output directory}
mkdir -- "$out"
out=$(cd "$out" && pwd)
cd "$(git rev-parse --show-toplevel)"
base=1af518d5ef027b1555fa7d7176b691d804be245d
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
git archive "$base" agent | tar -x -C "$tmp"
python3 - "$tmp" <<'PY'
import json
import sys
from pathlib import Path

tmp = Path(sys.argv[1])
root = Path.cwd()
def sources(path):
    return {p.relative_to(path) for p in (path / "agent").rglob("*.go") if not p.name.endswith("_test.go")}

if sources(root) != sources(tmp):
    sys.exit("PiG and hiro have different agent package layouts; review the control before running")
files = {str(root/p): str(tmp/p) for p in sources(tmp)}
(tmp / "overlay.json").write_text(json.dumps({"Replace":files}))
PY
export GOTOOLCHAIN=local
go build -o "$out/hiro" ./bench/agentre
go build -overlay="$tmp/overlay.json" -ldflags="-X main.buildArm=pig" -o "$out/pig" ./bench/agentre
