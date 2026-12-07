import gzip
import hashlib
import io
import sys
import tempfile
import unittest
import urllib.error
import zipfile
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import fetch_ffmpeg as ff  # noqa: E402


def archive() -> bytes:
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w") as z:
        z.writestr("build-1/bin/ffmpeg.exe", b"MZ ffmpeg")
        z.writestr("build-1/LICENSE.txt", b"LGPL text")
    return buf.getvalue()


class Server:
    """Plays a list of answers per URL: bytes, or an exception to raise."""

    def __init__(self, answers):
        self.answers = answers
        self.calls = []

    def __call__(self, url, timeout):
        self.calls.append(url)
        answer = self.answers[url].pop(0) if len(self.answers[url]) > 1 else self.answers[url][0]
        if isinstance(answer, Exception):
            raise answer
        return io.BytesIO(answer)


def missing(url):
    return urllib.error.HTTPError(url, 404, "Not Found", {}, None)


class FetchTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.dir = Path(self.tmp.name)
        self.data = archive()
        self.pin = {"build": "build-1", "sha256": hashlib.sha256(self.data).hexdigest(), "size": len(self.data), "urls": ["a", "b"]}
        self.waits = []

    def fetch(self, server):
        return ff.fetch(self.pin, self.dir / "cache", opener=server, sleep=self.waits.append, log=lambda *_: None)

    def test_transient_failures_are_retried_and_the_result_is_cached(self):
        server = Server({"a": [urllib.error.URLError("reset"), self.data[:10], self.data]})
        path = self.fetch(server)
        self.assertEqual(path.read_bytes(), self.data)
        self.assertEqual(len(server.calls), 3)
        self.assertEqual(len(self.waits), 2)
        self.assertEqual(self.fetch(Server({})), path)  # served from the cache, no request

    def test_a_missing_file_moves_to_the_next_source_without_waiting(self):
        server = Server({"a": [missing("a")], "b": [self.data]})
        self.fetch(server)
        self.assertEqual(server.calls, ["a", "b"])
        self.assertEqual(self.waits, [])

    def test_wrong_content_stops_the_build(self):
        server = Server({"a": [b"x" * len(self.data)], "b": [self.data]})
        with self.assertRaises(ff.ChecksumMismatch):
            self.fetch(server)
        self.assertEqual(server.calls, ["a"])  # never papered over by another source
        self.assertEqual(list((self.dir / "cache").iterdir()), [])

    def test_attempts_are_bounded(self):
        server = Server({"a": [urllib.error.URLError("down")], "b": [urllib.error.URLError("down")]})
        with self.assertRaisesRegex(ff.FetchError, "could not be downloaded"):
            self.fetch(server)
        self.assertEqual(len(server.calls), 2 * ff.ATTEMPTS)

    def test_prepare_writes_the_embedded_files_reproducibly(self):
        path = self.fetch(Server({"a": [self.data]}))
        ff.prepare(self.pin, path, self.dir / "one")
        ff.prepare(self.pin, path, self.dir / "two")
        self.assertEqual(gzip.decompress((self.dir / "one/ffmpeg.exe.gz").read_bytes()), b"MZ ffmpeg")
        self.assertEqual((self.dir / "one/ffmpeg.exe.gz").read_bytes(), (self.dir / "two/ffmpeg.exe.gz").read_bytes())
        self.assertEqual((self.dir / "one/FFMPEG-LICENSE.txt").read_bytes(), b"LGPL text")

    def test_the_committed_pin_is_complete_and_versioned(self):
        pin = ff.load_pin()
        self.assertRegex(pin["sha256"], r"^[0-9a-f]{64}$")
        self.assertRegex(pin["sourceCommit"], r"^[0-9a-f]{40}$")
        for url in pin["urls"]:
            self.assertNotIn("/latest", url)
            self.assertTrue(url.endswith(pin["build"] + ".zip"))


if __name__ == "__main__":
    unittest.main()
