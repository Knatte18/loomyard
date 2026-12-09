"""Tally lens overlap and survival per fan from items.tsv.

Usage: python3 -I tally.py [items.tsv]

items.tsv holds one row per distinct finding of one fan round, with the lenses that raised it,
and one `none` row per lens fork that raised nothing; the report describes how the rows were judged.
Prints, per fan, a per-lens table and the best lens subset of each size by surviving findings covered.
"""

import csv
import itertools
import os
import sys
from collections import defaultdict

GATING = {"BLOCKING", "MEDIUM"}


def load_rows(path):
    with open(path, newline="") as handle:
        return [row for row in csv.DictReader(handle, delimiter="\t") if row["item"] != "note"]


def lens_list(row):
    return [] if row["lenses"] in ("", "-") else row["lenses"].split(",")


def tally_fan(fan, rows):
    rounds = defaultdict(set)
    findings = defaultdict(int)
    shared = defaultdict(int)
    survived = defaultdict(int)
    survived_alone = defaultdict(int)
    gating_alone = defaultdict(int)
    for row in rows:
        key = (row["run"], row["perch"], row["round"])
        lenses = lens_list(row)
        for lens in lenses:
            rounds[lens].add(key)
        if row["item"] == "none":
            continue
        for lens in lenses:
            findings[lens] += 1
            if len(lenses) > 1:
                shared[lens] += 1
            if row["survived"] == "yes":
                survived[lens] += 1
                if len(lenses) == 1:
                    survived_alone[lens] += 1
                    if row["severity"] in GATING:
                        gating_alone[lens] += 1

    items = [row for row in rows if row["item"] != "none"]
    lens_items = [row for row in items if lens_list(row)]
    fan_rounds = {(row["run"], row["perch"], row["round"]) for row in rows}
    runs = {row["run"] for row in rows}
    print(f"## {fan}")
    print(
        f"runs {len(runs)}, rounds {len(fan_rounds)}, items {len(items)}, "
        f"raised by a lens {len(lens_items)}, by two or more lenses "
        f"{sum(1 for row in lens_items if len(lens_list(row)) > 1)}, "
        f"surviving {sum(1 for row in items if row['survived'] == 'yes')}, "
        f"surviving lens items {sum(1 for row in lens_items if row['survived'] == 'yes')}"
    )
    print("lens\trounds\tfindings\tshared\tsurvived\tsurvived_alone\tgating_alone")
    for lens in sorted(rounds):
        print(
            f"{lens}\t{len(rounds[lens])}\t{findings[lens]}\t{shared[lens]}\t"
            f"{survived[lens]}\t{survived_alone[lens]}\t{gating_alone[lens]}"
        )

    surviving = [set(lens_list(row)) for row in lens_items if row["survived"] == "yes"]
    surviving_gating = [
        set(lens_list(row)) for row in lens_items if row["survived"] == "yes" and row["severity"] in GATING
    ]
    print("size\tbest subset\tsurviving covered\tgating covered")
    all_lenses = sorted(rounds)
    for size in range(1, len(all_lenses) + 1):
        best = max(
            itertools.combinations(all_lenses, size),
            key=lambda subset: (
                sum(1 for lenses in surviving if lenses & set(subset)),
                sum(1 for lenses in surviving_gating if lenses & set(subset)),
            ),
        )
        covered = sum(1 for lenses in surviving if lenses & set(best))
        covered_gating = sum(1 for lenses in surviving_gating if lenses & set(best))
        print(
            f"{size}\t{','.join(best)}\t{covered}/{len(surviving)}\t{covered_gating}/{len(surviving_gating)}"
        )
    print()


def main():
    default = os.path.join(os.path.dirname(os.path.abspath(__file__)), "items.tsv")
    rows = load_rows(sys.argv[1] if len(sys.argv) > 1 else default)
    by_fan = defaultdict(list)
    for row in rows:
        by_fan[row["fan"]].append(row)
    for fan in sorted(by_fan):
        tally_fan(fan, by_fan[fan])


if __name__ == "__main__":
    main()
