#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Task-only v2 release, with the upstream archive and task names intact.
set -euo pipefail
root=${1:?usage: bash fetch_evodev.sh DIRECTORY}
mkdir -p -- "$root"
archive="$root/evocodebench_wotraj.tar.zst"
lock="$(dirname "$0")/datasets.lock.json"
read -r revision sha < <(python3 -c '
import json, sys
data = json.load(open(sys.argv[1]))["evodev"]
print(data["revision"], data["archive_sha256"])
' "$lock")
if [[ -e "$root/evocodebench_wotraj" ]]; then
    echo "task directory already exists in $root" >&2
    exit 1
fi
if [[ ! -f "$archive" ]]; then
    curl -fLsS --retry 2 --retry-all-errors -C - \
        "https://huggingface.co/datasets/eachsheep/EvoDev-Bench/resolve/$revision/archives/evocodebench_wotraj.tar.zst" \
        -o "$archive.part"
    mv -- "$archive.part" "$archive"
fi
printf '%s  %s\n' "$sha" "$archive" | sha256sum -c -
tar --zstd --no-same-owner -xf "$archive" -C "$root"
