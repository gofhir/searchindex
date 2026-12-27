#!/usr/bin/env python3
"""Corre los benchmarks de dos commits en un droplet temporal de DigitalOcean y lo destruye siempre.

  CONFIRM_CREATE=yes python3 -I scripts/bench_do.py run --base 7ff9a1b [--head HEAD]
  python3 -I scripts/bench_do.py sweep --run ID [--after AAAAMMDDTHHMMZ]
  python3 -I scripts/bench_do.py list

Todo lo creado se llama si-bench-<run> y lleva las etiquetas si-bench y si-bench-run-<run>; nada más
se toca. El token se lee del Llavero (servicio BENCH_DO_KEYCHAIN_SERVICE, por defecto
searchindex-bench-do) dentro del proceso: nunca va en argumentos, entorno de hijos, archivos ni mensajes. Antes de crear nada se registra un trabajo de launchd que barre la corrida desde
la fecha límite. Salida: 0 bien, 1 la corrida falló (sin restos), 2 uso, 3 QUEDARON RECURSOS.
"""
import argparse
import io
import ipaddress
import json
import os
import plistlib
import pwd
import re
import secrets
import shutil
import signal
import statistics
import subprocess
import sys
import tarfile
import tempfile
import time
import urllib.error
import urllib.parse
import urllib.request

# Constantes, no variables de entorno: solo el arnés de pruebas las reemplaza, importando el módulo.
API = "https://api.digitalocean.com"
IP_URL = "https://checkip.amazonaws.com"
SECURITY = "/usr/bin/security"
LAUNCHCTL = "/bin/launchctl"
SSH = "ssh"
SSH_KEYGEN = "ssh-keygen"
REPO = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
HARNESS = os.path.dirname(os.path.abspath(__file__))
STATE_ROOT = os.path.expanduser("~/.local/state/searchindex-bench")
LAUNCH_AGENTS = os.path.expanduser("~/Library/LaunchAgents")

# La cuenta no permite otros tamaños.
SIZE, REGION, IMAGE = "s-4vcpu-8gb", "nyc3", "ubuntu-24-04-x64"
GO_VERSION = "go1.27.2"
GO_SHA256 = "ecbadb99091a3f46e31f5f934b068b1864eafa7995211b39eaddf76996045fe5"
TAG = "si-bench"
# El nombre del servicio del Llavero no es secreto; el token que guarda, sí.
KEYCHAIN_SERVICE = os.environ.get("BENCH_DO_KEYCHAIN_SERVICE") or "searchindex-bench-do"
ROUNDS, BENCHTIME = 5, "1s"

DEADLINE_S = 2 * 3600  # desde aquí barre launchd
RUN_LIMIT_S = 100 * 60  # tope de la corrida; deja 20 minutos para limpiar antes de la fecha límite
LAUNCHD_EVERY_S = 300
POLL_S = 30
BOOT_S = 600
GONE_S = 180
SETTLE_S = 30  # segunda verificación: un POST sin respuesta puede aparecer tarde
BACKOFF_S = 10
ATTEMPTS = 5
SSH_DOWN_MAX = 20  # sondeos seguidos sin SSH antes de rendirse (~10 minutos)
STEAL_LIMIT = 5.0

RUN_ID = re.compile(r"\d{8}-\d{6}-[0-9a-f]{4}")
STAMP = "%Y%m%dT%H%MZ"
VERSIONS = ["R4", "R4B", "R5"]

