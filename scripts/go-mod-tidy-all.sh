#!/usr/bin/env bash

set -euo pipefail

while IFS= read -r -d '' modfile; do
  echo "Updating $modfile"
  dir=${modfile%/*}
  (cd "$dir"; go mod tidy)
done < <(find . -type f -name go.mod -print0)
