"""Generate a local staged deployment plan from a pseudonymous MDM inventory."""
import argparse
import csv
import hashlib
import io
import json
import re
from pathlib import Path

COLUMNS = ["device_alias", "platform", "build", "group"]
RINGS = ("pilot", "wave", "stable")
TARGET = 80200


def plan(raw, through, verified, floor, halt):
    if not 70000 <= floor <= TARGET or len(raw) > 4 * 1024 * 1024:
        raise ValueError("Unsupported build or inventory size")
    reader = csv.DictReader(io.StringIO(raw.decode("utf-8-sig"), newline=""), strict=True)
    if reader.fieldnames != COLUMNS or through not in RINGS:
        raise ValueError("Check inventory schema and target cohort")
    devices = {}
    for item in reader:
        name, os, build, group = [item[k] or "" for k in COLUMNS]
        if (None in item or len(devices) >= 10000 or name in devices
                or not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_-]{0,47}", name)
                or os not in ("android", "ios") or group not in RINGS
                or not re.fullmatch(r"[78][0-9]{4}", build)):
            raise ValueError(f"Invalid or duplicate inventory entry at row {reader.line_num}")
        devices[name] = (os, int(build), group)
    if not devices:
        raise ValueError("No devices")
    earlier = set(RINGS[:RINGS.index(through)])
    manifest = hashlib.sha256(raw).hexdigest()
    if not halt and earlier:
        if manifest != verified:
            raise ValueError("Prior wave verification must match this exact inventory digest")
        for os in {p for p, b, g in devices.values() if g == through}:
            for wave in earlier:
                builds = [b for p, b, g in devices.values() if p == os and g == wave]
                if not builds or any(b != TARGET for b in builds):
                    raise ValueError("Verify a complete earlier cohort on each platform")
    rows = []
    for name, (os, build, group) in sorted(devices.items()):
        action = "wait"
        if halt:
            action = "pause"
        elif build > TARGET:
            action = "manual_review"
        elif build == TARGET:
            action = "current"
        elif group == through:
            action = "stage_apk" if os == "android" else "verify_team_signature"
        rows.append(dict(device_alias=name, platform=os, build=build, group=group,
                         meets_floor=build >= floor, action=action))
    return dict(target=TARGET, floor=floor, inventory_sha256=manifest, devices=rows)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("inventory", type=Path)
    parser.add_argument("--through", choices=RINGS, default="pilot")
    parser.add_argument("--verified-inventory-sha256")
    parser.add_argument("--floor", type=int, default=80200)
    parser.add_argument("--halt", action="store_true")
    args = parser.parse_args()
    with args.inventory.open("rb") as stream:
        raw = stream.read(4 * 1024 * 1024 + 1)
    try:
        result = plan(raw, args.through, args.verified_inventory_sha256, args.floor, args.halt)
    except (csv.Error, ValueError, UnicodeError):
        parser.error("Check schema, aliases, build range and approval of previous cohorts")
    print(json.dumps(result, indent=2))


if __name__ == "__main__":
    main()
