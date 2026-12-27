#!/usr/bin/env python3
"""Pruebas de scripts/bench_do.py sin red: API falsa en localhost y security, ssh y launchctl falsos.

Cada caso corre el módulo en un proceso aparte (--drive), que le reemplaza las constantes: el código de
producción no acepta una URL de API desde el entorno. BENCH_DO_SCRIPT prueba otra copia del script
(para comprobar que las pruebas fallan si se le quita la limpieza).
"""
import http.server
import importlib.util
import io
import json
import os
import signal
import subprocess
import sys
import tarfile
import tempfile
import threading
import time
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
sys.dont_write_bytecode = True
SCRIPT = os.environ.get("BENCH_DO_SCRIPT", os.path.join(HERE, "bench_do.py"))
TOKEN = "dop_v1_TESTSECRET0123456789abcdef"


def load():
    spec = importlib.util.spec_from_file_location("bench_do", SCRIPT)
    m = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(m)
    return m


def drive(cfg_path, argv):
    with open(cfg_path) as f:
        cfg = json.load(f)
    m = load()
    for k, v in cfg.items():
        setattr(m, k, v)
    sys.exit(m.main(argv))


FAKE_SSH = """#!{python}
import json, os, sys, time
tmp = {tmp!r}
mode = open(tmp + "/ssh-mode").read()
cmd = sys.argv[-1]
with open(tmp + "/calls", "a") as f:
    f.write("ssh " + json.dumps(sys.argv[1:]) + " " + json.dumps(dict(os.environ)) + "\\n")
if mode == "ssh-fails":
    sys.stderr.write("connection refused\\n"); sys.exit(255)
if "tar -xf" in cmd:
    open(tmp + "/payload.tar", "wb").write(sys.stdin.buffer.read())
elif "tail -n 1 remote.log" in cmd:
    if mode == "hang":
        open(tmp + "/polling", "w").close(); print("running")
    elif mode == "remote-fails":
        print("1\\nboom")
    else:
        print("0\\ndone")
elif cmd.startswith("cat ") and cmd.endswith(".tar.gz"):
    sys.stdout.buffer.write(open(tmp + "/results.tar.gz", "rb").read())
elif cmd.startswith("cat "):
    print("remote log")
"""

FAKE_LAUNCHCTL = """#!{python}
import json, os, sys
tmp = {tmp!r}
with open(tmp + "/calls", "a") as f:
    f.write("launchctl " + json.dumps(sys.argv[1:]) + " " + json.dumps(dict(os.environ)) + "\\n")
sys.exit(1 if sys.argv[1] == "bootstrap" and os.path.exists(tmp + "/no-launchd") else 0)
"""


class FakeAPI(http.server.ThreadingHTTPServer):
    KINDS = {"droplets": ("droplets", "droplet"), "firewalls": ("firewalls", "firewall"),
             "account/keys": ("ssh_keys", "ssh_key"), "tags": ("tags", "tag")}

    def __init__(self):
        super().__init__(("127.0.0.1", 0), Handler)
        self.items = {k: {} for k in self.KINDS}
        # Recursos de otro proyecto, que nunca deben tocarse.
        self.items["droplets"]["1"] = {"id": 1, "name": "other-project-other", "tags": ["other-project-measure"], "status": "active"}
        self.items["firewalls"]["fw-1"] = {"id": "fw-1", "name": "other-project-other"}
        self.items["account/keys"]["2"] = {"id": 2, "name": "other-project-other"}
        self.items["tags"]["other-project-measure"] = {"name": "other-project-measure"}
        self.foreign = json.dumps(self.items, sort_keys=True)
        self.posts, self.deletes, self.faults, self.next = [], [], set(), 100