REMOTE_SCRIPT = r"""#!/usr/bin/env bash
# Corre en el droplet. Uso: bench_remote.sh <dir> <rondas> <benchtime> <go> <sha256>
set -euo pipefail
root=$1 rounds=$2 benchtime=$3 goversion=$4 gosum=$5
cd "$root"
mkdir -p out/base out/head
finish() {
  local rc=$?
  tar -C out --exclude='*.test' --exclude='time.*' -czf results.tar.gz . || rc=1
  echo "$rc" >status.tmp && mv status.tmp status
}
trap finish EXIT
export HOME=${HOME:-/root} DEBIAN_FRONTEND=noninteractive
if command -v cloud-init >/dev/null; then cloud-init status --wait >/dev/null || [ $? -eq 2 ]; fi
echo "installing packages"
apt-get -o DPkg::Lock::Timeout=600 update -qq
apt-get -o DPkg::Lock::Timeout=600 install -y -qq git python3 time ca-certificates curl perl >/dev/null
echo "installing $goversion"
curl -sSfL --max-time 600 -o go.tgz "https://go.dev/dl/$goversion.linux-amd64.tar.gz"
echo "$gosum  go.tgz" | sha256sum -c -
tar -xzf go.tgz
export PATH=$root/go/bin:$PATH GOPATH=$root/gopath GOCACHE=$root/gocache GOTOOLCHAIN=local CGO_ENABLED=0
git init -q src
git -C src fetch -q "$root/repo.bundle" 'refs/heads/*:refs/heads/*'
for v in base head; do git -C src worktree add -q --detach "$root/$v" "bench-$v"; done
echo "fetching FHIR packages"
head/scripts/fetch-packages.sh >/dev/null
export SEARCHINDEX_PACKAGES=$root/head/.cache/packages
{
  echo "vcpus: $(nproc)"
  echo "go: $(go env GOVERSION)"
  for v in base head; do
    echo "modules-$v: $(cd $v && go list -m -f '{{.Path}} {{.Version}}' github.com/gofhir/fhirpath github.com/gofhir/models/r4/v2 github.com/gofhir/models/r4b/v2 github.com/gofhir/models/r5/v2 | tr '\n' ';')"
  done
} >out/env.txt
for v in base head; do
  echo "compiling $v"
  (cd $v && go test -c -o "$root/out/$v/bench.test" . && go test -c -o "$root/out/$v/query.test" ./query)
done
for round in $(seq "$rounds"); do
  if ((round % 2)); then order="base head"; else order="head base"; fi
  for v in $order; do
    echo "round $round of $rounds: $v"
    echo "$v $round before $(head -n 1 /proc/stat)" >>out/steal.txt
    (cd $v && "$root/harness/bench_round.sh" "$root/out/$v" "$benchtime")
    if [ $v = head ]; then
      (cd head && "$root/out/head/query.test" -test.run '^$' -test.bench '^BenchmarkHierarchy$' -test.benchmem -test.benchtime "$benchtime" >>"$root/out/head/hierarchy.txt") ||
        { tail -n 20 out/head/hierarchy.txt >&2; exit 1; }
    fi
    echo "$v $round after $(head -n 1 /proc/stat)" >>out/steal.txt
  done
done
echo "done"
"""

_token = ""
_log_file = None
_stopping = False


class Interrupted(BaseException):
    pass


class ApiError(Exception):
    def __init__(self, msg, code=None, detail=""):
        super().__init__(msg + (": " + detail if detail else ""))
        self.code = code
        self.detail = detail


class RunError(Exception):
    pass


def redact(text):
    return text.replace(_token, "[token]") if _token else text


def log(msg):
    line = "bench-do: " + redact(str(msg))
    # Tras un HUP la terminal puede no existir: escribir nunca debe cortar la limpieza.
    for stream in (sys.stderr, _log_file):
        try:
            if stream:
                print(line, file=stream, flush=True)
        except (OSError, ValueError):
            pass


def run_cmd(args, timeout=60, **kw):
    """Los hijos van en su propia sesión: un Ctrl-C de la terminal no mata a los de la limpieza."""
    try:
        return subprocess.run(args, timeout=timeout, start_new_session=True, **({"capture_output": True} | kw))
    except subprocess.TimeoutExpired:
        return subprocess.CompletedProcess(args, 255, b"", b"timeout")
    except OSError as e:
        raise RunError("cannot run %s: %s" % (os.path.basename(args[0]), e.strerror))


# --- API ---

def load_token():
    global _token
    user = os.environ.get("USER") or pwd.getpwuid(os.getuid()).pw_name
    p = run_cmd([SECURITY, "find-generic-password", "-s", KEYCHAIN_SERVICE, "-a", user, "-w"])
    tok = p.stdout.decode(errors="replace").strip() if p.returncode == 0 else ""
    # Un carácter raro haría que http.client citara la cabecera completa en su excepción.
    if not re.fullmatch(r"[A-Za-z0-9_.\-]+", tok):
        raise RunError("no usable token in the Keychain (service %s)" % KEYCHAIN_SERVICE)
    _token = tok


class _NoRedirect(urllib.request.HTTPRedirectHandler):
    """Una redirección copiaría la cabecera Authorization a otro destino: el 3xx llega como HTTPError."""

    def redirect_request(self, *args, **kwargs):
        return None


