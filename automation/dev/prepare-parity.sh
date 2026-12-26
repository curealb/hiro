#!/usr/bin/env bash
# Prepare the local reference used by the Go session, CLI and SDK tests.
set -euo pipefail
cd "$(dirname "$0")/../.."
export PATH="$PWD/.upstream/tools/bin:$PATH"
case $#:$* in
  0:|1:--check|1:--mirror-only) ;;
  *) echo "Usage: $0 [--check|--mirror-only]" >&2; exit 2 ;;
esac

pin() { sed -n "s/^$1=//p" .upstream/pin; }
version=$(pin version)
commit=$(pin commit)
ref=$(pin ref)
node_pin=$(<.node-version)
[[ $(node --version) == "v$node_pin" ]] || { echo "Use Node $node_pin from .node-version" >&2; exit 1; }

if [[ $* != --check ]]; then
  # Git may hold the pin here as a local tag, or in a separate Pi checkout.
  source_repo=${PI_SOURCE_DIR:-$PWD}
  git -C "$source_repo" cat-file -e "$commit^{commit}" 2>/dev/null || {
    echo "Set PI_SOURCE_DIR to a local Pi checkout containing $commit" >&2
    exit 1
  }
  mirror=".upstream/v$version"
  stage=$(mktemp -d .upstream/.pin.XXXXXXXX)
  trap 'rm -rf -- "$stage"' EXIT
  git -C "$source_repo" archive "$commit" packages | tar -xf - -C "$stage"
  node automation/gen/pi-post-release-backports.mjs --verify-mirror "$stage"
  if [[ -e "$mirror" ]]; then
    diff -qr "$stage/packages" "$mirror/packages" || {
      echo "Existing mirror differs from $commit. Left it unchanged." >&2
      exit 1
    }
  else
    mkdir "$mirror"
    mv "$stage/packages" "$mirror/"
  fi
  printf '{"version":"%s","tag":"%s","commit":"%s"}\n' "$version" "$ref" "$commit" >"$stage/marker"
  mv "$stage/marker" "$mirror/.pig-upstream-source.json"
  if [[ ! -e .upstream/current && ! -L .upstream/current ]]; then
    ln -s "v$version" .upstream/current
  fi
fi

node - "$version" "$ref" "$commit" "$(pin package_version)" <<'JS'
const [version, tag, commit, pkg] = process.argv.slice(2)
const marker = require('./.upstream/current/.pig-upstream-source.json')
const installed = require('./.upstream/current/packages/coding-agent/package.json')
if (marker.version !== version || marker.tag !== tag || marker.commit !== commit || installed.version !== pkg) {
  throw new Error('Check .upstream/current against .upstream/pin')
}
JS
node automation/gen/pi-post-release-backports.mjs --verify-mirror .upstream/current
[[ $* != --mirror-only ]] || exit 0

for tool in go cargo python3 tmux npm; do
  command -v "$tool" >/dev/null || { echo "Missing $tool" >&2; exit 1; }
done
[[ $("${PIG_SBCL:-sbcl}" --version) == 'SBCL 2.6.9'* ]] || { echo "Use SBCL 2.6.9 on Linux" >&2; exit 1; }
if [[ $# == 0 ]]; then
  for package in extensions/sdk-ts ai/testdata/sdk; do
    npm --prefix "$package" ci --ignore-scripts --no-fund --no-audit
  done
  # The AI and TUI probes import TypeScript directly from the pinned Pi
  # checkout. Use the same packages as the installed coding agent without
  # adding files to the verified packages/ tree or replacing an existing link.
  if [[ ! -e "$mirror/node_modules" && ! -L "$mirror/node_modules" ]]; then
    ln -s ../../extensions/sdk-ts/node_modules/@earendil-works/pi-coding-agent/node_modules "$mirror/node_modules"
  fi
fi
node - "$(pin package_version)" <<'JS'
const installed = require('./extensions/sdk-ts/node_modules/@earendil-works/pi-coding-agent/package.json')
if (installed.version !== process.argv[2]) throw new Error('Reinstall the pinned Pi package')
const sdk = './ai/testdata/sdk'
for (const [name, version] of Object.entries(require(sdk + '/package.json').dependencies)) {
  const actual = require(sdk + '/node_modules/' + name + '/package.json').version
  if (version !== actual) throw new Error(name + ' requires ' + version + ', found ' + actual)
}
const mirror = './.upstream/current'
for (const [pkg, names] of Object.entries({
  ai: ['@earendil-works/pi-telemetry', 'partial-json'],
  tui: ['get-east-asian-width', 'marked', 'marked-cjk-friendly'],
})) {
  const deps = require(mirror + '/packages/' + pkg + '/package.json').dependencies
  for (const name of names) {
    const actual = require(mirror + '/node_modules/' + name + '/package.json').version
    if (deps[name] !== actual) throw new Error(name + ' requires ' + deps[name] + ', found ' + actual)
  }
}
JS
printf 'Verified Pi %s at %s with Node %s\n' "$version" "$commit" "$node_pin"
