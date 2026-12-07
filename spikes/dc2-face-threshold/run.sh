#!/usr/bin/env bash
# DC-2 spike runner
# Usage:
#   ./run.sh                                    # LFW public dataset
#   ./run.sh /path/to/event-photos labels.csv   # real event sample
set -euo pipefail

cd "$(dirname "$0")"

if [ ! -d .venv ]; then
  python3 -m venv .venv
fi

# shellcheck disable=SC1091
source .venv/bin/activate
pip install -q -r requirements.txt

if [ "$#" -eq 2 ]; then
  python harness.py --images-dir "$1" --labels "$2"
else
  python harness.py
fi
