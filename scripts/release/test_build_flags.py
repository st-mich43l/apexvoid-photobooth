"""Shipped executables must be built the way docs/BOOTH_SECURITY.md describes."""

import re
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]


class ProductionTag(unittest.TestCase):
    def test_ci_build_is_a_production_build(self):
        ci = (ROOT / ".github/workflows/ci.yml").read_text(encoding="utf-8")
        builds = [line for line in ci.splitlines() if "go build " in line and "-tags" in line]
        self.assertTrue(builds)
        for line in builds:
            self.assertRegex(line, r"-tags production[, ]")

    def test_canon_portable_build_is_a_production_build(self):
        script = (ROOT / "scripts/build-canon-portable.sh").read_text(encoding="utf-8")
        self.assertIsNotNone(re.search(r"^tags=production,", script, re.MULTILINE))

    def test_the_window_has_no_browser_context_menu(self):
        main = (ROOT / "cmd/photobooth/main.go").read_text(encoding="utf-8")
        self.assertRegex(main, r"DefaultContextMenuDisabled:\s+true")


if __name__ == "__main__":
    unittest.main()
