"""Compose a fresh offline blueprint from shipped synthetic fixtures."""

import argparse
import shutil
from pathlib import Path

HERE = Path(__file__).resolve().parent
BASE = HERE.parent / "cloud-platform" / "input-files"
REPLACED = {
    "addon-bindings/cluster-management.yaml",
    "addon-bindings/data-foundation.yaml",
    "clusters/ceph-stretch/pools/fdf-ocp-east-rbd.yaml",
    "clusters/ceph-stretch/pools/fdf-ocp-west-rbd.yaml",
}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("output", type=Path, help="new directory outside the examples")
    parser.add_argument("--policy", action="store_true", help="include the Fleet pair")
    parser.add_argument("--protect", action="store_true", help="enroll the orders placement")
    parser.add_argument("--passive", action="store_true", help="include preview passive restore")
    args = parser.parse_args()
    if args.protect and not args.policy:
        parser.error("--protect requires --policy")
    dest = args.output.resolve()
    if dest.is_relative_to(HERE.parent):
        parser.error("keep generated blueprints outside examples")
    stages = [BASE, HERE / "storage", HERE / "hubs"]
    for key in ("policy", "protect", "passive"):
        if getattr(args, key):
            stages.append(HERE / key)
    dest.mkdir(mode=0o700)
    for stage in stages:
        for source in sorted(stage.rglob("*.yaml")):
            relative = source.relative_to(stage)
            if stage == BASE and relative.as_posix() in REPLACED:
                continue
            target = dest / relative if stage == BASE else dest / stage.name / relative
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(source, target)


if __name__ == "__main__":
    main()
