#!/usr/bin/env python3
"""Browser inventory of number+unit elements in #view-settings and #view-system.

Usage:
  Single state against a running panel:
    RAAH_DARO_TEST_PASS=... python3 tests/ui/inventory_round5.py <URL> [USER] --state <name> [--run-speedtest]

  All three states in one run (unconfigured default URL + configured URL):
    RAAH_DARO_TEST_PASS=... python3 tests/ui/inventory_round5.py <CONFIGURED_URL> [USER] \
        --default-url <DEFAULT_URL> --all-three

Environment variables:
  RAAH_DARO_TEST_URL   Optional fallback panel URL
  RAAH_DARO_TEST_USER  Optional fallback username
  RAAH_DARO_TEST_PASS  Required panel password (never accepted as a CLI argument)

Exits 2 if RAAH_DARO_TEST_PASS is unset or invalid arguments are supplied.
Exits 1 if the panel URL is unreachable or login fails.
"""

import argparse
import os
import ssl
import sys
import urllib.request
from playwright.sync_api import sync_playwright

if hasattr(sys.stdout, "reconfigure"):
    sys.stdout.reconfigure(encoding="utf-8")
if hasattr(sys.stderr, "reconfigure"):
    sys.stderr.reconfigure(encoding="utf-8")

JS_INVENTORY = r"""
(tabId) => {
  const root = document.getElementById("view-" + tabId);
  if (!root) return { found: false };
  const visible = root.offsetParent !== null && !root.classList.contains("hidden");
  const unitVals = Array.from(root.querySelectorAll(".unit-val")).map((u) => {
    const cs = getComputedStyle(u);
    return {
      text: (u.textContent || "").trim(),
      dir: cs.direction,
      tag: u.tagName.toLowerCase(),
      id: u.id || "",
      cls: (u.className || "").toString(),
    };
  });
  const unitRe = /\d[\d.,]*[\s\u00a0]?(?:Mbps|Kbps|ms|%|TB|GB|MB|KB|B\b|s\b|px\b)/;
  const textMatches = [];
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
  let node;
  while ((node = walker.nextNode())) {
    const txt = (node.nodeValue || "").trim();
    if (!txt || !unitRe.test(txt)) continue;
    const p = node.parentElement;
    if (!p) continue;
    const cs = getComputedStyle(p);
    const r = p.getBoundingClientRect();
    textMatches.push({
      text: txt,
      tag: p.tagName.toLowerCase(),
      id: p.id || "",
      cls: (p.className || "").toString(),
      dir: cs.direction,
      visible: r.width > 0 || r.height > 0,
      insideUnitVal: Boolean(p.closest(".unit-val")),
    });
  }
  return { found: true, visible, unitVals, textMatches };
}
"""


def launch_chromium(p):
    last_err = None
    for kw in ({}, {"channel": "chrome"}, {"channel": "msedge"}):
        try:
            return p.chromium.launch(**kw)
        except Exception as exc:
            last_err = exc
    raise last_err


def assert_reachable(url, timeout=6.0):
    ctx = ssl._create_unverified_context()
    try:
        with urllib.request.urlopen(url, context=ctx, timeout=timeout) as resp:
            if resp.status >= 400:
                raise RuntimeError(f"HTTP {resp.status}")
    except Exception as exc:
        print(f"ERROR: panel unreachable at {url}: {exc}", file=sys.stderr)
        sys.exit(1)


