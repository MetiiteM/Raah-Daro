#!/usr/bin/env python3
"""Playwright verification for RTL number+unit ordering in the Raah-Daro web panel.

Usage:
  python3 tests/ui/check_units.py <URL> [USER] [PASS] [--state NAME]
      [--expect-values TAB1,TAB2,...] [--min-checked N] [--run-speedtest]

Verifies across desktop (1440x900) and mobile (375x812):
  1. Every KPI, chart stat, and `.unit-val` element across all 6 tabs
     (overview, routing, mappings, speedtest, system, settings) has:
     - computed `direction == "ltr"`
     - number appearing strictly before the unit in `textContent`
     - non-breaking space (U+00A0) between number and unit
     - when visible with separate number and unit spans, visual order num.left < unit.left
  2. No visible element with computed `direction == "rtl"` renders a bare number+unit
     token (Mbps, Kbps, ms, us, B, KB, MB, GB, TB, %, s, px) outside an LTR wrapper.
  3. Empty-coverage guard:
     - Any tab listed in `--expect-values` that reports `checked=0` FAILS (exit non-zero).
     - Any tab with no values in the tested state prints `TAB <name>: no-values-in-state=<state>`
       and NEVER prints PASS for a zero-check tab.
     - Total checked count below `--min-checked` (default 74, baseline) FAILS (exit non-zero).
"""

import argparse
import os
import re
import sys
from playwright.sync_api import sync_playwright

if hasattr(sys.stdout, "reconfigure"):
    sys.stdout.reconfigure(encoding="utf-8")
if hasattr(sys.stderr, "reconfigure"):
    sys.stderr.reconfigure(encoding="utf-8")

VIEWPORTS = [("desktop", 1440, 900), ("mobile", 375, 812)]
TABS = ["overview", "routing", "mappings", "speedtest", "system", "settings"]
DEFAULT_EXPECT_VALUES = ["overview", "routing", "mappings", "speedtest", "settings"]
BASELINE_MIN_CHECKED = 74

REQUIRED_OVERVIEW_IDS = [
    "kpi-speed",
    "kpi-speed-split",
    "kpi-rtt",
    "kpi-jitter",
    "kpi-bytes",
    "chart-now",
    "stat-avg",
    "stat-peak",
    "stat-min-rtt",
    "daemon-badge",
]

UNIT_PAIR_RE = re.compile(r"([0-9]+(?:[.,][0-9]+)?)([\s\u00a0]*)(Mbps|Kbps|ms|us|TB|GB|MB|KB|B\b|s\b|px\b|%)")
UNIT_BEFORE_NUM_RE = re.compile(r"(?:\b(?:Mbps|Kbps|ms|us|TB|GB|MB|KB|B|px)|%)[\s\u00a0]+[0-9]")

JS_INSPECT_UNITS = r"""
(opts) => {
  const requiredIds = opts.requiredIds || [];
  const tabId = opts.tabId || "";
  const root = tabId ? document.getElementById("view-" + tabId) : document;
  const results = [];

  function inspectNode(label, container) {
    const unitEls = container.classList && container.classList.contains("unit-val")
      ? [container]
      : Array.from(container.querySelectorAll(".unit-val"));
    if (unitEls.length === 0) {
      const cs = getComputedStyle(container);
      results.push({
        label,
        found: true,
        hasUnitVal: false,
        text: (container.textContent || "").trim(),
        direction: cs.direction,
        bidi: cs.unicodeBidi,
        visible: container.offsetParent !== null,
        numLeft: null,
        unitLeft: null,
      });
      return;
    }
    unitEls.forEach((u, idx) => {
      const cs = getComputedStyle(u);
      const numEl = u.querySelector(".mono");
      const lblEl = u.querySelector(".unit-lbl, .kpi-unit");
      let numLeft = null, unitLeft = null, visible = false;
      if (numEl && lblEl) {
        const nr = numEl.getBoundingClientRect();
        const lr = lblEl.getBoundingClientRect();
        if (nr.width > 0 && lr.width > 0) {
          visible = true;
          numLeft = Math.round(nr.left * 10) / 10;
          unitLeft = Math.round(lr.left * 10) / 10;
        }
      }
      results.push({
        label: unitEls.length === 1 ? label : `${label}[${idx}]`,
        found: true,
        hasUnitVal: true,
        tag: u.tagName.toLowerCase(),
        dirAttr: u.getAttribute("dir") || "",
        text: (u.textContent || "").trim(),
        direction: cs.direction,
        bidi: cs.unicodeBidi,
        visible,
        numLeft,
        unitLeft,
      });
    });
  }

  for (const id of requiredIds) {
    const el = document.getElementById(id);
    if (!el) {
      results.push({ label: "#" + id, found: false });
      continue;
    }
    inspectNode("#" + id, el);
  }

  const seen = new Set();
  if (root) {
    const allUnits = Array.from(root.querySelectorAll(".unit-val"));
    allUnits.forEach((u, idx) => {
      if (seen.has(u)) return;
      seen.add(u);
      const parentId = u.id ? "#" + u.id : (u.closest("[id]") ? "#" + u.closest("[id]").id : "unit");
      inspectNode(`${tabId}:${parentId}.unit-val#${idx}`, u);
    });
  }

  // Scan visible text nodes in active tab for any bare number+unit directly inside RTL
  const bareRtl = [];
  const unitRe = /(?:^|[\s(])([0-9]+(?:[.,][0-9]+)?)\s*(Mbps|Kbps|ms|us|TB|GB|MB|KB|B|%|s|px)(?=$|[\s).,·/;:])/;
  if (root) {
    const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
    let node;
    while ((node = walker.nextNode())) {
      const txt = (node.nodeValue || "").trim();
      if (!txt || !unitRe.test(txt)) continue;
      const parent = node.parentElement;
      if (!parent) continue;
      const rect = parent.getBoundingClientRect();
      if (rect.width === 0 && rect.height === 0) continue;
      const cs = getComputedStyle(parent);
      if (cs.direction !== "ltr") {
        bareRtl.push({
          text: txt,
          direction: cs.direction,
          tag: parent.tagName.toLowerCase(),
          cls: (parent.className || "").toString(),
          id: parent.id || "",
        });
      }
    }
  }

  const viewVisible = Boolean(root && root.offsetParent !== null && !root.classList.contains("hidden"));
  return { viewVisible, results, bareRtl };
}
"""


