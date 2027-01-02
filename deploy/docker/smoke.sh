#!/usr/bin/env bash
# Smoke-test the built image against the deployment contract (ADR-0018):
# non-root runtime, distroless healthcheck, /data volume read/write, embedded
# SPA. Runs on a throw-away container/port, so it never touches the live
# deployment on :3000.
#
# Usage: deploy/docker/smoke.sh [image]
set -euo pipefail

IMAGE="${1:-ai-subscriptions:latest}"
NAME="ai-subscriptions-smoke"
PORT="${SMOKE_PORT:-13900}"
DATA_DIR="$(mktemp -d)"
CONTAINER_DATA_DIR="/data/smoke-subdir"
COOKIE_JAR="$(mktemp)"
SITE_SCRIPT="$(mktemp)"
SITE_PORT_FILE="$(mktemp)"
PROVIDERS_JSON="$(mktemp)"
CREATE_BODY="$(mktemp)"
DRYRUN_JSON="$(mktemp)"
SITE_PID=""

cleanup() {
  docker rm -f "$NAME" >/dev/null 2>&1 || true
  if [ -n "${SITE_PID:-}" ]; then
    kill "$SITE_PID" >/dev/null 2>&1 || true
    wait "$SITE_PID" 2>/dev/null || true
  fi
  rm -rf "$DATA_DIR" "$COOKIE_JAR" "$SITE_SCRIPT" "$SITE_PORT_FILE" \
    "$PROVIDERS_JSON" "$CREATE_BODY" "$DRYRUN_JSON"
}
trap cleanup EXIT

fail() {
  echo "FAIL: $*" >&2
  docker logs "$NAME" 2>&1 | tail -20 >&2 || true
  exit 1
}

echo "==> image: $IMAGE"
USER_CFG="$(docker image inspect -f '{{.Config.User}}' "$IMAGE")"
[ "$USER_CFG" = "1000:1000" ] || fail "image USER = '$USER_CFG', want 1000:1000"

echo "==> local test site for the script adapter"
cat > "$SITE_SCRIPT" <<'PY'
import json
import sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def send_json(self, status, payload):
        body = json.dumps(payload).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_POST(self):
        if self.path != "/login":
            self.send_response(404)
            self.end_headers()
            return
        length = int(self.headers.get("Content-Length", "0"))
        try:
            token = json.loads(self.rfile.read(length) or b"{}").get("token")
        except Exception:
            token = None
        if token != "smoke-token":
            self.send_json(401, {"error": "bad token"})
            return
        body = b'{"ok":true}'
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.send_header("Set-Cookie", "session=smoke-cookie; Path=/; HttpOnly")
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        if self.path == "/usage":
            if self.headers.get("Cookie") != "session=smoke-cookie":
                self.send_json(401, {"error": "missing cookie"})
                return
            self.send_json(
                200,
                {"limit": 100, "used": 25, "resetTime": "2099-01-01T00:00:00Z"},
            )
            return
        self.send_response(404)
        self.end_headers()


server = ThreadingHTTPServer(("0.0.0.0", 0), Handler)
with open(sys.argv[1], "w", encoding="utf-8") as handle:
    handle.write(str(server.server_address[1]))
server.serve_forever()
PY
python3 "$SITE_SCRIPT" "$SITE_PORT_FILE" >/dev/null 2>&1 &
SITE_PID=$!
for _ in $(seq 1 50); do
  [ -s "$SITE_PORT_FILE" ] && break
  sleep 0.1
done
SITE_PORT="$(cat "$SITE_PORT_FILE")"
[ -n "$SITE_PORT" ] || fail "local test site did not start"
echo "    test site on host port $SITE_PORT"

echo "==> start container (data volume: $DATA_DIR, port: $PORT)"
# DATA_DIR points at a not-yet-existing subdirectory so that the container
# process itself must create it inside the mounted volume — that is the
# volume write proof (the runtime has no shell to test with).
docker run -d --name "$NAME" \
  -p "$PORT:3000" \
  --add-host=host.docker.internal:host-gateway \
  -e DATA_DIR="$CONTAINER_DATA_DIR" \
  -v "$DATA_DIR:/data" \
  --user 1000:1000 \
  "$IMAGE" >/dev/null

echo "==> wait for the container healthcheck (distroless: binary subcommand)"
for _ in $(seq 1 40); do
  state="$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{end}}' "$NAME" 2>/dev/null || true)"
  [ "$state" = "healthy" ] && break
  [ "$state" = "unhealthy" ] && fail "container reported unhealthy"
  sleep 1
done
[ "${state:-}" = "healthy" ] || fail "container did not become healthy (last state: ${state:-unknown})"

echo "==> HTTP contract on :$PORT"
health="$(curl -fsS "http://127.0.0.1:$PORT/api/health")"
case "$health" in
  *'"status":"ok"'*) ;;
  *) fail "/api/health body = $health" ;;
esac
shell="$(curl -fsS "http://127.0.0.1:$PORT/")"
case "$shell" in
  *'id="root"'*) ;;
  *) fail "SPA shell missing from / (body starts: ${shell:0:80})" ;;
esac
api401="$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:$PORT/api/does-not-exist")"
[ "$api401" = "401" ] || fail "anonymous unknown API route returned $api401, want 401"

echo "==> non-root runtime uid"
# docker top requires PID in the field list; take the UID column only.
run_uid="$(docker top "$NAME" -eo uid,pid | awk 'NR>1 {print $1}' | sort -u | sed -n '1p')"
[ "$run_uid" = "1000" ] || fail "process uid = '$run_uid', want 1000"

