#!/usr/bin/env python3
"""Decide which CI workflows a pull request needs.

Reads changed paths from stdin (one per line) and prints `<job>=true|false`
lines for $GITHUB_OUTPUT. A change to a job's own workflow, to ci.yml or to
this script runs the job too.
"""

import re
import sys

PATTERNS = {
    "acp-bridge": [
        r"apps/acp-bridge/",
        r"\.github/workflows/acp-bridge-pr-ci\.yml$",
    ],
    "agent-runner": [
        r"services/agent-runner/",
        r"\.github/workflows/agent-runner-pr-ci\.yml$",
    ],
    "api": [
        r"services/api/",
        r"\.github/workflows/api-pr-ci\.yml$",
    ],
    "e2e": [
        r"apps/e2e/",
        r"\.github/workflows/e2e-ci\.yml$",
    ],
    "extension": [
        r"apps/extension/",
        r"\.github/workflows/extension-pr-ci\.yml$",
    ],
    "mcp": [
        r"apps/mcp/",
        r"\.github/workflows/mcp-pr-ci\.yml$",
    ],
    "realtime": [
        r"services/realtime/",
        r"apps/web/src/components/shared/blocknote-schema\.tsx$",
        r"\.github/workflows/realtime-pr-ci\.yml$",
    ],
    "scripts": [
        r"scripts/(install|upgrade|install-paca-skills|migrate-storage)\.sh$",
        r"scripts/tests/test_(external_valkey|compose_remote_mcp|caddy_mcp_route|remote_mcp_scripts|helm_sandbox_networkpolicy)\.py$",
        r"docs/guides/install-skills\.md$",
        r"deploy/docker-compose\.(prod|dev)\.yml$",
        r"deploy/caddy/Caddyfile(\.dev)?$",
        r"deploy/helm/paca/",
        r"\.github/workflows/scripts-pr-ci\.yml$",
    ],
    "web": [
        r"apps/web/",
        r"\.github/workflows/web-pr-ci\.yml$",
    ],
}

RUN_EVERYTHING = [r"\.github/workflows/ci\.yml$", r"scripts/ci/detect_changes\.py$"]


def detect(paths):
    everything = any(re.match(p, path) for p in RUN_EVERYTHING for path in paths)
    return {
        job: everything or any(re.match(p, path) for p in patterns for path in paths)
        for job, patterns in PATTERNS.items()
    }


if __name__ == "__main__":
    for job, needed in detect(sys.stdin.read().splitlines()).items():
        print(f"{job}={'true' if needed else 'false'}")
