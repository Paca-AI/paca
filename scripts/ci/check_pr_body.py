#!/usr/bin/env python3
"""Fail when a pull request description has no testing evidence.

Reads the description from $PR_BODY and the changed paths, one per line, from
$CHANGED_FILES. This only checks that the required sections are filled in and
that UI changes come with an image or video; CI is what proves the code works.
"""

import os
import re
import sys

REQUIRED = ["Commands run", "Manual verification", "Not tested"]
SCREENSHOTS = "Screenshots or video"

UI_FILE = re.compile(
    r"apps/(web|extension)/(?!.*(\.(test|spec)\.|/test/))"
    r"(.*\.(tsx|css|html)|src/i18n/locales/en/.*\.json)$"
)
# Markdown or HTML images and videos, and GitHub uploads (videos are bare links).
MEDIA = re.compile(
    r"!\[[^\]]*\]\(\s*<?https?://"
    r"|<(img|video)\b[^>]*\bsrc=[\"']https?://"
    r"|https://github\.com/user-attachments/assets/"
    r"|https://\S+\.(png|jpe?g|gif|webp|mp4|mov|webm)\b",
    re.I,
)


def visible(body):
    """The description without HTML comments."""
    return re.sub(r"<!--.*?-->", "", body.replace("\r\n", "\n"), flags=re.S)


def sections(body):
    """Map each `## heading` to its text, without HTML comments."""
    body = visible(body)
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


def has_media(body):
    text = re.sub(r"```.*?```|`[^`\n]*`", "", visible(body), flags=re.S)
    return bool(MEDIA.search(text))


def problems(body, changed=()):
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
    skipped = found.get(SCREENSHOTS.lower(), "").lower().startswith("none:")
    if any(map(UI_FILE.match, changed)) and not skipped and not has_media(body):
        errors.append(
            f'This changes the UI: add an image or video under "## {SCREENSHOTS}", '
            'or "None: <reason>" if nothing looks or behaves differently.'
        )
    return errors


if __name__ == "__main__":
    errors = problems(
        os.environ.get("PR_BODY", ""),
        os.environ.get("CHANGED_FILES", "").splitlines(),
    )
    for error in errors:
        print(f"::error::{error}")
    sys.exit(1 if errors else 0)
