# Parity test data

Hiro's Go tests run the command line, session store and extension host against
fixtures from [PiG at ac03ccbed2](https://github.com/Pi-in-Go/PiG/tree/ac03ccbed2a909bb7b63d1c4754feb7c31d916fa).
The fixtures are covered by the [MIT license](../../LICENSE). They target
Pi 1.10.0 and use local fake providers. Keep the fixture paths stable because
several packages run the same scenarios.

## Preparing a Linux or WSL checkout

Use the Go release in `go.mod`, the Node release in `.node-version` with npm,
Python 3, Cargo, tmux and SBCL 2.6.9. The TUI attachment tests also need
a version of `fd` that marks directories with a trailing slash. We verified
fd 10.3.0. The tests prefer tools in `.upstream/tools/bin` when that directory
exists. Git ignores it, and the installed CLI and normal shell are unchanged.

The preparation script reads the exact Pi commit from `.upstream/pin`. It
extracts the packages from local Git objects and verifies their contents
before recording provenance. If the commit is missing, set `PI_SOURCE_DIR`
to the absolute path of an existing Pi checkout containing that commit.
The script leaves a conflicting mirror in place and reports the difference.

Run these commands at the repository root. The first command installs the
locked npm dependencies under `extensions/sdk-ts` and `ai/testdata/sdk`.
It links the coding agent's dependencies beside the mirrored Pi packages for
the AI and TUI source probes. An existing `node_modules` in the mirror is
checked in place.

```sh
automation/dev/prepare-parity.sh
automation/dev/prepare-parity.sh --check
GOTOOLCHAIN=local go test -count=1 -timeout=40m ./coding
GOTOOLCHAIN=local go test -short -count=1 -timeout=50m ./coding/cli ./internal/codingagent
GOTOOLCHAIN=local go test -race -count=1 -timeout=75m ./ai ./tui
```

Use `--mirror-only` to prepare the source without reinstalling npm packages.
`node test/parity/testdata/test-faux-provider.test.mjs` checks the fake
provider directly. The header probe uses the same local Pi installation by
default and checks its version before comparing results.

### Optional local toolchains

If `fd` is missing or drops the slash on directories (as in 8.3.1), install
the verified release for this checkout only. The tests prefer this copy.

```sh
cargo install --locked --version 10.3.0 --root "$PWD/.upstream/tools" fd-find
```

With nvm, `nvm install` in the repository reads `.node-version`. To keep
using a different Node in your shell, link the installed pair into the
checkout before switching back.

```sh
mkdir -p .upstream/tools/bin
ln -s "$(command -v node)" .upstream/tools/bin/node
ln -s "$(command -v npm)" .upstream/tools/bin/npm
```

If the prebuilt SBCL needs a newer glibc than the host provides, build
[SBCL 2.6.9](https://www.sbcl.org/platform-table.html) locally. This requires
a working bootstrap SBCL, a C compiler, make and the zstd development headers.
Set `SBCL_SOURCE` to the extracted source directory. The upstream source
archive has SHA-256 `c6fd1d735570eb4ff34caf9609988ca77ed0bd12b55d09a4fed075be890da513`.

```sh
prefix="$PWD/.upstream/tools"
(cd "$SBCL_SOURCE" && sh make.sh --prefix="$prefix" --fancy && INSTALL_ROOT="$prefix" sh install.sh)
```

Regenerating the embedded SDKs also requires the pinned zstd 1.5.5 CLI.
Set `PIG_ZSTD` to its absolute path when running the generators.