def inspect_state(browser, url, user, password, state_name, run_speedtest=False):
    assert_reachable(url)
    bctx = browser.new_context(
        viewport={"width": 1440, "height": 900},
        ignore_https_errors=True,
        color_scheme="dark",
    )
    page = bctx.new_page()
    try:
        resp = page.goto(url, wait_until="networkidle", timeout=15000)
        if resp is None or resp.status >= 400:
            raise RuntimeError(f"panel returned HTTP {resp.status if resp else 'none'} for {url}")
        page.wait_for_timeout(500)

        if page.locator("#login-username").is_visible():
            if not user or not password:
                raise RuntimeError("panel requires login credentials (USER arg/RAAH_DARO_TEST_USER and RAAH_DARO_TEST_PASS env var)")
            page.fill("#login-username", user)
            page.fill("#login-password", password)
            page.click("#btn-login-submit")
            page.wait_for_selector("#app-shell:not(.hidden)", timeout=10000)
            page.wait_for_timeout(900)

        speedtest_note = ""
        if run_speedtest:
            page.locator(".nav-item[data-tab='speedtest']").first.click()
            page.wait_for_selector("#view-speedtest:not(.hidden)", timeout=5000)
            page.wait_for_timeout(500)
            page.click("#btn-start-speedtest")
            page.wait_for_function("() => !document.getElementById('btn-start-speedtest').disabled", timeout=15000)
            page.wait_for_timeout(600)
            st_ping = page.locator("#speed-val-ping").inner_text().strip()
            st_down = page.locator("#speed-val-down").inner_text().strip()
            st_up = page.locator("#speed-val-up").inner_text().strip()
            speedtest_note = f"speedtest_completed: ping={st_ping!r} down={st_down!r} up={st_up!r}"

        out = [f"=== STATE: {state_name} ==="]
        if speedtest_note:
            out.append(f"  {speedtest_note}")

        for tab in ("settings", "system"):
            page.locator(f".nav-item[data-tab='{tab}']").first.click()
            page.wait_for_selector(f"#view-{tab}:not(.hidden)", timeout=5000)
            page.wait_for_timeout(900)
            info = page.evaluate(JS_INVENTORY, tab)
            uvs = info.get("unitVals", [])
            tms = info.get("textMatches", [])
            bare = [m for m in tms if not m["insideUnitVal"] and m["visible"] and m["dir"] != "ltr"]
            out.append(
                f"  TAB #{tab} (#view-{tab}): found={info['found']} visible={info.get('visible')} "
                f"unit_val_count={len(uvs)} text_match_count={len(tms)} bare_rtl_count={len(bare)}"
            )
            for u in uvs:
                out.append(f"    .unit-val: <{u['tag']} class={u['cls']!r}> dir={u['dir']} text={u['text']!r}")
            for m in tms:
                out.append(
                    f"    text-match: <{m['tag']} id={m['id']!r} class={m['cls']!r}> "
                    f"visible={m['visible']} dir={m['dir']} inside_unit_val={m['insideUnitVal']} text={m['text']!r}"
                )
        return out
    finally:
        bctx.close()


def parse_args():
    parser = argparse.ArgumentParser(
        description="Inventory number+unit elements in #view-settings and #view-system. Reads password ONLY from RAAH_DARO_TEST_PASS."
    )
    parser.add_argument("url", nargs="?", default=os.environ.get("RAAH_DARO_TEST_URL", ""), help="Panel URL")
    parser.add_argument("user", nargs="?", default=os.environ.get("RAAH_DARO_TEST_USER", ""), help="Panel username")
    parser.add_argument("--state", default="default", help="State name for single-state mode")
    parser.add_argument("--run-speedtest", action="store_true", help="Run local speedtest before inspecting tabs")
    parser.add_argument("--default-url", default="", help="Optional separate URL for default unconfigured state")
    parser.add_argument("--all-three", action="store_true", help="Run default, configured, and post-speedtest states")
    return parser.parse_args()


def main():
    args = parse_args()
    if not args.url:
        print("Usage: RAAH_DARO_TEST_PASS=... inventory_round5.py <URL> [USER] [--state NAME] [--run-speedtest]", file=sys.stderr)
        sys.exit(2)

    auth_pass = os.environ.get("RAAH_DARO_TEST_PASS", "")
    if not auth_pass:
        print("ERROR: RAAH_DARO_TEST_PASS environment variable must be set (password is not accepted on the command line).", file=sys.stderr)
        sys.exit(2)

    lines = []
    try:
        with sync_playwright() as pw:
            browser = launch_chromium(pw)
            try:
                if args.all_three:
                    def_url = args.default_url or args.url
                    lines.extend(inspect_state(browser, def_url, args.user, auth_pass, "default (offline, unconfigured)", False))
                    lines.extend(inspect_state(browser, args.url, args.user, auth_pass, "configured (throwaway node + bot.yaml)", False))
                    lines.extend(inspect_state(browser, args.url, args.user, auth_pass, "post-speedtest (after local speedtest run)", True))
                else:
                    lines.extend(inspect_state(browser, args.url, args.user, auth_pass, args.state, args.run_speedtest))
            finally:
                browser.close()
    except SystemExit:
        raise
    except Exception as exc:
        print(f"ERROR: {exc}", file=sys.stderr)
        sys.exit(1)

    for line in lines:
        print(line)
    sys.exit(0)


if __name__ == "__main__":
    main()
