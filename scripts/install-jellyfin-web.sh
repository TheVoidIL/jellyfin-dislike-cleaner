#!/usr/bin/env bash
set -euo pipefail

CONTAINER_NAME="${JELLYFIN_CONTAINER:-jellyfin}"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"
JS_SRC="${REPO_DIR}/web/dislike-button.js"
BACKUP_ROOT="${BACKUP_ROOT:-$HOME/backups}"
TS="$(date +%Y%m%d-%H%M%S)"
BACKUP_DIR="${BACKUP_ROOT}/jellyfin-dislike-ui-${TS}"
TAG='<script defer="defer" src="dislike-button.js?v=1"></script>'

if [[ ! -f "${JS_SRC}" ]]; then
  echo "Error: missing ${JS_SRC}" >&2
  exit 1
fi

mkdir -p "${BACKUP_DIR}"
docker cp "${CONTAINER_NAME}:/jellyfin/jellyfin-web/index.html" "${BACKUP_DIR}/index.html.orig"
echo "Backed up original index.html to ${BACKUP_DIR}/index.html.orig"

docker cp "${JS_SRC}" "${CONTAINER_NAME}:/jellyfin/jellyfin-web/dislike-button.js"
docker exec -u 0 "${CONTAINER_NAME}" chmod 0644 /jellyfin/jellyfin-web/dislike-button.js

python3 - "${BACKUP_DIR}/index.html.orig" "${BACKUP_DIR}/index.html.patched" "${TAG}" <<'PY'
import sys
from pathlib import Path

orig = Path(sys.argv[1]).read_text(encoding="utf-8")
out = Path(sys.argv[2])
tag = sys.argv[3]

if "dislike-button.js" in orig:
    out.write_text(orig, encoding="utf-8")
    print("index.html already includes dislike-button.js")
else:
    if "</body>" not in orig:
        raise SystemExit("Could not find </body> in Jellyfin index.html")
    patched = orig.replace("</body>", f"{tag}</body>", 1)
    out.write_text(patched, encoding="utf-8")
    print("Patched index.html with dislike-button.js")
PY

docker cp "${BACKUP_DIR}/index.html.patched" "${CONTAINER_NAME}:/jellyfin/jellyfin-web/index.html"
docker exec -u 0 "${CONTAINER_NAME}" chmod 0644 /jellyfin/jellyfin-web/index.html
echo "Installed dislike-button.js into ${CONTAINER_NAME}:/jellyfin/jellyfin-web/"
