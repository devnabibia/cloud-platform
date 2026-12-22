#!/bin/sh
set -eu
cd "$(dirname "$0")"
npx --yes --package typescript@5.6.3 tsc ui/app.ts --target es2022 --lib es2022,dom --outDir ui