def request(method, path, body=None, ok404=False):
    """El dict de una respuesta 2xx, o None solo para un 404 con ok404. Solo los GET y DELETE se reintentan."""
    where = "%s %s" % (method, path.split("?")[0])
    for attempt in range(1, ATTEMPTS + 1):
        req = urllib.request.Request(API + path, method=method)
        req.add_header("Authorization", "Bearer " + _token)
        data = None
        if body is not None:
            data = json.dumps(body).encode()
            req.add_header("Content-Type", "application/json")
        try:
            with urllib.request.build_opener(_NoRedirect).open(req, data=data, timeout=30) as r:
                status, raw = r.status, r.read()
            break
        except urllib.error.HTTPError as e:
            code, detail = e.code, ""
            try:
                detail = redact(str(json.loads(e.read()).get("message", "")))[:200]
            except Exception:
                pass
            e.close()
            if code == 404 and ok404:
                return None
            err = ApiError("%s: HTTP %d" % (where, code), code, detail)
            transient = code == 429 or code >= 500
        except Exception as e:  # red, TLS, respuesta cortada
            err = ApiError("%s: %s" % (where, type(e).__name__))
            transient = True
        if method == "POST" or not transient or attempt == ATTEMPTS:
            raise err
        time.sleep(BACKOFF_S)
    if not 200 <= status < 300:
        raise ApiError("%s: HTTP %d" % (where, status), status)
    if not raw and method == "DELETE" and status == 204:
        return {}
    try:
        obj = json.loads(raw)
    except ValueError:
        raise ApiError("%s: the body is not JSON" % where, status)
    if not isinstance(obj, dict):
        raise ApiError("%s: the body is not an object" % where, status)
    return obj


def listing(path, key, fields):
    """Listado completo y paginado; cada elemento tiene que traer los campos de `fields` con su tipo."""
    out = []
    sep = "&" if "?" in path else "?"
    for page in range(1, 201):
        d = request("GET", "%s%sper_page=200&page=%d" % (path, sep, page))
        items, links = d.get(key), d.get("links", {})
        pages = links.get("pages", {}) if isinstance(links, dict) else None
        valid = isinstance(items, list) and isinstance(pages, dict) and all(
            isinstance(i, dict) and all(isinstance(i.get(f), t) and i.get(f) != "" for f, t in fields.items()) for i in items)
        if not valid:
            raise ApiError("GET %s: unexpected schema" % path.split("?")[0])
        out += items
        if not pages.get("next"):
            return out
    raise ApiError("GET %s: too many pages" % path.split("?")[0])


def droplets(query=""):
    return listing("/v2/droplets" + query, "droplets", {"id": int, "name": str, "tags": list})


# --- limpieza ---

def names(run):
    return "si-bench-" + run, "si-bench-run-" + run


def find(run):
    """Las rutas de lo que queda de la corrida: solo por nombre exacto o por la etiqueta de la corrida."""
    name, tag = names(run)
    ds = ["/v2/droplets/%d" % d["id"] for d in droplets() if d["name"] == name or tag in d["tags"]]
    fws = ["/v2/firewalls/" + urllib.parse.quote(f["id"], safe="") for f in listing("/v2/firewalls", "firewalls", {"id": str, "name": str}) if f["name"] == name]
    keys = ["/v2/account/keys/%d" % k["id"] for k in listing("/v2/account/keys", "ssh_keys", {"id": int, "name": str}) if k["name"] == name]
    tags = ["/v2/tags/" + tag for t in listing("/v2/tags", "tags", {"name": str}) if t["name"] == tag]
    return ds, fws, keys, tags


def delete_and_wait(path):
    request("DELETE", path, ok404=True)
    end = time.monotonic() + GONE_S
    while request("GET", path, ok404=True) is not None:
        if time.monotonic() > end:
            raise ApiError("%s: still present after %d s" % (path, GONE_S))
        time.sleep(min(5, BACKOFF_S))


def remove_all(run):
    """Borra lo de la corrida y lo verifica. True solo si dos listados separados no encuentran nada."""
    left = None
    for attempt in range(1, ATTEMPTS + 1):
        try:
            found = find(run)
            if not any(found):
                time.sleep(SETTLE_S)
                found = find(run)
                if not any(found):
                    return True
            ds, fws, keys, tags = found
            ok = True
            for group in (ds, keys, fws, tags):
                # El firewall y la etiqueta se quedan mientras quede un droplet que proteger.
                if not ok and group in (fws, tags):
                    continue
                for path in group:
                    try:
                        delete_and_wait(path)
                    except ApiError as e:
                        ok = False
                        log("cleanup: %s" % e)
        except ApiError as e:
            log("cleanup: %s" % e)
        time.sleep(BACKOFF_S * attempt)
    try:
        left = [p for group in find(run) for p in group]
        if not left:
            return True
        log("LEFT BEHIND: " + ", ".join(left))
    except ApiError as e:
        log("cannot verify the cleanup: %s" % e)
    return False


