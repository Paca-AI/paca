#!/usr/bin/env python3
"""Tests for the pull request CI scripts in scripts/ci."""

import sys
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts" / "ci"))

from check_pr_body import problems  # noqa: E402
from detect_changes import PATTERNS, detect  # noqa: E402

TEMPLATE = (ROOT / ".github" / "PULL_REQUEST_TEMPLATE.md").read_text()


def selected(*paths):
    return {job for job, needed in detect(list(paths)).items() if needed}


class DetectChanges(unittest.TestCase):
    def test_selects_only_the_touched_area(self):
        self.assertEqual(selected("services/api/internal/x.go"), {"api"})
        self.assertEqual(selected("README.md"), set())

    def test_shared_schema_runs_web_and_realtime(self):
        path = "apps/web/src/components/shared/blocknote-schema.tsx"
        self.assertEqual(selected(path), {"web", "realtime"})

    def test_gate_changes_run_everything(self):
        self.assertEqual(selected(".github/workflows/ci.yml"), set(PATTERNS))


class CheckPrBody(unittest.TestCase):
    def test_untouched_template_fails(self):
        self.assertEqual(len(problems(TEMPLATE)), 3)

    def test_empty_body_fails(self):
        self.assertEqual(len(problems("")), 3)

    def test_filled_body_passes(self):
        body = (
            "## Commands run\n```\n## not a heading\nok\n```\n"
            "## Manual verification\nOpened the board.\n## Not tested\nNothing\n"
        )
        self.assertEqual(problems(body), [])

    def test_commands_without_output_fail(self):
        body = "## Commands run\nI ran the tests\n## Manual verification\nx\n## Not tested\nx\n"
        self.assertEqual(len(problems(body)), 1)


if __name__ == "__main__":
    unittest.main()
