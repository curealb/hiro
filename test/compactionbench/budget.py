# SPDX-License-Identifier: MIT
"""Host-side DeepSeek streaming proxy. One ledger for the entire experiment."""

import asyncio
import json
import os
from contextlib import asynccontextmanager
from pathlib import Path
from tempfile import TemporaryDirectory

import aiohttp
from aiohttp import web

DEFAULT_MODEL = "deepseek/deepseek-flash"
# Peak CNY per million tokens: miss, hit (hundredths of a yuan), output.
RATES = {"deepseek/deepseek-flash": (2, 4, 8), "deepseek/deepseek-v4-pro": (9, 30, 27)}
ENDPOINT = "https://api.deepseek.com/chat/completions"
MAX_OUTPUT = 65_536
MAX_INPUT = 1 << 20
CNY = 1_000_000


def reservation(model):
    # Micro-yuan at peak rates for a full window with no cache hits.
    miss, _, output = RATES[model]
    return MAX_INPUT * miss + MAX_OUTPUT * output


def charge(usage, model=DEFAULT_MODEL):
    prompt = usage.get("prompt_tokens")
    output = usage.get("completion_tokens")
    hit = usage.get("prompt_cache_hit_tokens", 0)
    if (any(type(v) is not int for v in (prompt, output, hit))
            or not 0 <= hit <= prompt <= MAX_INPUT or not 0 <= output <= MAX_OUTPUT
            or usage.get("prompt_cache_miss_tokens", prompt - hit) != prompt - hit):
        raise ValueError("invalid usage")
    miss_rate, hit_rate, output_rate = RATES[model]
    return miss_rate * (prompt - hit) + (hit_rate * hit + 99) // 100 + output_rate * output


class Budget:
    def __init__(self, path: Path, limit: int, spent: int = 0, model: str = DEFAULT_MODEL):
        self.model = model
        self.reservation = reservation(model)
        self.path = path
        self.limit = limit
        self.pending = self.requests = 0
        self.spent = spent
        self.condition = asyncio.Condition()
        self.stop = None
        # Refuse to overwrite or implicitly grant fresh credit on restart.
        path.touch(mode=0o600, exist_ok=False)
        self.record("open", model=model, per_request=self.reservation)

    def record(self, event, **fields):
        row = dict(event=event, limit=self.limit, spent=self.spent, reserved=self.pending, **fields)
        with self.path.open("a") as f:
            f.write(json.dumps(row) + "\n")
            f.flush()
            os.fsync(f.fileno())

    async def reserve(self, job, request=None):
        async with self.condition:
            while not self.stop:
                if request is not None and (not request.transport or request.transport.is_closing()):
                    raise web.HTTPBadRequest(text="client left the queue")
                if self.spent + self.reservation > self.limit:
                    self.stop = "budget"
                    self.record("stop", reason=self.stop)
                    break
                if self.spent + self.pending + self.reservation <= self.limit:
                    self.pending += self.reservation
                    self.requests += 1
                    self.record("reserve", request=self.requests, job=job)
                    return self.requests
                await self.condition.wait()
        raise web.HTTPBadRequest(text="benchmark stopped: " + self.stop)

    async def settle(self, request_id, usage):
        async with self.condition:
            self.pending -= self.reservation
            try:
                cost = charge(usage, self.model)
            except (AttributeError, ValueError):
                # Even a cancelled client may already have incurred charges.
                self.stop = "unconfirmed_usage"
                cost = self.reservation
            self.spent += cost
            if self.spent + self.reservation > self.limit and not self.stop:
                self.stop = "budget"
            self.record("settle", request=request_id, charge=cost, reason=self.stop)
            self.condition.notify_all()


def payload(data, model=DEFAULT_MODEL):
    if (not isinstance(data, dict) or data.get("model") != model.removeprefix("deepseek/") or data.get("stream") is not True
            or data.get("n", 1) != 1 or "max_completion_tokens" in data
            or any(not isinstance(t, dict) or t.get("type") != "function" for t in data.get("tools", []))):
        raise web.HTTPBadRequest(text="unsupported model or request")
    count = data.get("max_tokens", MAX_OUTPUT)
    if type(count) is not int or count <= 0:
        raise web.HTTPBadRequest(text="invalid token limit")
    data["max_tokens"] = min(count, MAX_OUTPUT)
    data["stream_options"] = {"include_usage": True}
    return data


@asynccontextmanager
async def gateway(budget, job, key):
    async def forward(request):
        data = payload(await request.json(), budget.model)
        request_id = await budget.reserve(job, request)
        usage = None
        try:
            async with client.post(ENDPOINT, json=data, allow_redirects=False,
                                   headers={"Authorization": "Bearer " + key}) as upstream:
                if upstream.status != 200:
                    raise web.HTTPBadRequest(text=f"DeepSeek returned HTTP {upstream.status}")
                response = web.StreamResponse(headers={"Content-Type": "text/event-stream"})
                # After forwarding, even a cancelled client can be billed.
                # Drain the upstream stream for its final usage in that case.
                try:
                    await response.prepare(request)
                except ConnectionError:
                    response = None
                async for line in upstream.content:
                    if line.startswith(b"data:"):
                        chunk = line[5:].strip()
                        if chunk and chunk != b"[DONE]":
                            packet = json.loads(chunk)
                            if packet.get("usage") is not None:
                                usage = packet["usage"]
                    if response is not None:
                        try:
                            await response.write(line)
                        except ConnectionError:
                            response = None
                return response if response is not None else web.Response(status=499)
        finally:
            await asyncio.shield(budget.settle(request_id, usage))

    app = web.Application(client_max_size=32 << 20)
    app.router.add_post("/chat/completions", forward)
    runner = web.AppRunner(app, access_log=None)
    async with aiohttp.ClientSession(trust_env=True, timeout=aiohttp.ClientTimeout(total=1800),
                                     read_bufsize=1 << 20) as client:
        with TemporaryDirectory(prefix="pig-api-") as directory:
            await runner.setup()
            try:
                socket = Path(directory) / "api.sock"
                await web.UnixSite(runner, str(socket)).start()
                # The parent is private on the host. Mount only this directory.
                yield directory
            finally:
                await runner.cleanup()
