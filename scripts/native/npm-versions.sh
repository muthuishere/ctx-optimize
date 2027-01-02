#!/usr/bin/env bash
# npm-versions.sh VERSION: stamps the wrapper and the platform packages, and
# pins the wrapper's platform dependencies to the same version.
set -euo pipefail
cd "$(dirname "$0")/../.."
v=$1
for d in npm npm/platforms/*; do
  (cd "$d" && npm version "$v" --no-git-tag-version --allow-same-version >/dev/null)
done
V=$v node -e '
  const f="./npm/package.json", p=require(f);
  for (const k of Object.keys(p.optionalDependencies)) p.optionalDependencies[k]=process.env.V;
  require("fs").writeFileSync(f, JSON.stringify(p,null,2)+"\n");'
# npm "files" is resolved relative to each package directory.
cp README.md npm/README.md
