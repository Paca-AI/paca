#!/usr/bin/env python3
"""Checks on .github/workflows. Uses only the standard library.

- No script has a value that outsiders can choose pasted into it with ${{ }}.
- Every action is pinned to a commit SHA, with the version in a comment.
- cd.yml refuses a release tag that is not a version, before any job uses it.
"""

import os
import pathlib
import re
import subprocess
import tempfile
import unittest

WORKFLOWS = pathlib.Path(__file__).resolve().parents[2] / ".github" / "workflows"

EXPRESSION = re.compile(r"\$\{\{(.*?)\}\}", re.S)
UNTRUSTED = re.compile(
    r"github\.(event(?!_name|_path)|head_ref|base_ref|ref(?!_protected|_type))"
    r"|\binputs\.|\bsteps\.|\bneeds\."
    # REGISTRY is a constant; any other env value may have come from outside.
    r"|\benv\.(?!REGISTRY\b)"
)
# `run:` of a step, or `script:` of actions/github-script.
SCRIPT = re.compile(r"^(\s*(?:- )?)(?:run|script):\s*(.*)$")
USES = re.compile(r"^\s*(?:- )?uses:\s*(.+)$")
PINNED = re.compile(r"[\w.-]+/[\w./-]+@[0-9a-f]{40} # v\d+\.\d+\.\d+")


def workflows():
    return sorted([*WORKFLOWS.glob("*.yml"), *WORKFLOWS.glob("*.yaml")])


def scripts(text):
    """Yields (line number, body) of each inline script."""
    lines = text.splitlines()
    for number, line in enumerate(lines):
        match = SCRIPT.match(line)
        if not match:
            continue
        indent, value = len(match[1]), match[2]
        body = [] if value[:1] in ("|", ">") else [value]
        for following in lines[number + 1 :]:
            if following.strip() and len(following) - len(following.lstrip()) <= indent:
                break
            body.append(following)
        yield number + 1, "\n".join(body)


class WorkflowSecurityTest(unittest.TestCase):
    def test_no_untrusted_expression_in_scripts(self):
        found = [
            f"{path.name}:{number}: ${{{{{expression}}}}}"
            for path in workflows()
            for number, body in scripts(path.read_text())
            for expression in EXPRESSION.findall(body)
            if UNTRUSTED.search(expression)
        ]
        self.assertEqual(found, [], "pass these through `env:` instead")

    def test_actions_are_pinned(self):
        found = [
            f"{path.name}: {match[1]}"
            for path in workflows()
            for line in path.read_text().splitlines()
            if (match := USES.match(line))
            and not match[1].startswith("./")
            and not PINNED.fullmatch(match[1].strip())
        ]
        self.assertEqual(found, [], "use owner/repo@<commit sha> # vX.Y.Z")

    def test_release_jobs_wait_for_the_tag_check(self):
        text = (WORKFLOWS / "cd.yml").read_text()
        jobs = re.split(r"(?m)^  (?=[\w-]+:$)", text.split("\njobs:\n", 1)[1])
        blocks = {job.split(":", 1)[0]: job for job in jobs if re.match(r"[\w-]+:\n", job)}
        needs = {
            name: re.findall(
                r"[\w-]+",
                match[1] if (match := re.search(r"(?m)^    needs:\s*(\[[^\]]*\]|.+)", block)) else "",
            )
            for name, block in blocks.items()
        }

        def waits(name):
            return name == "validate-tag" or any(waits(n) for n in needs[name])

        self.assertIn("validate-tag", blocks)
        self.assertEqual([name for name in blocks if not waits(name)], [])

    def test_release_tag_check(self):
        text = (WORKFLOWS / "cd.yml").read_text()
        check = next(body for _, body in scripts(text) if "Release tag %q" in body)
        with tempfile.TemporaryDirectory() as directory:

            def accepts(tag):
                return subprocess.run(
                    ["bash", "-c", check],
                    env={**os.environ, "TAG_NAME": tag},
                    cwd=directory,
                    capture_output=True,
                ).returncode == 0

            for tag in ["v0.24.0", "v1.0.0-alpha.1", "v10.2.3-rc-2"]:
                self.assertTrue(accepts(tag), tag)
            for tag in [
                "",
                "latest",
                "1.2.3",
                "v1.2",
                "v1.2.3+build",
                "v1.2.3\nrm",
                "v1.2.3;id",
                "v1.2.3$(touch${IFS}pwned)",
                'v1.2.3"`id`"',
                "v1.2.3-a/b",
                "v1.2.3-a|b",
            ]:
                self.assertFalse(accepts(tag), repr(tag))
            self.assertEqual(os.listdir(directory), [])


if __name__ == "__main__":
    unittest.main()
