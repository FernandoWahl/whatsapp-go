"""Run with: python transcriber/server_test.py (no model, no agy, no network)."""
import json
import os
import subprocess
import sys
import tempfile
import threading
import types
import unittest
import urllib.error
import urllib.request
from unittest import mock

import server

# Stands in for agy: keeps the conversation in brain/, as the real one does.
FAKE_AGY = """#!{python}
import json, os, sys
if sys.argv[1] == "-p":
    os.makedirs({agy!r} + "/brain/nova")
    assert os.path.exists("audio.wav")
    print(os.environ["FAKE_REPLY"])
    sys.exit(int(os.environ.get("FAKE_EXIT", "0")))
"""


class ServerTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        agy = os.path.join(tmp.name, "agy-home")
        os.makedirs(os.path.join(agy, "brain", "antiga"))
        program = os.path.join(tmp.name, "agy")
        with open(program, "w") as f:
            f.write(FAKE_AGY.format(python=sys.executable, agy=agy))
        os.chmod(program, 0o755)
        for p in (
            mock.patch.object(server, "AGY", agy),
            mock.patch.object(server, "to_wav", lambda src, dst: open(dst, "wb").close()),
            mock.patch.dict(os.environ, {"PATH": tmp.name + os.pathsep + os.environ["PATH"], "AGY_MODEL": "teste"}),
        ):
            p.start()
            self.addCleanup(p.stop)
        self.http = server.ThreadingHTTPServer(("127.0.0.1", 0), server.Handler)
        threading.Thread(target=self.http.serve_forever, daemon=True).start()
        self.addCleanup(self.http.server_close)
        self.addCleanup(self.http.shutdown)

    def post(self, path, data=b"som"):
        url = f"http://127.0.0.1:{self.http.server_port}{path}"
        try:
            with urllib.request.urlopen(urllib.request.Request(url, data=data), timeout=20) as r:
                return r.status, json.load(r)
        except urllib.error.HTTPError as e:
            with e:
                return e.code, json.load(e)

    def google(self, response, status="SUCCESS", code="0"):
        reply = json.dumps({"response": response, "status": status}) if response is not None else "quebrou"
        with mock.patch.dict(os.environ, {"FAKE_REPLY": reply, "FAKE_EXIT": code}):
            result = self.post("/google")
        self.assertEqual(server.agy_chats(), {"antiga"}, "o áudio ficou guardado")
        return result

    def test_google(self):
        self.assertEqual(self.google(" Olá, tudo bem? "), (200, {"text": "Olá, tudo bem?"}))
        self.assertEqual(self.google("SEM_FALA"), (200, {"text": ""}))

    def test_google_failures(self):
        for args in (("NAO_CONSIGO",), ("",), (None,), ("oi", "ERROR"), ("oi", "SUCCESS", "1")):
            self.assertEqual(self.google(*args)[0], 502, args)

    def test_local(self):
        def run(code, out):
            return mock.patch.object(server.subprocess, "run", return_value=subprocess.CompletedProcess([], code, out, "sem memória"))

        with run(0, 'aviso\n"bom dia"\n'):
            self.assertEqual(self.post("/local"), (200, {"text": "bom dia"}))
        with run(1, ""):
            status, body = self.post("/local")
        self.assertEqual(status, 502)
        self.assertIn("sem memória", body["error"])

    def test_bad_requests(self):
        self.assertEqual(self.post("/outro")[0], 400)
        self.assertEqual(self.post("/local", b"")[0], 400)
        with mock.patch.object(server, "MAX_BYTES", 2):
            self.assertEqual(self.post("/local")[0], 400)

    def test_whisper_joins_the_segments(self):
        segments = [types.SimpleNamespace(text=" bom "), types.SimpleNamespace(text=" dia ")]
        fake = mock.Mock()
        fake.WhisperModel.return_value.transcribe.return_value = (segments, None)
        with mock.patch.dict(sys.modules, {"faster_whisper": fake}):
            self.assertEqual(server.whisper("x"), "bom dia")

    def test_tools_are_denied_and_the_rest_is_kept(self):
        path = os.path.join(server.AGY, "settings.json")
        server.deny_tools()  # first run: there is no file yet
        with open(path, "w") as f:
            json.dump({"tema": "escuro", "permissions": {"allow": ["command(*)"]}}, f)
        server.deny_tools()
        with open(path) as f:
            self.assertEqual(json.load(f), {"tema": "escuro", "permissions": {"deny": server.DENY}})
        self.assertIn("command(*)", server.DENY)

    def test_forget_without_brain(self):
        server.forget({"antiga"})
        os.rmdir(os.path.join(server.AGY, "brain"))
        self.assertEqual(server.agy_chats(), set())


if __name__ == "__main__":
    unittest.main()