class Handler(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def reply(self, code, body=None):
        data = b"" if body is None else json.dumps(body).encode()
        self.send_response(code)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def route(self):
        path = self.path.split("?")[0]
        if path == "/ip":
            return None, None
        path = path.removeprefix("/v2/")
        for kind in self.server.KINDS:
            if path == kind or path.startswith(kind + "/"):
                return kind, path[len(kind) + 1:]
        return "?", ""

    def authorized(self):
        return self.headers.get("Authorization") == "Bearer " + TOKEN

    def do_GET(self):
        s = self.server
        kind, ident = self.route()
        if kind is None:
            data = b"203.0.113.7\n"
            self.send_response(200)
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)
            return
        if not self.authorized():
            return self.reply(401, {"message": "bad token"})
        plural, single = s.KINDS[kind]
        if ident:
            item = s.items[kind].get(ident)
            return self.reply(200, {single: item}) if item else self.reply(404, {"message": "not found"})
        items = list(s.items[kind].values())
        if "tag_name=" in self.path:
            tag = self.path.split("tag_name=")[1].split("&")[0]
            items = [i for i in items if tag in i["tags"]]
        self.reply(200, {plural: items, "links": {}})

    def do_POST(self):
        s = self.server
        kind, _ = self.route()
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        s.posts.append((kind, body))
        if not self.authorized():
            return self.reply(401, {"message": "bad token"})
        if kind == "droplets" and "droplet-422" in s.faults:
            return self.reply(422, {"message": "size is not available"})
        s.next += 1
        item = dict(body, id=s.next)
        if kind == "droplets":
            item.update(status="active", networks={"v4": [{"type": "public", "ip_address": "203.0.113.9"}]})
        if kind == "firewalls":
            item["id"] = "fw-%d" % s.next
        key = body["name"] if kind == "tags" else str(item["id"])
        s.items[kind][key] = item
        if kind == "droplets" and "droplet-response-lost" in s.faults:
            self.close_connection = True
            return  # se creó, pero la respuesta no llega
        self.reply(201, {s.KINDS[kind][1]: item})

    def do_DELETE(self):
        s = self.server
        kind, ident = self.route()
        s.deletes.append((kind, ident))
        if not self.authorized():
            return self.reply(401, {"message": "bad token"})
        if "delete-fails-once" in s.faults and kind == "droplets":
            s.faults.discard("delete-fails-once")
            return self.reply(422, {"message": "locked"})
        if "delete-always-fails" in s.faults and kind == "droplets":
            return self.reply(422, {"message": "locked"})
        self.reply(204) if s.items[kind].pop(ident, None) else self.reply(404, {"message": "not found"})


def fake_results(rounds, steal=0):
    files = {"env.txt": "vcpus: 4\ngo: go1.27.2\nmodules-base: m v1;\nmodules-head: m v1;\n"}
    stat, lines = 0, []
    for r in range(1, rounds + 1):
        for v in ("base", "head"):
            lines.append("%s %d before cpu %d 0 0 0 0 0 0 %d 0 0" % (v, r, stat, stat))
            stat += 1000
            lines.append("%s %d after cpu %d 0 0 0 0 0 0 %d 0 0" % (v, r, stat, stat - 1000 + steal))
    files["steal.txt"] = "\n".join(lines) + "\n"
    for v, ns in (("base", 100), ("head", 200)):
        for ver in ("R4", "R4B", "R5"):
            for kind, name in (("extract", "BenchmarkExtract"), ("parse", "BenchmarkParse"), ("match", "BenchmarkMatch")):
                files["%s/%s-%s.txt" % (v, kind, ver)] = "".join(
                    "cpu: Fake CPU\n%s/%s-4 \t 10 \t %d ns/op \t 1.00 hits/op \t 64 B/op \t 2 allocs/op\nRSS 1048576\n" % (name, ver, ns + r)
                    for r in range(rounds))
            row = {"loadMs": 4, "newMs": 1, "heapBaseBytes": 0, "heapDefsBytes": 10, "heapTotalBytes": 20}
            files["%s/construct-%s.txt" % (v, ver)] = ("BENCHCONSTRUCT %s\nRSS 2097152\n" % json.dumps(row)) * rounds
        files["%s/construct-none.txt" % v] = "RSS 2097152\n" * rounds
    files["head/hierarchy.txt"] = "BenchmarkHierarchy/deep/upward-4 \t 5 \t 900 ns/op \t 3 batches/op \t 3 requests/op \t 8 B/op \t 1 allocs/op\n" * rounds
    buf = io.BytesIO()
    with tarfile.open(fileobj=buf, mode="w:gz") as tar:
        for name, text in list(files.items()) + [("../evil.txt", "x")]:
            info = tarfile.TarInfo("./" + name if name[0] != "." else name)
            info.size = len(text.encode())
            tar.addfile(info, io.BytesIO(text.encode()))
    return buf.getvalue()