# --- launchd ---

def label(run):
    return "dev.gofhir.si-bench." + run


def plist_path(run):
    return os.path.join(LAUNCH_AGENTS, label(run) + ".plist")


def arm(run, state, deadline):
    """Registra el respaldo: corre una copia propia del script, desde la fecha límite hasta dejar todo limpio."""
    script = os.path.join(state, "bench_do.py")
    shutil.copy(os.path.abspath(__file__), script)
    os.makedirs(LAUNCH_AGENTS, exist_ok=True)
    job = {
        "Label": label(run),
        "ProgramArguments": [sys.executable, "-I", script, "sweep", "--run", run, "--after", time.strftime(STAMP, time.gmtime(deadline))],
        "EnvironmentVariables": {"BENCH_DO_KEYCHAIN_SERVICE": KEYCHAIN_SERVICE},
        "StartInterval": LAUNCHD_EVERY_S,
        "RunAtLoad": True,
        "StandardOutPath": os.path.join(state, "launchd.log"),
        "StandardErrorPath": os.path.join(state, "launchd.log"),
    }
    with open(plist_path(run), "wb") as f:
        plistlib.dump(job, f)
    domain = "gui/%d" % os.getuid()
    if (run_cmd([LAUNCHCTL, "bootstrap", domain, plist_path(run)]).returncode != 0
            or run_cmd([LAUNCHCTL, "print", domain + "/" + label(run)]).returncode != 0):
        disarm(run)
        raise RunError("cannot register the launchd backup: nothing was created")


def disarm(run):
    try:
        os.remove(plist_path(run))
    except FileNotFoundError:
        pass
    # Al final: si es el propio trabajo, bootout lo mata.
    run_cmd([LAUNCHCTL, "bootout", "gui/%d/%s" % (os.getuid(), label(run))])


# --- droplet ---

def ssh(state, ip, command, timeout=120, **kw):
    args = [SSH, "-F", "/dev/null", "-i", os.path.join(state, "key"), "-o", "IdentitiesOnly=yes", "-o", "BatchMode=yes",
            "-o", "StrictHostKeyChecking=accept-new", "-o", "UserKnownHostsFile=" + os.path.join(state, "known_hosts"),
            "-o", "ConnectTimeout=15", "-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=4", "root@" + ip, command]
    return run_cmd(args, timeout=timeout, **kw)


def ssh_retry(state, ip, command, what, **kw):
    end = time.monotonic() + BOOT_S
    while True:
        p = ssh(state, ip, command, **kw)
        if p.returncode == 0:
            return p
        # 255 es un fallo de SSH; cualquier otro código es del comando remoto y no se reintenta.
        if p.returncode != 255 or time.monotonic() > end:
            raise RunError("%s failed over SSH (%d): %s" % (what, p.returncode, p.stderr.decode(errors="replace").strip()[-300:]))
        time.sleep(min(10, POLL_S))


def create_resources(run, state, public_key, my_ip):
    name, tag = names(run)
    for t in (TAG, tag):
        try:
            request("POST", "/v2/tags", {"name": t})
        except ApiError as e:
            if e.code != 422 or request("GET", "/v2/tags/" + t, ok404=True) is None:
                raise
    key = request("POST", "/v2/account/keys", {"name": name, "public_key": public_key})
    # El firewall va antes que el droplet: la etiqueta se lo aplica desde que nace.
    anywhere = {"addresses": ["0.0.0.0/0", "::/0"]}
    request("POST", "/v2/firewalls", {
        "name": name, "tags": [tag],
        "inbound_rules": [{"protocol": "tcp", "ports": "22", "sources": {"addresses": [my_ip + "/32"]}}],
        "outbound_rules": [{"protocol": "tcp", "ports": "1-65535", "destinations": anywhere},
                           {"protocol": "udp", "ports": "1-65535", "destinations": anywhere},
                           {"protocol": "icmp", "destinations": anywhere}],
    })
    try:
        d = request("POST", "/v2/droplets", {"name": name, "region": REGION, "size": SIZE, "image": IMAGE,
                                             "ssh_keys": [key["ssh_key"]["id"]], "tags": [TAG, tag]})
        ident = int(d["droplet"]["id"])
    except (KeyError, TypeError, ValueError):
        raise RunError("unexpected response creating the SSH key or the droplet")
    log("droplet requested, waiting for it to boot")
    end = time.monotonic() + BOOT_S
    while time.monotonic() < end:
        d = request("GET", "/v2/droplets/%d" % ident).get("droplet", {})
        if d.get("status") == "active":
            for net in d.get("networks", {}).get("v4", []):
                if net.get("type") == "public":
                    return str(ipaddress.IPv4Address(net["ip_address"]))
        time.sleep(min(10, POLL_S))
    raise RunError("the droplet did not become active in %d s" % BOOT_S)