def launch_chromium(p):
    last_err = None
    for kwargs in ({}, {"channel": "chrome"}, {"channel": "msedge"}):
        try:
            return p.chromium.launch(**kwargs)
        except Exception as exc:
            last_err = exc
    raise last_err


def switch_tab(page, tab, width):
    sel = f".nav-item[data-tab='{tab}']" if width >= 1025 else f".mtab-btn[data-tab='{tab}']"
    loc = page.locator(sel)
    if loc.count() > 0 and loc.first.is_visible():
        loc.first.click()
    else:
        page.evaluate(
            "(tb) => { const btn = document.querySelector(`.nav-item[data-tab='${tb}']`); if (btn) btn.click(); }",
            tab,
        )
    page.wait_for_selector(f"#view-{tab}:not(.hidden)", timeout=5000)
    page.wait_for_timeout(600)


def check_item(vname, item):
    errs = []
    label = item.get("label", "?")
    if not item.get("found"):
        return [f"[{vname}] {label}: element not found"]
    text = item.get("text", "")
    direction = item.get("direction", "")

    if direction != "ltr":
        errs.append(f"[{vname}] {label}: expected computed direction=ltr, got {direction!r} (text={text!r})")

    if UNIT_BEFORE_NUM_RE.search(text):
        errs.append(f"[{vname}] {label}: unit appears before number in textContent ({text!r})")

    m = UNIT_PAIR_RE.search(text)
    if m:
        num, sep, unit = m.group(1), m.group(2), m.group(3)
        if text.find(num) >= text.find(unit):
            errs.append(f"[{vname}] {label}: number index >= unit index in textContent ({text!r})")
        if "\u00a0" not in sep:
            errs.append(f"[{vname}] {label}: missing NBSP (U+00A0) between {num!r} and {unit!r} in {text!r}")

    if item.get("visible") and item.get("numLeft") is not None and item.get("unitLeft") is not None:
        if not (item["numLeft"] < item["unitLeft"]):
            errs.append(
                f"[{vname}] {label}: visual order reversed! num.left={item['numLeft']} >= unit.left={item['unitLeft']} (text={text!r})"
            )
    return errs


def parse_args():
    parser = argparse.ArgumentParser(description="Verify RTL number+unit ordering across panel tabs.")
    parser.add_argument("url", help="Panel entry URL")
    parser.add_argument("user", nargs="?", default=os.environ.get("RAAH_DARO_TEST_USER", ""), help="Username")
    parser.add_argument("password", nargs="?", default=os.environ.get("RAAH_DARO_TEST_PASS", ""), help="Password")
    parser.add_argument("--state", default="configured", help="State label for reporting (e.g. default, configured, post-speedtest)")
    parser.add_argument(
        "--expect-values",
        default=",".join(DEFAULT_EXPECT_VALUES),
        help="Comma-separated tab names that MUST have checked>0 (fail if checked==0)",
    )
    parser.add_argument(
        "--min-checked",
        type=int,
        default=BASELINE_MIN_CHECKED,
        help=f"Minimum total checked count required (default {BASELINE_MIN_CHECKED})",
    )
    parser.add_argument(
        "--run-speedtest",
        action="store_true",
        help="Run the local speedtest before scanning speedtest/system/settings tabs",
    )
    return parser.parse_args()


