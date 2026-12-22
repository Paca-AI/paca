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


FILLED = "## Commands run\nNone: x\n## Manual verification\nx\n## Not tested\nx\n"
UI = ["apps/web/src/components/board.tsx"]


class CheckPrMedia(unittest.TestCase):
    def test_ui_change_without_media_fails(self):
        self.assertEqual(len(problems(FILLED, UI)), 1)
        self.assertEqual(len(problems(TEMPLATE, UI)), 4)

    def test_media_passes(self):
        for media in (
            "![board](https://example.com/a)",
            '<img width="400" src="https://example.com/a">',
            "https://github.com/user-attachments/assets/1234-abcd",
        ):
            self.assertEqual(problems(FILLED + media, UI), [], media)

    def test_media_in_comment_or_code_does_not_count(self):
        url = "https://github.com/user-attachments/assets/1234"
        for hidden in (f"<!-- {url} -->", f"```\n{url}\n```", f"`{url}`"):
            self.assertEqual(len(problems(FILLED + hidden, UI)), 1, hidden)

    def test_reason_for_no_visual_change_passes(self):
        body = FILLED + "## Screenshots or video\nNone: rename only\n"
        self.assertEqual(problems(body, UI), [])

    def test_only_ui_files_need_media(self):
        other = [
            "apps/web/src/lib/api.ts",
            "apps/web/src/components/board.test.tsx",
            "apps/web/src/i18n/locales/fr/common.json",
            "services/api/main.go",
        ]
        self.assertEqual(problems(FILLED, other), [])
        for path in ("apps/web/src/index.css", "apps/web/src/i18n/locales/en/a.json"):
            self.assertEqual(len(problems(FILLED, [path])), 1, path)


if __name__ == "__main__":
    unittest.main()