def measure(state, ip, payload):
    ssh_retry(state, ip, "true", "waiting for SSH")
    ssh_retry(state, ip, "mkdir -p /root/bench && tar -xf - -C /root/bench", "upload", input=payload, timeout=600)
    # Idempotente: un reintento tras un corte no arranca una segunda medición.
    # systemd-run parte en /, no en el directorio de la sesión: hay que fijarlo.
    ssh_retry(state, ip, "cd /root/bench && { systemctl is-active --quiet si-bench || test -f status || systemd-run --quiet --collect --unit=si-bench --working-directory=/root/bench "
              "/bin/bash -c 'exec bash harness/bench_remote.sh /root/bench %d %s %s %s >remote.log 2>&1' ; }" % (ROUNDS, BENCHTIME, GO_VERSION, GO_SHA256), "starting the measurement")
    poll = ("cd /root/bench; if [ -f status ]; then cat status; elif systemctl is-active --quiet si-bench; then echo running; "
            "else sleep 2; cat status 2>/dev/null || echo dead; fi; tail -n 1 remote.log 2>/dev/null")
    down, last = 0, ""
    while True:
        p = ssh(state, ip, poll)
        if p.returncode == 255:
            down += 1
            if down >= SSH_DOWN_MAX:
                raise RunError("lost SSH to the droplet")
        else:
            down = 0
            lines = p.stdout.decode(errors="replace").splitlines() or [""]
            if len(lines) > 1 and lines[1] != last:
                last = lines[1]
                log("remote: " + last[:200])
            if lines[0] != "running":
                break
        time.sleep(POLL_S)
    def fetch(name):
        data = ssh_retry(state, ip, "cat /root/bench/" + name, "download of " + name, timeout=600).stdout
        with open(os.path.join(state, name), "wb") as f:
            f.write(data)
        return data

    remote_log = fetch("remote.log")
    if lines[0] != "0":
        log("remote log tail:\n" + "\n".join(remote_log.decode(errors="replace").splitlines()[-30:]))
        raise RunError("the remote measurement failed (%s)" % lines[0][:20])
    fetch("results.tar.gz")


def unpack(state):
    """Los datos vienen del droplet: solo archivos regulares con nombres esperados."""
    raw = os.path.join(state, "raw")
    try:
        with tarfile.open(os.path.join(state, "results.tar.gz")) as tar:
            for m in tar:
                name = m.name.removeprefix("./")
                if m.isfile() and m.size < 20_000_000 and re.fullmatch(r"(?:(?:base|head)/)?[A-Za-z0-9-]+\.txt", name):
                    os.makedirs(os.path.dirname(os.path.join(raw, name)), exist_ok=True)
                    with open(os.path.join(raw, name), "wb") as f:
                        f.write(tar.extractfile(m).read())
    except (tarfile.TarError, OSError, EOFError) as e:
        raise RunError("bad results archive: %s" % type(e).__name__)
    return raw


# --- reporte ---

def read(path):
    if not os.path.exists(path):
        return ""
    with open(path, errors="replace") as f:
        return f.read()


def parse_benchmarks(text, into):
    for line in text.splitlines():
        m = re.match(r"(Benchmark\S+?)(?:-\d+)?\s+\d+\s+(.*ns/op.*)$", line)
        if m:
            for value, unit in re.findall(r"([\d.]+) (\S+/(?:op|s))", m.group(2)):
                into.setdefault(m.group(1), {}).setdefault(unit, []).append(float(value))


def rss_of(text):
    return [int(x) for x in re.findall(r"^RSS (\d+)$", text, re.M)]


def parse_version(d):
    bench, rss, cpu = {}, {}, None
    for kind in ("extract", "parse", "match"):
        for v in VERSIONS:
            text = read("%s/%s-%s.txt" % (d, kind, v))
            parse_benchmarks(text, bench)
            rss["%s %s" % (kind, v)] = rss_of(text)
            m = re.search(r"^cpu: (.*)$", text, re.M)
            cpu = m.group(1).strip() if m else cpu
    construct = {}
    for v in ["none"] + VERSIONS:
        text = read("%s/construct-%s.txt" % (d, v))
        construct[v] = ([json.loads(x) for x in re.findall(r"BENCHCONSTRUCT (\{.*\})", text)], rss_of(text))
    return bench, rss, construct, cpu


