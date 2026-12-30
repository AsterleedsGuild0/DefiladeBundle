#!/usr/bin/env bash
# Package dist/DefiladeModManager, then run the extracted copy in Xvfb and capture every page.
set -euo pipefail
version=${1:?version}
name=DefiladeModManager-$version-linux-amd64.tar.gz
mkdir release smoke
tar -czf "release/$name" --owner=0 --group=0 --transform 's,^.*/,,;s,^,DefiladeModManager/,' dist/DefiladeModManager LICENSE
(cd release && sha256sum "$name" >SHA256SUMS.txt)
tar -xzf "release/$name" -C smoke --strip-components=1
cmp dist/DefiladeModManager smoke/DefiladeModManager
cd smoke
timeout 60 dbus-run-session -- xvfb-run -a ./DefiladeModManager --ci-capture 2>window.log || { cat window.log; exit 1; }
captures=(window*.png)
[[ ${#captures[@]} == 7 ]] || { echo 'Missing UI captures'; exit 1; }
[[ $(identify -format %k window.png) -ge 8 ]] || { echo 'Blank window'; exit 1; }
summary="Linux $version — binary: $(stat -c %s DefiladeModManager) bytes; archive: $(stat -c %s "../release/$name") bytes; SHA256: $(cut -d' ' -f1 ../release/SHA256SUMS.txt)"
echo "$summary" | tee -a "${GITHUB_STEP_SUMMARY:-/dev/null}"
