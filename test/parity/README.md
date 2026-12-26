# Parity test data

Hiro's Go tests run the command line, session store and extension host against
fixtures from [PiG at ac03ccbed2](https://github.com/Pi-in-Go/PiG/tree/ac03ccbed2a909bb7b63d1c4754feb7c31d916fa).
The fixtures are covered by the [MIT license](../../LICENSE). They target
Pi 1.10.0 and use local fake providers. Keep the fixture paths stable because
several packages run the same scenarios.

Use the Node release in `.node-version` and run
`npm --prefix extensions/sdk-ts ci --ignore-scripts` before running the probes.
`node test/parity/testdata/test-faux-provider.test.mjs` checks the fake provider
directly. The header probe uses the same local Pi installation by default and
checks its version before comparing results.