def parse_steal(text):
    """% de steal por (ronda, versión) a partir de las líneas «cpu» de /proc/stat antes y después."""
    marks = {}
    for line in text.splitlines():
        p = line.split()
        if len(p) > 12 and p[3] == "cpu":
            marks.setdefault((int(p[1]), p[0]), {})[p[2]] = [int(x) for x in p[4:12]]
    out = {}
    for key, m in marks.items():
        if "before" in m and "after" in m:
            delta = [a - b for a, b in zip(m["after"], m["before"])]
            out[key] = 100.0 * delta[7] / max(sum(delta), 1)
    return out


def cell(xs, digits=0, scale=1.0):
    if not xs:
        return "n/a"
    xs = [x / scale for x in xs]
    return "%.*f (%.*f to %.*f)" % (digits, statistics.median(xs), digits, min(xs), digits, max(xs))


def difference(base, head, is_time, noisy):
    if not base or not head:
        return "n/a"
    b, h = statistics.median(base), statistics.median(head)
    if b == 0:
        return "0.0%" if h == 0 else "n/a"
    text = "%+.1f%%" % (100.0 * (h - b) / b)
    if is_time and noisy:
        return text + " (inconclusive)"
    if is_time and min(base) <= max(head) and min(head) <= max(base):
        return text + " (not distinguishable)"
    return text


def report(raw, out, base, head, harness):
    data = {v: parse_version(os.path.join(raw, v)) for v in ("base", "head")}
    hierarchy = {}
    parse_benchmarks(read(os.path.join(raw, "head", "hierarchy.txt")), hierarchy)
    steal = parse_steal(read(os.path.join(raw, "steal.txt")))
    env = dict(l.split(": ", 1) for l in read(os.path.join(raw, "env.txt")).splitlines() if ": " in l)
    complete = all(len(steal) == 2 * ROUNDS and d[0] and all(len(x["ns/op"]) == ROUNDS for x in d[0].values()) for d in data.values())
    if not complete or not hierarchy:
        raise RunError("the raw data is incomplete: no report")
    noisy = max(steal.values()) > STEAL_LIMIT
    lines = ["# Benchmarks on DigitalOcean %s" % os.path.basename(out)[:15], "",
             "Generated by `make bench-do`: base `%s` against head `%s`, both measured with the harness of `%s`." % (base, head, harness), "",
             "- Machine: %s droplet, %s **shared** vCPUs; cpu: %s" % (SIZE, env.get("vcpus", "?"), data["head"][3]),
             "- Go: %s linux/amd64" % env.get("go", "?"),
             "- Rounds: %d, benchtime %s, alternating the order (base/head, head/base); every cell is the median with the range (min to max) over the rounds." % (ROUNDS, BENCHTIME),
             "- Modules (base): " + env.get("modules-base", "?").strip("; ").replace(";", "; "),
             "- Modules (head): " + env.get("modules-head", "?").strip("; ").replace(";", "; "),
             "- **Times come from shared CPUs: they are not valid as absolute values**, only to compare base with head in this run. A time difference whose ranges overlap is marked as not distinguishable.", ""]
    if noisy:
        lines += ["**Times are inconclusive: the CPU steal of at least one round is above %.0f%%.**" % STEAL_LIMIT, ""]
    lines += ["## CPU steal per round", "", "| Round | base | head |", "| --- | --- | --- |"]
    lines += ["| %d | %.1f%% | %.1f%% |" % (r, steal.get((r, "base"), 0), steal.get((r, "head"), 0)) for r in range(1, ROUNDS + 1)]

    bb, hb = data["base"][0], data["head"][0]
    order = sorted(set(bb) | set(hb), key=lambda n: (not n.startswith("BenchmarkExtract"), n.startswith("BenchmarkExtractB") or n.startswith("BenchmarkExtractP"), n))
    for unit, is_time in (("ns/op", True), ("B/op", False), ("allocs/op", False)):
        lines += ["", "## %s" % unit, "", "| Benchmark | base | head | difference |", "| --- | --- | --- | --- |"]
        for n in order:
            x, y = bb.get(n, {}).get(unit), hb.get(n, {}).get(unit)
            lines.append("| `%s` | %s | %s | %s |" % (n, cell(x), cell(y), difference(x, y, is_time, noisy)))

    lines += ["", "## Cold construction", "", "One new process per version and round. Heap: live heap after a GC minus the base process (`none`). RSS: peak of the whole process.", "",
              "| Version | Metric | base | head | difference |", "| --- | --- | --- | --- | --- |"]
    for v in ["none"] + VERSIONS:
        metrics = [("Peak RSS (MB)", None, 1, False)]
        if v != "none":
            metrics = [("Load (ms)", "loadMs", 1, True), ("New (ms)", "newMs", 2, True),
                       ("Heap of the definitions (MB)", "heapDefsBytes", 1, False), ("Heap after New (MB)", "heapTotalBytes", 1, False)] + metrics
        for title, key, digits, is_time in metrics:
            values, scale = [], 1.0
            for d in (data["base"], data["head"]):
                rows, rss = d[2][v]
                if key is None:
                    values.append(rss)
                elif is_time:
                    values.append([r[key] for r in rows])
                else:
                    values.append([max(r[key] - r["heapBaseBytes"], 0) for r in rows])
            if not is_time:
                scale = 1024 * 1024
            lines.append("| %s | %s | %s | %s | %s |" % (v, title, cell(values[0], digits, scale), cell(values[1], digits, scale), difference(values[0], values[1], is_time, noisy)))

    lines += ["", "## Peak RSS of the benchmark processes (MB)", "", "| Process | base | head | difference |", "| --- | --- | --- | --- |"]
    for key in data["head"][1]:
        x, y = data["base"][1][key], data["head"][1][key]
        lines.append("| %s | %s | %s | %s |" % (key, cell(x, 1, 1024 * 1024), cell(y, 1, 1024 * 1024), difference(x, y, False, noisy)))

    units = ["ns/op", "B/op", "allocs/op", "requests/op", "batches/op"]
    lines += ["", "## BenchmarkHierarchy (head only)", "", "No comparison: the base commit does not have it.", "",
              "| Benchmark | " + " | ".join(units) + " |", "| --- |" + " --- |" * len(units)]
    for n in sorted(hierarchy):
        lines.append("| `%s` | %s |" % (n, " | ".join(cell(hierarchy[n].get(u)) for u in units)))
    os.makedirs(os.path.dirname(out), exist_ok=True)
    with open(out, "w") as f:
        f.write("\n".join(lines) + "\n")


