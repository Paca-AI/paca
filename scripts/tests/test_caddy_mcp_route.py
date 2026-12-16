"""Check the optional remote MCP gateway route in all three Caddyfiles.

Run from any directory: python3 scripts/tests/test_caddy_mcp_route.py
Needs the caddy binary on PATH, or Docker (caddy:2-alpine) as a fallback.
Nothing is started: only `caddy adapt` runs.
"""

import json
import os
import shutil
import subprocess
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
FILES = [
    "deploy/caddy/Caddyfile",
    "deploy/caddy/Caddyfile.dev",
    "deploy/helm/paca/files/Caddyfile",
]


def adapt(path, mcp_remote):
    env = {k: v for k, v in os.environ.items() if k != "MCP_REMOTE"}
    if mcp_remote is not None:
        env["MCP_REMOTE"] = mcp_remote
    if shutil.which("caddy"):
        cmd = ["caddy", "adapt", "--config", str(ROOT / path), "--adapter", "caddyfile"]
    else:
        cmd = ["docker", "run", "--rm", "-v", f"{ROOT}/{path}:/Caddyfile:ro"]
        if mcp_remote is not None:
            cmd += ["-e", f"MCP_REMOTE={mcp_remote}"]
        cmd += ["caddy:2-alpine", "caddy", "adapt", "--config", "/Caddyfile", "--adapter", "caddyfile"]
    out = subprocess.run(cmd, env=env, capture_output=True, text=True, check=True).stdout
    return json.loads(out)


def route_lists(node):
    """Yield every list of routes (the main site and each nested handle)."""
    if isinstance(node, dict):
        if isinstance(node.get("routes"), list):
            yield node["routes"]
        for v in node.values():
            yield from route_lists(v)
    elif isinstance(node, list):
        for v in node:
            yield from route_lists(v)


def paths(route):
    return [p for m in route.get("match", []) for p in m.get("path", [])]


def site_routes(cfg):
    """The route list that holds the /oauth/* route (the public site)."""
    for routes in route_lists(cfg):
        if any("/oauth/*" in paths(r) for r in routes):
            return routes
    raise AssertionError("no route list with /oauth/*")


def mcp_routes(cfg):
    return [r for r in site_routes(cfg) if any(p.startswith("/mcp") and "plugins" not in p for p in paths(r))]


def dials(route):
    return sorted(set(
        d["dial"] for routes in route_lists(route) for r in routes
        for h in r.get("handle", []) if h.get("handler") == "reverse_proxy"
        for d in h.get("upstreams", [])
    ))


class CaddyMcpRouteTests(unittest.TestCase):
    def test_off_by_default_adds_no_route(self):
        for f in FILES:
            with self.subTest(f=f):
                self.assertEqual(mcp_routes(adapt(f, None)), [])
                self.assertNotIn("mcp-http", json.dumps(adapt(f, None)))

    def test_unset_and_off_adapt_the_same(self):
        for f in FILES:
            with self.subTest(f=f):
                self.assertEqual(adapt(f, None), adapt(f, "off"))

    def test_on_routes_mcp_before_the_spa_catch_all(self):
        for f in FILES:
            with self.subTest(f=f):
                routes = site_routes(adapt(f, "on"))
                pats = [paths(r) for r in routes]
                self.assertIn(["/mcp"], pats)
                self.assertIn(["/mcp/*"], pats)
                # Caddy sorts handle blocks by path; the SPA catch-all (no path) is last.
                self.assertEqual(pats[-1], [])
                self.assertEqual(len(mcp_routes(adapt(f, "on"))), 2)
                for r in mcp_routes(adapt(f, "on")):
                    self.assertEqual(dials(r), ["mcp-http:3100"])
                    self.assertIn('"flush_interval": -1', json.dumps(r, indent=1))

    def test_three_files_route_the_same_way(self):
        shapes = {f: [(paths(r), dials(r)) for r in mcp_routes(adapt(f, "on"))] for f in FILES}
        self.assertEqual(shapes[FILES[0]], shapes[FILES[1]])
        self.assertEqual(shapes[FILES[0]], shapes[FILES[2]])
        self.assertTrue(shapes[FILES[0]])


if __name__ == "__main__":
    unittest.main()
