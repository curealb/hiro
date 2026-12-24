# SPDX-License-Identifier: MIT
"""One persistent compactionbench process per Harbor Docker trial."""

import asyncio
import contextlib
import json
import os
import re
from pathlib import Path

import certifi
from harbor.agents.base import BaseAgent
from harbor.agents.capabilities import AgentCapabilities
from harbor.environments.docker.docker import DockerEnvironment
from harbor.models.agent.context import AgentContext
from harbor.models.task.task import Task


RUNNER = "/tmp/pig-compactionbench"
METRICS = "/tmp/pig-metrics.json"
SNAPSHOTS = "/tmp/pig-snapshots"
CA_BUNDLE = "/tmp/pig-ca.pem"
IDENTITY = ("session_id", "model", "strategy", "context_window", "thinking_level")


class PiG(BaseAgent):
    capabilities = AgentCapabilities(resume=True)

    @staticmethod
    def name() -> str:
        return "pig-compactionbench"

    def version(self) -> str:
        return "1"

    def __init__(self, *, runner, strategy, window, key_env, budgeted=False, snapshots=False, **kwargs):
        super().__init__(**kwargs)
        self.runner = Path(runner)
        self.strategy = strategy
        self.window = int(window)
        self.key_env = key_env
        self.budgeted = budgeted
        self.snapshots = snapshots
        self.process = None
        self.pid = None
        self.turn = 0
        self.identity = None
        self.previous_usage = {}

    async def setup(self, environment: DockerEnvironment) -> None:
        if not isinstance(environment, DockerEnvironment):
            raise ValueError("PiG requires Harbor's Linux Docker environment")
        if self.strategy == "full":
            probe = await environment.exec("bwrap --ro-bind / / --unshare-net -- /bin/true")
            if probe.return_code:
                raise RuntimeError("full requires working bwrap inside the task container")
        task = Task(environment.environment_dir.parent)
        self.steps = [s.name for s in task.config.steps or []]
        if not self.steps:
            self.steps = ["task"]
        self.timeout = int(task.config.agent.timeout_sec or 1800)
        await environment.upload_file(self.runner, RUNNER)
        result = await environment.exec(f"chmod 755 {RUNNER}")
        if result.return_code:
            raise RuntimeError("cannot install the PiG runner")
        # Some of the Ubuntu task images only install a compiler. Give the
        # runner public roots for HTTPS without modifying the system trust store.
        certs = await environment.exec("test -s /etc/ssl/certs/ca-certificates.crt")
        self.needs_ca = certs.return_code != 0
        if self.needs_ca:
            await environment.upload_file(certifi.where(), CA_BUNDLE)

    async def _start(self, environment: DockerEnvironment) -> None:
        # Harbor exec() closes stdin after each command. Resolve the main service
        # with the pinned Harbor compose helper and attach one duplex pipe.
        result = await environment._run_docker_compose_command(["ps", "-q", "main"])
        container = (result.stdout or "").strip()
        if not re.fullmatch(r"[0-9a-f]{12,64}", container):
            raise RuntimeError("expected exactly one Harbor main container")

        args = ["docker", "exec", "-i"]
        if self.needs_ca:
            args.extend(["--env", f"SSL_CERT_FILE={CA_BUNDLE}"])
        if environment.default_user is not None:
            args.extend(["--user", str(environment.default_user)])
        if environment.task_env_config.workdir:
            args.extend(["--workdir", environment.task_env_config.workdir])
        env = os.environ.copy()
        flags = ["-snapshot-dir", SNAPSHOTS] if self.snapshots else []
        if self.budgeted:
            env["DEEPSEEK_API_KEY"] = "host-gateway"
            args.extend(["--env", "DEEPSEEK_API_KEY"])
            flags.extend(["-gateway-socket", "/run/pig-budget/api.sock"])
        elif self.model_name == "test-faux/faux-1":
            env["PIG_TEST_FAUX"] = "1"
            args.extend(["--env", "PIG_TEST_FAUX"])
        else:
            # Only forward this key. Never interpolate the value into argv or job files.
            if not re.fullmatch(r"[A-Za-z_][A-Za-z0-9_]*", self.key_env):
                raise ValueError("invalid key environment variable name")
            key = self._get_env(self.key_env)
            if not key:
                raise ValueError(f"missing {self.key_env}")
            env[self.key_env] = key
            args.extend(["--env", self.key_env])
        # docker exec's local PID is not the runner PID. Return the in-container
        # PID before exec so we can signal the runner on a Harbor timeout.
        self.process = await asyncio.create_subprocess_exec(
            *args, container, "bash", "-c", 'echo "$$"; exec "$@"', "pig",
            RUNNER, "-cwd", ".", "-model", self.model_name,
            "-strategy", self.strategy, "-window", str(self.window),
            "-timeout", f"{self.timeout}s", "-metrics", METRICS, "-report-usage", *flags,
            stdin=asyncio.subprocess.PIPE, stdout=asyncio.subprocess.PIPE,
            limit=16 << 20, env=env,
        )

    async def run(self, instruction, environment, context):
        if self.turn or self.process is not None:
            raise RuntimeError("repeated run() would reset the session; enable resume_trajectory")
        await self._start(environment)
        await self._step(instruction, environment, context)

    async def resume(self, instruction, environment, context):
        if not self.process or self.process.returncode is not None or self.turn >= len(self.steps):
            raise RuntimeError("no active PiG session to resume")
        await self._step(instruction, environment, context)

    async def _abort(self, environment):
        process = self.process
        process.stdin.close()
        if process.returncode is None and self.pid:
            with contextlib.suppress(Exception):
                await environment.exec(
                    f"test /proc/{self.pid}/exe -ef {RUNNER} && kill -TERM {self.pid}",
                    timeout_sec=5,
                )
        try:
            await asyncio.wait_for(process.communicate(), timeout=5)
        except TimeoutError:
            if process.returncode is None:
                process.kill()
            await process.wait()
        await environment.exec(
            self._export_snapshots() + f"test ! -s {METRICS} || mv {METRICS} /logs/agent/metrics.json",
            timeout_sec=5,
        )

    def _export_snapshots(self):
        if not self.snapshots:
            return ""
        return f"if test -d {SNAPSHOTS}; then mv {SNAPSHOTS} /logs/agent/snapshots || exit 1; fi; "

    async def _finish(self, environment):
        process = self.process
        process.stdin.close()
        code = await asyncio.wait_for(process.wait(), timeout=75)
        # Only publish a completed file. Harbor archives /logs/agent after each
        # step and copies earlier files forward when resume_trajectory is set.
        result = await environment.exec(
            self._export_snapshots() + f"mv {METRICS} /logs/agent/metrics.json && cat /logs/agent/metrics.json"
        )
        if code or result.return_code:
            raise RuntimeError(f"PiG runner exited {code}, metrics export exited {result.return_code}")
        report = json.loads(result.stdout)
        self._check_identity(report)
        if report["status"] != "ok" or len(report["turns"]) != self.turn:
            raise RuntimeError("incomplete PiG metrics")
        return report["usage"]["total"]

    def _check_identity(self, data):
        identity = {key: data[key] for key in IDENTITY}
        if (
            not data["session_id"] or data["model"] != self.model_name
            or data["strategy"] != self.strategy
            or (self.window and data["context_window"] != self.window)
            or (self.identity and self.identity != identity)
        ):
            raise RuntimeError("PiG session or experiment settings changed")
        self.identity = identity

    async def _step(self, instruction: str, environment, context: AgentContext):
        self.turn += 1
        process = self.process
        try:
            if self.turn == 1:
                self.pid = int(await process.stdout.readline())
            # A prompt is JSON data on stdin, never a shell argument.
            process.stdin.write(json.dumps({"prompt": instruction}, ensure_ascii=False).encode() + b"\n")
            await process.stdin.drain()
            line = await process.stdout.readline()
            if not line:
                raise RuntimeError(f"PiG exited before replying to step {self.turn}")
            response = json.loads(line)
            if response["turn"] != self.turn:
                raise RuntimeError("out-of-order PiG reply")
            self._check_identity(response)
            context.metadata = {
                "step": self.steps[self.turn - 1],
                "turn": self.turn,
                **self.identity,
            }
            total = response["usage"]
            if self.turn == len(self.steps):
                total = await self._finish(environment)
            self._record_usage(context, total)
        except (Exception, asyncio.CancelledError):
            # Preserve the original failure even if Harbor has stopped Docker.
            with contextlib.suppress(Exception):
                await self._abort(environment)
            raise

    def _record_usage(self, context, total):
        # The final checkpoint includes memory work drained after the last reply.
        def delta(key):
            return total[key] - self.previous_usage.get(key, 0)

        context.n_cache_tokens = delta("cache_read")
        context.n_input_tokens = delta("input") + delta("cache_read") + delta("cache_write")
        context.n_output_tokens = delta("output")
        context.cost_usd = delta("cost_usd")
        self.previous_usage = total
