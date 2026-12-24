# SPDX-License-Identifier: MIT
"""Download the pinned Harbor SWE-bench Verified task definitions, without images."""

import argparse
import asyncio
from pathlib import Path

from harbor.models.task.id import PackageTaskId
from harbor.tasks.client import TaskClient

from evodev import DATASETS, load_swe

SWE = DATASETS["swebench-verified"]


async def fetch(root):
    out = root / "swe-bench-verified"
    out.mkdir(parents=True, exist_ok=True)
    client = TaskClient()
    slots = asyncio.Semaphore(5)

    async def download(item):
        if (out / item.name / "task.toml").exists():
            return
        async with slots:
            for attempt in range(3):
                try:
                    await client.download_tasks(task_ids=[item], output_dir=out, export=True)
                    return
                except Exception:
                    if attempt == 2:
                        raise
                    await asyncio.sleep(2 ** attempt)

    async with asyncio.TaskGroup() as group:
        for name, item in SWE["tasks"].items():
            task = PackageTaskId(org=SWE["name"].split("/")[0], name=name, ref=item["ref"])
            group.create_task(download(task))
    tasks = load_swe(out)
    print(f"{len(tasks)} tasks in {out}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("root", type=Path)
    asyncio.run(fetch(parser.parse_args().root.resolve()))