# --- órdenes ---

def git(*args):
    p = run_cmd(["git", "-C", REPO] + list(args), timeout=300)
    if p.returncode != 0:
        raise RunError("git %s failed: %s" % (args[0], p.stderr.decode(errors="replace").strip()[-300:]))
    return p.stdout.decode().strip()


def build_payload(state, base, head):
    """El tar que se sube: el bundle con los dos commits y el arnés del árbol de trabajo. Nada secreto."""
    with tempfile.TemporaryDirectory(dir=state) as tmp:
        clone = os.path.join(tmp, "clone.git")
        git("clone", "-q", "--bare", "--shared", REPO, clone)
        for ref, sha in (("bench-base", base), ("bench-head", head)):
            git("--git-dir", clone, "update-ref", "refs/heads/" + ref, sha)
        bundle = os.path.join(tmp, "repo.bundle")
        git("--git-dir", clone, "bundle", "create", bundle, "refs/heads/bench-base", "refs/heads/bench-head")
        buf = io.BytesIO()
        with tarfile.open(fileobj=buf, mode="w") as tar:
            tar.add(bundle, "repo.bundle")
            tar.add(os.path.join(HARNESS, "bench_round.sh"), "harness/bench_round.sh")
            script = REMOTE_SCRIPT.encode()
            info = tarfile.TarInfo("harness/bench_remote.sh")
            info.size, info.mode = len(script), 0o755
            tar.addfile(info, io.BytesIO(script))
        return buf.getvalue()


def on_signal(signum, frame):
    global _stopping
    if _stopping:
        return
    _stopping = True
    raise Interrupted(signal.Signals(signum).name)


