#!/usr/bin/env python3
"""Fail when a pull request description has no testing evidence.

Reads the description from $PR_BODY. This only checks that the required
sections are filled in; CI is what proves the code works.
"""

import os
import re
import sys

REQUIRED = ["Commands run", "Manual verification", "Not tested"]


def sections(body):
    """Map each `## heading` to its text, without HTML comments."""
    body = re.sub(r"<!--.*?-->", "", body.replace("\r\n", "\n"), flags=re.S)
    found, current, in_code = {}, None, False
    for line in body.split("\n"):
        if line.lstrip().startswith("```"):
            in_code = not in_code
        heading = None if in_code else re.match(r"##\s+(.+?)\s*$", line)
        if heading:
            current = heading.group(1).lower()
            found[current] = ""
        elif current:
            found[current] += line + "\n"
    return {name: text.strip() for name, text in found.items()}


def problems(body):
    found = sections(body)
    errors = [
        f'Fill in the "## {name}" section of the pull request description.'
        for name in REQUIRED
        if not found.get(name.lower())
    ]
    commands = found.get("commands run", "")
    if commands and "```" not in commands and not commands.lower().startswith("none:"):
        errors.append(
            '"## Commands run" needs a code block with the commands and their output, '
            'or "None: <reason>".'
        )
    return errors


if __name__ == "__main__":
    errors = problems(os.environ.get("PR_BODY", ""))
    for error in errors:
        print(f"::error::{error}")
    sys.exit(1 if errors else 0)