echo "==> data volume write (container -> host)"
[ -d "$DATA_DIR/smoke-subdir" ] || fail "container did not create $CONTAINER_DATA_DIR inside the mounted volume"
echo "probe" > "$DATA_DIR/smoke-subdir/host-write.txt"
[ -f "$DATA_DIR/smoke-subdir/host-write.txt" ] || fail "host cannot write into the mounted volume"

echo "==> storage and snapshot paths live on the volume"
[ -f "$DATA_DIR/smoke-subdir/ai-subscriptions.db" ] || fail "SQLite database is not inside DATA_DIR (volume)"
[ -d "$DATA_DIR/smoke-subdir/backups" ] || fail "snapshot dir backups/ is not inside DATA_DIR (volume)"
[ -n "$(find "$DATA_DIR/smoke-subdir/backups" -name '*.db' -print -quit)" ] || fail "no startup snapshot found in DATA_DIR/backups"

echo "==> data volume mount mapping"
mounts="$(docker inspect -f '{{range .Mounts}}{{.Source}}:{{.Destination}} {{end}}' "$NAME")"
case "$mounts" in
  *"$DATA_DIR:/data"*) ;;
  *) fail "mounts = '$mounts', want '$DATA_DIR:/data'" ;;
esac

echo "==> login (throw-away container, seed account)"
login="$(curl -fsS -c "$COOKIE_JAR" -H 'Content-Type: application/json' \
  -d '{"username":"admin","password":"admin123"}' \
  "http://127.0.0.1:$PORT/api/auth/login")"
case "$login" in
  *'"username":"admin"'*) ;;
  *) fail "login response = $login" ;;
esac
api404="$(curl -s -o /dev/null -w '%{http_code}' -b "$COOKIE_JAR" "http://127.0.0.1:$PORT/api/does-not-exist")"
[ "$api404" = "404" ] || fail "unknown API route returned $api404, want 404"

echo "==> built-in queries stay available"
curl -fsS -b "$COOKIE_JAR" "http://127.0.0.1:$PORT/api/providers" > "$PROVIDERS_JSON"
python3 - "$PROVIDERS_JSON" <<'PY' || fail "built-in provider query capabilities missing"
import json
import sys

providers = {item["id"]: item for item in json.load(open(sys.argv[1], encoding="utf-8"))}
assert len(providers) >= 20, f"only {len(providers)} providers"
moonshot = providers["moonshot"]
assert moonshot["supportsUsageQuery"] is True, "moonshot usage query unavailable"
assert moonshot["supportsBalanceQuery"] is True, "moonshot balance query unavailable"
assert moonshot["capabilities"]["usage"]["adapter"] == "moonshot:kimi-code", moonshot["capabilities"]
deepseek = providers["deepseek"]
assert deepseek["supportsBalanceQuery"] is True, "deepseek balance query unavailable"
assert deepseek["capabilities"]["balance"]["adapter"] == "deepseek", deepseek["capabilities"]
PY

echo "==> script adapter runs on the default image (dry-run against local test site)"
python3 - "$SITE_PORT" "$CREATE_BODY" <<'PY'
import json
import sys

site_port, path = sys.argv[1], sys.argv[2]
script = r'''(http, kind, subscription, provider) => {
  const base = provider.config.baseUrl;
  const login = http.request({
    method: "POST",
    url: base + "/login",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ token: subscription.credentials.token }),
  });
  if (login.status !== 200) throw new Error("login failed " + login.status);
  const cookies = login.headers["set-cookie"] || [];
  if (cookies.length === 0) throw new Error("no set-cookie");
  const cookie = cookies.map((item) => item.split(";")[0]).join("; ");
  const usage = http.request({
    method: "GET",
    url: base + "/usage",
    headers: { cookie: cookie },
  });
  if (usage.status !== 200) throw new Error("usage failed " + usage.status);
  const data = JSON.parse(usage.body);
  console.log("smoke usage " + data.used + "/" + data.limit);
  return {
    fiveHour: {
      limit: String(data.limit),
      used: String(data.used),
      remaining: String(data.limit - data.used),
      resetTime: data.resetTime || null,
    },
    weekly: null,
    monthly: null,
  };
}'''
body = {
    "id": "smoke-script",
    "name": "Smoke Script",
    "script": script,
    "config": {"baseUrl": f"http://host.docker.internal:{site_port}"},
    "credentialFields": [
        {"key": "token", "label": "Token", "type": "password", "required": True}
    ],
    "capabilities": {
        "usage": {"supported": True, "adapter": "script"},
        "balance": {"supported": False},
        "models": {"supported": False},
    },
}
with open(path, "w", encoding="utf-8") as handle:
    json.dump(body, handle)
PY
created="$(curl -fsS -b "$COOKIE_JAR" -H 'Content-Type: application/json' \
  --data-binary "@$CREATE_BODY" "http://127.0.0.1:$PORT/api/providers")"
case "$created" in
  *'"id":"smoke-script"'*'"supportsUsageQuery":true'*) ;;
  *) fail "script provider create response = $created" ;;
esac
curl -fsS -b "$COOKIE_JAR" -H 'Content-Type: application/json' \
  -d '{"kind":"usage","credentials":{"token":"smoke-token"}}' \
  "http://127.0.0.1:$PORT/api/providers/smoke-script/script/dry-run" > "$DRYRUN_JSON"
python3 - "$DRYRUN_JSON" <<'PY' || fail "script adapter dry-run did not return the local test site result"
import json
import sys

response = json.load(open(sys.argv[1], encoding="utf-8"))
assert response["error"] is None, response
result = response["result"]
assert result["provider"] == "smoke-script", result
window = result["fiveHour"]
assert window["limit"] == "100", window
assert window["used"] == "25", window
assert window["remaining"] == "75", window
assert window["resetTime"] == "2099-01-01T00:00:00Z", window
assert "smoke usage 25/100" in response["logs"], response["logs"]
PY

echo "==> ok: image contract verified"