def main():
    args = parse_args()
    expect_values = {t.strip() for t in args.expect_values.split(",") if t.strip()}
    total_checked = 0
    total_passed = 0
    failures = []
    tab_counts = {t: 0 for t in TABS}

    with sync_playwright() as p:
        browser = launch_chromium(p)
        for vname, width, height in VIEWPORTS:
            ctx = browser.new_context(
                viewport={"width": width, "height": height},
                ignore_https_errors=True,
                color_scheme="dark",
            )
            page = ctx.new_page()
            page.goto(args.url, wait_until="networkidle")
            page.wait_for_timeout(500)

            if args.user and args.password and page.locator("#login-username").is_visible():
                page.fill("#login-username", args.user)
                page.fill("#login-password", args.password)
                page.click("#btn-login-submit")
                page.wait_for_selector("#app-shell:not(.hidden)", timeout=10000)
                page.wait_for_timeout(900)

            for tab in TABS:
                switch_tab(page, tab, width)

                if args.run_speedtest and tab == "speedtest":
                    page.click("#btn-start-speedtest")
                    page.wait_for_function("() => !document.getElementById('btn-start-speedtest').disabled", timeout=15000)
                    page.wait_for_timeout(600)

                req_ids = REQUIRED_OVERVIEW_IDS if tab == "overview" else []
                data = page.evaluate(JS_INSPECT_UNITS, {"requiredIds": req_ids, "tabId": tab})
                if not data.get("viewVisible"):
                    msg = f"[{vname}] {tab}: #view-{tab} is not visible after switching tab"
                    failures.append(msg)
                    print(f"FAIL {msg}")

                seen_keys = set()
                tab_checked = 0
                tab_passed = 0
                for item in data["results"]:
                    key = (item.get("label"), item.get("text"))
                    if key in seen_keys:
                        continue
                    seen_keys.add(key)
                    total_checked += 1
                    tab_checked += 1
                    errs = check_item(vname, item)
                    if errs:
                        failures.extend(errs)
                        for e in errs:
                            print(f"FAIL {e}")
                    else:
                        total_passed += 1
                        tab_passed += 1
                        vis_info = (
                            f" visual(num.left={item['numLeft']}<unit.left={item['unitLeft']})"
                            if item.get("visible") and item.get("numLeft") is not None
                            else ""
                        )
                        print(
                            f"PASS [{vname}] {item['label']} dir={item.get('direction')} "
                            f"text={item.get('text')!r}{vis_info}"
                        )

                for bare in data["bareRtl"]:
                    total_checked += 1
                    tab_checked += 1
                    msg = (
                        f"[{vname}] {tab}: bare number+unit in RTL container "
                        f"<{bare['tag']} id={bare['id']!r} class={bare['cls']!r}> "
                        f"dir={bare['direction']} text={bare['text']!r}"
                    )
                    failures.append(msg)
                    print(f"FAIL {msg}")

                tab_counts[tab] += tab_checked
                if tab_checked == 0:
                    if tab in expect_values:
                        msg = f"[{vname}] TAB {tab}: checked=0 in state={args.state} (expected values > 0)"
                        failures.append(msg)
                        print(f"FAIL {msg}")
                    else:
                        print(
                            f"TAB {tab}: no-values-in-state={args.state} "
                            f"(viewport={vname} visible={data.get('viewVisible')} checked=0 bare_rtl={len(data['bareRtl'])})"
                        )
                else:
                    print(
                        f"TAB [{vname}] {tab} state={args.state}: visible={data.get('viewVisible')} "
                        f"checked={tab_checked} passed={tab_passed} bare_rtl={len(data['bareRtl'])}"
                    )

            ctx.close()
        browser.close()

    # Aggregate empty-coverage and baseline-floor checks
    for tab in sorted(expect_values):
        if tab_counts.get(tab, 0) == 0:
            msg = f"EMPTY_COVERAGE: tab={tab} reported checked=0 in state={args.state} (expected > 0)"
            if msg not in failures:
                failures.append(msg)
                print(f"FAIL {msg}")

    if total_checked < args.min_checked:
        msg = f"BELOW_BASELINE: total checked={total_checked} < min_checked={args.min_checked} in state={args.state}"
        failures.append(msg)
        print(f"FAIL {msg}")

    tabs_summary = ",".join(f"{t}:checked={tab_counts[t]}" for t in TABS)
    print(
        f"SUMMARY: state={args.state} viewports={len(VIEWPORTS)} {tabs_summary} "
        f"checked={total_checked} passed={total_passed} failed={len(failures)} min_checked={args.min_checked}"
    )
    sys.exit(0 if not failures else 1)


if __name__ == "__main__":
    main()