class BenchDoTest(unittest.TestCase):
    def setUp(self):
        self.tmpdir = tempfile.TemporaryDirectory()
        self.tmp = tmp = os.path.realpath(self.tmpdir.name)
        self.api = FakeAPI()
        threading.Thread(target=self.api.serve_forever, args=(0.02,), daemon=True).start()
        repo = tmp + "/repo"
        os.makedirs(repo + "/scripts")
        env = dict(os.environ, GIT_AUTHOR_NAME="t", GIT_AUTHOR_EMAIL="t@example.com", GIT_COMMITTER_NAME="t",
                   GIT_COMMITTER_EMAIL="t@example.com", GIT_CONFIG_GLOBAL="/dev/null")

        def git(*a):
            subprocess.run(["git", "-C", repo] + list(a), check=True, env=env, capture_output=True)

        git("init", "-q")
        for n in ("base", "head"):
            with open(repo + "/scripts/file", "w") as f:
                f.write(n)
            git("add", "."), git("commit", "-qm", n)
        self.put("security", "#!/bin/sh\ncat '%s/token'\n" % tmp)
        self.put("token", TOKEN + "\n")
        self.put("ssh", FAKE_SSH.format(python=sys.executable, tmp=tmp))
        self.put("launchctl", FAKE_LAUNCHCTL.format(python=sys.executable, tmp=tmp))
        self.put("ssh-mode", "ok")
        with open(tmp + "/results.tar.gz", "wb") as f:
            f.write(fake_results(5))
        url = "http://127.0.0.1:%d" % self.api.server_port
        self.put("cfg.json", json.dumps(dict(
            API=url, IP_URL=url + "/ip", SECURITY=tmp + "/security", SSH=tmp + "/ssh", LAUNCHCTL=tmp + "/launchctl",
            REPO=repo, STATE_ROOT=tmp + "/state", LAUNCH_AGENTS=tmp + "/agents",
            POLL_S=0.02, BOOT_S=0.3, GONE_S=1, SETTLE_S=0, BACKOFF_S=0.01)))
        self.output = ""

    def tearDown(self):
        self.api.shutdown()
        self.api.server_close()
        self.tmpdir.cleanup()

    def put(self, name, text):
        with open(os.path.join(self.tmp, name), "w") as f:
            f.write(text)
        os.chmod(os.path.join(self.tmp, name), 0o755)

    def start(self, *argv, confirm=True):
        env = {k: v for k, v in os.environ.items() if k != "CONFIRM_CREATE"}
        env["no_proxy"] = "127.0.0.1"
        if confirm:
            env["CONFIRM_CREATE"] = "yes"
        argv = argv or ("run", "--base", "HEAD~1")
        return subprocess.Popen([sys.executable, "-I", os.path.abspath(__file__), "--drive", self.tmp + "/cfg.json"] + list(argv),
                                env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)

    def finish(self, proc):
        out = proc.communicate(timeout=60)[0]
        self.output += out
        return proc.returncode

    def calls(self):
        try:
            with open(self.tmp + "/calls") as f:
                return f.read()
        except FileNotFoundError:
            return ""

    def assert_clean(self):
        """Nada de la corrida queda, lo ajeno está intacto, launchd desregistrado y el token no se filtró."""
        items = {k: {i: x for i, x in v.items() if not (k == "tags" and i == "si-bench")} for k, v in self.api.items.items()}
        self.assertEqual(json.dumps(items, sort_keys=True), self.api.foreign, self.output)
        self.assertEqual(os.listdir(self.tmp + "/agents") if os.path.exists(self.tmp + "/agents") else [], [])
        for kind, ident in self.api.deletes:
            self.assertNotIn(ident, ("1", "2", "fw-1", "other-project-measure", "si-bench"))
        self.assert_no_token()

    def assert_no_token(self):
        self.assertNotIn(TOKEN, self.output + self.calls())
        for root, _, files in os.walk(self.tmp):
            for n in files:
                if n != "token":
                    with open(os.path.join(root, n), "rb") as f:
                        self.assertNotIn(TOKEN.encode(), f.read(), n)

    def created(self):
        return [k for k, _ in self.api.posts]

    def report(self):
        d = self.tmp + "/repo/docs/evidence"
        with open(os.path.join(d, os.listdir(d)[0])) as f:
            return f.read()

    def test_success(self):
        self.assertEqual(self.finish(self.start()), 0, self.output)
        self.assert_clean()
        self.assertEqual(self.created(), ["tags", "tags", "account/keys", "firewalls", "droplets"])
        fw, droplet = self.api.posts[3][1], self.api.posts[4][1]
        self.assertEqual(fw["inbound_rules"], [{"protocol": "tcp", "ports": "22", "sources": {"addresses": ["203.0.113.7/32"]}}])
        self.assertEqual(droplet["size"], "s-4vcpu-8gb")
        self.assertEqual(droplet["tags"], ["si-bench"] + fw["tags"])
        self.assertTrue(droplet["name"].startswith("si-bench-") and droplet["name"] == fw["name"])
        self.assertLess(self.calls().index('launchctl ["bootstrap"'), self.calls().index("ssh "))
        text = self.report()
        for want in ("+98.0%", "shared", "BenchmarkHierarchy/deep/upward", "## ns/op", "Fake CPU"):
            self.assertIn(want, text)
        for secret in ("203.0.113", self.tmp, "inconclusive"):
            self.assertNotIn(secret, text)
        with tarfile.open(self.tmp + "/payload.tar") as tar:
            self.assertEqual(sorted(tar.getnames()), ["harness/bench_remote.sh", "harness/bench_round.sh", "repo.bundle"])
        self.assertFalse(any(n == "evil.txt" for _, _, files in os.walk(self.tmp) for n in files))

    def test_remote_unit_runs_in_the_upload_directory(self):
        # systemd-run parte en /: sin el directorio, la unidad no encuentra el arnés (falló así en el droplet).
        self.assertEqual(self.finish(self.start()), 0, self.output)
        start = [l for l in self.calls().splitlines() if "systemd-run" in l]
        self.assertEqual(len(start), 1)
        self.assertIn("--working-directory=/root/bench", start[0])

    def test_steal_marks_inconclusive(self):
        with open(self.tmp + "/results.tar.gz", "wb") as f:
            f.write(fake_results(5, steal=60))
        self.assertEqual(self.finish(self.start()), 0, self.output)
        self.assertIn("Times are inconclusive", self.report())
        self.assertIn("+98.0% (inconclusive)", self.report())

    def failing(self, fault=None, mode=None, code=1):
        if fault:
            self.api.faults.add(fault)
        if mode:
            self.put("ssh-mode", mode)
        self.assertEqual(self.finish(self.start()), code, self.output)
        self.assert_clean()

    def test_droplet_422(self):
        self.failing("droplet-422")
        self.assertIn("HTTP 422", self.output)

    def test_droplet_response_lost(self):
        self.failing("droplet-response-lost")
        self.assertTrue(any(k == "droplets" for k, _ in self.api.deletes))

    def test_ssh_fails(self):
        self.failing(mode="ssh-fails")

    def test_remote_measurement_fails(self):
        self.failing(mode="remote-fails")
        self.assertIn("remote measurement failed", self.output)

    def test_delete_fails_once(self):
        self.api.faults.add("delete-fails-once")
        self.assertEqual(self.finish(self.start()), 0, self.output)
        self.assert_clean()

    def test_delete_always_fails_then_sweep(self):
        self.api.faults.add("delete-always-fails")
        self.assertEqual(self.finish(self.start()), 3, self.output)
        self.assertIn("LEFT BEHIND", self.output)
        self.assertEqual(len(os.listdir(self.tmp + "/agents")), 1)  # el respaldo sigue registrado
        self.assertEqual(len(self.api.items["firewalls"]), 2)  # el firewall protege al droplet que queda
        run = os.listdir(self.tmp + "/state")[0]
        self.api.faults.clear()
        self.assertEqual(self.finish(self.start("sweep", "--run", run, "--after", "29990101T0000Z")), 0)
        self.assertEqual(len(self.api.items["droplets"]), 2)  # antes de la fecha límite no hace nada
        self.assertEqual(self.finish(self.start("sweep", "--run", run, "--after", "20000101T0000Z")), 0, self.output)
        self.assert_clean()

    def interrupt(self, *signals):
        self.put("ssh-mode", "hang")
        proc = self.start()
        end = time.time() + 30
        while not os.path.exists(self.tmp + "/polling"):
            self.assertLess(time.time(), end)
            time.sleep(0.02)
        for s in signals:
            proc.send_signal(s)
            time.sleep(0.01)
        self.assertEqual(self.finish(proc), 1, self.output)
        self.assert_clean()
        self.assertIn("interrupted by", self.output)

    def test_interrupt(self):
        self.interrupt(signal.SIGINT)

    def test_second_signal_does_not_cut_the_cleanup(self):
        self.api.faults.add("delete-fails-once")
        self.interrupt(signal.SIGTERM, signal.SIGINT, signal.SIGHUP)

    def test_without_confirmation(self):
        self.assertEqual(self.finish(self.start(confirm=False)), 2)
        self.assertEqual((self.api.posts, self.api.deletes, self.calls()), ([], [], ""))
        self.assertFalse(os.path.exists(self.tmp + "/state"))

    def test_unknown_commit(self):
        self.assertEqual(self.finish(self.start("run", "--base", "0000000")), 2)
        self.assertEqual(self.api.posts, [])

    def test_no_launchd_creates_nothing(self):
        self.put("no-launchd", "")
        self.assertEqual(self.finish(self.start()), 1, self.output)
        self.assertEqual(self.api.posts, [])
        self.assert_clean()

    def test_bad_token_is_not_printed(self):
        self.put("token", TOKEN + " x\ny\n")
        self.assertEqual(self.finish(self.start()), 1)
        self.assertNotIn("TESTSECRET", self.output)

    def test_list(self):
        self.assertEqual(self.finish(self.start("list")), 0)
        self.assertNotIn("other-project", self.output)


if __name__ == "__main__":
    if sys.argv[1:2] == ["--drive"]:
        drive(sys.argv[2], sys.argv[3:])
    unittest.main()
