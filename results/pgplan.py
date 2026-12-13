"""pgplan.py OUT: the planning time PostgreSQL's constraint_exclusion = on adds
to the ordinary-filter predicates, measured with delphi -plan-time.

Each run is a fresh delphi process that plans every predicate REPEAT times
in one session after a warm-up. The arms run interleaved in a shuffled order
for ROUNDS rounds. The default arm runs twice, so the gap between its two
copies measures the noise. DELPHI names the delphi binary."""
import json
import os
import random
import statistics
import subprocess
import sys
import tempfile

HERE = os.path.dirname(os.path.abspath(__file__))
BOOLEAN = os.path.join(HERE, "../probes/boolean-minimization")
sys.path.insert(0, BOOLEAN)
from generate import ordinary

ROUNDS, REPEAT, SIZES = 7, 200, (2, 8, 32, 128)
ARMS = {"default-a": "plain", "default-b": "plain", "on": "exclusion:setup=constraint-exclusion.sql"}


def main(out):
  random.seed(1)
  delphi = os.environ.get("DELPHI", "delphi")
  if os.sep in delphi:
    delphi = os.path.abspath(delphi)
  setup = open(os.path.join(BOOLEAN, "probes.sql")).read().split("\n---\n")[0]
  with tempfile.NamedTemporaryFile("w", suffix=".sql", dir=BOOLEAN, delete=False) as f:
    f.write(setup + "\n---\n" + "".join("SELECT count(*) FROM t WHERE %s;\n" % ordinary(n) for n in SIZES))
  medians = {(n, arm): [] for n in SIZES for arm in ARMS}
  version = ""
  try:
    arms = list(ARMS)
    for r in range(ROUNDS):
      random.shuffle(arms)
      for arm in arms:
        lines = subprocess.run([delphi, "-plan-time", str(REPEAT), "-variant", ARMS[arm], "postgres", f.name],
                               cwd=BOOLEAN, capture_output=True, text=True, check=True).stdout.splitlines()
        for n, line in zip(SIZES, lines):
          row = json.loads(line)
          version = row["version"]
          medians[n, arm].append(statistics.median(row["plan_us"]))
      print("round %d of %d, load %.1f" % (r + 1, ROUNDS, os.getloadavg()[0]), flush=True)
  finally:
    os.remove(f.name)
  print("PostgreSQL", version)
  print("| Atoms | Default, run A (µs) | Default, run B (µs) | constraint_exclusion on (µs) | Added by the setting (µs) |")
  print("|---|---|---|---|---|")
  for n in SIZES:
    cells = ["%.1f (%.1f to %.1f)" % (statistics.median(v), min(v), max(v)) for v in (medians[n, arm] for arm in ARMS)]
    base = statistics.median(medians[n, "default-a"] + medians[n, "default-b"])
    cells.append("%.1f" % (statistics.median(medians[n, "on"]) - base))
    print("| %d | %s |" % (n, " | ".join(cells)))
  json.dump({"version": version, "rounds": ROUNDS, "repeat": REPEAT,
             "median_us": {"%d %s" % k: v for k, v in medians.items()}},
            open(os.path.join(out, "pgplan.json"), "w"), indent=1)


if __name__ == "__main__":
  if len(sys.argv) != 2:
    sys.exit("usage: pgplan.py OUT")
  main(sys.argv[1])