def cmd_run(base_ref, head_ref):
    global _log_file, _stopping
    if os.environ.get("CONFIRM_CREATE") != "yes":
        log("this creates a paid droplet: set CONFIRM_CREATE=yes")
        return 2
    try:
        base, head = [git("rev-parse", "--verify", "--quiet", "--end-of-options", r + "^{commit}") for r in (base_ref, head_ref)]
    except RunError:
        log("unknown commit: %s or %s" % (base_ref, head_ref))
        return 2
    run = time.strftime("%Y%m%d-%H%M%S", time.gmtime()) + "-" + secrets.token_hex(2)
    os.makedirs(STATE_ROOT, mode=0o700, exist_ok=True)
    state = os.path.join(STATE_ROOT, run)
    os.mkdir(state, 0o700)
    _log_file = open(os.path.join(state, "run.log"), "a")
    log("run %s; state in %s" % (run, state))
    for s in (signal.SIGINT, signal.SIGTERM, signal.SIGHUP, signal.SIGALRM):
        signal.signal(s, on_signal)
    armed, clean, ok = False, True, False
    try:
        try:
            payload = build_payload(state, base, head)
            if run_cmd([SSH_KEYGEN, "-q", "-t", "ed25519", "-N", "", "-C", names(run)[0], "-f", os.path.join(state, "key")]).returncode != 0:
                raise RunError("ssh-keygen failed")
            load_token()
            try:
                with urllib.request.urlopen(IP_URL, timeout=15) as r:
                    my_ip = str(ipaddress.IPv4Address(r.read(100).decode().strip()))
            except Exception as e:
                raise RunError("cannot find the public IP: %s" % type(e).__name__)
            droplets("?tag_name=" + TAG)  # el token sirve antes de registrar nada
            arm(run, state, time.time() + DEADLINE_S)
            armed, clean = True, False
            signal.alarm(RUN_LIMIT_S)
            with open(os.path.join(state, "key.pub")) as f:
                ip = create_resources(run, state, f.read().strip(), my_ip)
            measure(state, ip, payload)
            ok = True
        finally:
            _stopping = True  # desde aquí las señales no cortan
            signal.alarm(0)
            if armed:
                log("destroying the resources of the run")
                clean = remove_all(run)
                if clean:
                    disarm(run)
                    log("cleanup verified: nothing left")
            if clean:
                for name in ("key", "key.pub"):
                    if os.path.exists(os.path.join(state, name)):
                        os.remove(os.path.join(state, name))
    except Interrupted as e:
        log("interrupted by %s (SIGALRM is the time limit of the run)" % e)
    except (RunError, ApiError, OSError) as e:
        log("failed: %s" % e)
    except Exception as e:  # la limpieza ya corrió: que igual se informe su resultado
        log("failed: %s: %s" % (type(e).__name__, e))
    if ok:
        try:
            raw = unpack(state)
            out = os.path.join(REPO, "docs", "evidence", time.strftime("%Y-%m-%d-%H%M") + "-bench-do.md")
            harness = git("rev-parse", "--short", "HEAD") + (" with uncommitted changes" if git("status", "--porcelain", "--", "scripts") else "")
            report(raw, out, base[:7], head[:7], harness)
            log("report: %s; raw data: %s" % (out, raw))
        except Exception as e:  # los datos crudos quedan en el directorio de estado
            ok = False
            log("report failed: %s: %s" % (type(e).__name__, e))
    if not clean:
        log("RESOURCES MAY REMAIN. The launchd backup stays registered; run: python3 -I scripts/bench_do.py sweep --run " + run)
        return 3
    return 0 if ok else 1


def cmd_sweep(run, after):
    if not RUN_ID.fullmatch(run):
        log("invalid run id")
        return 2
    if after and time.strftime(STAMP, time.gmtime()) < after:
        return 0
    load_token()
    if not remove_all(run):
        return 3
    log("nothing left of run " + run)
    disarm(run)
    return 0


def cmd_list():
    load_token()
    for d in droplets("?tag_name=" + TAG):
        print("%s\t%s\t%s\t%s" % (d["id"], d["name"], d.get("status"), ",".join(d["tags"])))
    return 0


def main(argv):
    parser = argparse.ArgumentParser(description="Benchmarks on a temporary DigitalOcean droplet.")
    sub = parser.add_subparsers(dest="command", required=True)
    p = sub.add_parser("run")
    p.add_argument("--base", required=True)
    p.add_argument("--head", default="HEAD")
    p = sub.add_parser("sweep")
    p.add_argument("--run", required=True)
    p.add_argument("--after")
    sub.add_parser("list")
    args = parser.parse_args(argv)
    try:
        if args.command == "run":
            return cmd_run(args.base, args.head)
        if args.command == "sweep":
            return cmd_sweep(args.run, args.after)
        return cmd_list()
    except (RunError, ApiError, OSError) as e:
        log("failed: %s" % e)
        return 1


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
