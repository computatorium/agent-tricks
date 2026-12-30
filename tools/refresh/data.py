#!/usr/bin/env python3
"""Check bundled data offline or preview a refresh using ax's own feed readers."""

import argparse
import json
import math
import os
from pathlib import Path
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[2]
INTERNAL = ROOT / "internal"
RATINGS = INTERNAL / "ratings"
PACKAGES = (
    "./internal/provider", "./internal/catalog", "./internal/core",
    "./internal/ratings/...", "./internal/usage", "./internal/host",
)
CHECKS = "Test(Bundled|Registry|PricedCurrent|RoleDefaults|FamilyRules|DefaultPricerCovers)"
INPUTS = {
    "prices": {"--models-file": "models.json", "--router-file": "openrouter.json"},
    "scores": {"--archive": "benchmark_data.zip"},
}


def unique_object(pairs):
    result = {}
    for key, value in pairs:
        if key in result:
            raise ValueError(f"duplicate JSON key {key!r}")
        result[key] = value
    return result


def finite_number(number):
    value = float(number)
    if not math.isfinite(value):
        raise ValueError(f"invalid number {number}")
    return value


def read_json(path):
    try:
        return json.loads(
            path.read_bytes(), object_pairs_hook=unique_object,
            parse_float=finite_number, parse_constant=finite_number,
        )
    except ValueError as exc:
        raise ValueError(f"{path.name} has invalid data, {exc}") from exc


def check(overlay=None):
    for path in sorted(INTERNAL.rglob("*.json")):
        if "testdata" not in path.parts and not path.parent.name.startswith("."):
            read_json(path)
    command = ["go", "test", "-run", CHECKS]
    if overlay:
        command += ["-overlay", str(overlay)]
    subprocess.run([*command, *PACKAGES], cwd=ROOT, check=True)


def candidate(args, original, staged):
    # The same Go updater serves installed users and source checkouts.
    staged.write_bytes(original)
    output = "--scores" if args.action == "scores" else "--output"
    command = ["go", "run", "./tools/refresh", args.action, output, str(staged)]
    if args.from_dir:
        for flag, name in INPUTS[args.action].items():
            path = args.from_dir.resolve() / name
            if path.suffix == ".json":
                read_json(path)
            command += [flag, str(path)]
    if args.as_of:
        command += ["--as-of", args.as_of]
    subprocess.run(command, cwd=ROOT, check=True)


def review(action, before, after):
    if not isinstance(after, list) or not after:
        raise ValueError("the proposed snapshot has no rows")
    if max(r["as_of"] for r in after) < max(r["as_of"] for r in before):
        raise ValueError("the proposed snapshot predates the current data")
    if action == "prices":
        def routes(rows):
            return {(r["provider"], r.get("route", r["provider"])) for r in rows
                    if not r.get("archived")}

        missing = routes(before) - routes(after)
        if missing:
            raise ValueError(f"missing provider routes {sorted(missing)}")
        archived = sum(bool(r.get("archived")) for r in after)
        print(f"{len(after) - archived} listed models, {archived} historical rows retained")
    print(f"{action} has {len(after)} proposed rows and {len(before)} existing rows")


def publish(target, staged, original):
    # The temporary directory shares a filesystem with the target.
    lock = target.parent / ".refresh.lock"
    lock.mkdir()
    try:
        if target.read_bytes() != original:
            raise ValueError(f"{target.name} changed during refresh, retry with the new file")
        os.replace(staged, target)
    finally:
        lock.rmdir()


def refresh(args, folder):
    target = RATINGS / f"{args.action}.json"
    staged = folder / target.name
    original = target.read_bytes()
    candidate(args, original, staged)
    review(args.action, read_json(target), read_json(staged))
    overlay = folder / "overlay.json"
    overlay.write_text(json.dumps({"Replace": {str(target): str(staged)}}), encoding="utf-8")
    check(overlay)
    if not args.write:
        print("Preview only. Add --write to publish the checked snapshot.")
        return
    publish(target, staged, original)
    print(f"Updated {target.relative_to(ROOT)}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", nargs="?", choices=["check", *INPUTS], default="check")
    parser.add_argument("--write", action="store_true", help="replace a snapshot after validation")
    parser.add_argument(
        "--from-dir", type=Path,
        help="read models.json and openrouter.json or benchmark_data.zip offline",
    )
    parser.add_argument("--as-of", help="source date (YYYY-MM-DD), required for saved feeds")
    args = parser.parse_args()
    if args.action == "check":
        if args.from_dir or args.as_of or args.write:
            parser.error("choose prices or scores to refresh data")
        check()
        return
    if args.from_dir and not args.as_of:
        parser.error("give --as-of so saved feeds keep their source date")
    with tempfile.TemporaryDirectory(prefix=".refresh-", dir=RATINGS) as directory:
        refresh(args, Path(directory))


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError, KeyError, TypeError, subprocess.CalledProcessError) as error:
        sys.exit(f"Data check failed. {error}")
