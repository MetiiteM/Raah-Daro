#!/usr/bin/env python3
"""Headless Chromium UI verification harness for the Raah-Daro web panel (B2).

Usage:
  python3 tests/ui/capture_panel.py <panel-url> [out-dir] [username] [password]

Captures mobile (375x812) and desktop (1440x900) in both dark and light themes:
  - Entry / login screen
  - Authenticated views (overview, routing, mappings, speedtest, system, settings)
    when username and password (or RAAH_DARO_TEST_USER / RAAH_DARO_TEST_PASS) are supplied.

Checks:
  - console_errors (must be empty)
  - failed_requests (must be empty; panel must be self-contained)
  - horizontal_overflow_px (must be 0 on mobile)
  - tab_focus_sample (5 Tab presses; checks visible activeElement focus target)
"""

import json
import os
import re
import sys
from urllib.parse import urlparse
from playwright.sync_api import sync_playwright

if len(sys.argv) < 2:
    print("Usage: capture_panel.py <URL> [OUT_DIR] [USER] [PASS]", file=sys.stderr)
    sys.exit(2)

URL = sys.argv[1]
SECRET_PATH = urlparse(URL).path.strip("/")
OUT = sys.argv[2] if len(sys.argv) > 2 else "/tmp/panel-capture"
USER = sys.argv[3] if len(sys.argv) > 3 else os.environ.get("RAAH_DARO_TEST_USER", "")
PASS = sys.argv[4] if len(sys.argv) > 4 else os.environ.get("RAAH_DARO_TEST_PASS", "")
os.makedirs(OUT, exist_ok=True)

VIEWPORTS = {"mobile": (375, 812), "desktop": (1440, 900)}
THEMES = ["dark", "light"]
AUTH_TABS = ["overview", "routing", "mappings", "speedtest", "system", "settings"]
report = {"entry": {}, "authenticated": {}}


def collect_metrics(page, out_png, tabs_count=5):
    page.screenshot(path=out_png, full_page=True)
    overflow = page.evaluate("document.documentElement.scrollWidth - document.documentElement.clientWidth")
    scroll_height = page.evaluate("document.documentElement.scrollHeight")
    body_text = page.evaluate("document.body ? (document.body.innerText || '') : ''")
    secret_leaked = bool(SECRET_PATH and (SECRET_PATH in body_text))
    fp_leaked = bool(re.search(r"\b[0-9a-f]{64}\b", body_text, re.I))
    focused = []
    for _ in range(tabs_count):
        page.keyboard.press("Tab")
        focused.append(
            page.evaluate(
                "(() => { const a = document.activeElement; if (!a) return ''; "
                "const cs = getComputedStyle(a); "
                "return `${a.tagName.toLowerCase()}#${a.id||''}.${(a.className||'').toString().trim().replace(/\\s+/g,'.')} outline=${cs.outlineStyle}`; })()"
            )
        )
    return overflow, scroll_height, secret_leaked, fp_leaked, focused


def apply_theme(page, theme):
    page.evaluate(
        "(t) => { try { localStorage.setItem('raah_daro_theme', t); } catch(_) {} document.documentElement.setAttribute('data-theme', t); }",
        theme,
    )
    page.wait_for_timeout(200)


def launch_chromium(p):
    for kwargs in ({}, {"channel": "chrome"}, {"channel": "msedge"}):
        try:
            return p.chromium.launch(**kwargs)
        except Exception as exc:
            last_err = exc
    raise last_err


with sync_playwright() as p:
    browser = launch_chromium(p)
    for vname, (w, h) in VIEWPORTS.items():
        for theme in THEMES:
            ctx = browser.new_context(
                viewport={"width": w, "height": h},
                ignore_https_errors=True,
                color_scheme=theme,
            )
            ctx.add_init_script(f"try {{ localStorage.setItem('raah_daro_theme', {json.dumps(theme)}); }} catch(_) {{}}")
            page = ctx.new_page()
            console_errors, failed_requests = [], []

            def on_console(m):
                if m.type == "error":
                    console_errors.append(m.text)

            def on_req_failed(r):
                failed_requests.append(r.url)

            page.on("console", on_console)
            page.on("requestfailed", on_req_failed)

            # 1. Entry / Login screen
            page.goto(URL, wait_until="networkidle")
            apply_theme(page, theme)
            page.wait_for_timeout(800)
            key = f"{vname}-{theme}"
            overflow, scroll_h, sec_leak, fp_leak, focused = collect_metrics(page, os.path.join(OUT, f"{key}.png"))
            report["entry"][key] = {
                "console_errors": list(console_errors),
                "failed_requests": list(failed_requests),
                "horizontal_overflow_px": overflow,
                "scroll_height_px": scroll_h,
                "secret_path_leaked_in_dom": sec_leak,
                "full_fingerprint_leaked_in_dom": fp_leak,
                "tab_focus_sample": focused,
            }

            # 2. Authenticated screens (if test credentials provided)
            if USER and PASS:
                if page.locator("#login-username").is_visible():
                    page.fill("#login-username", USER)
                    page.fill("#login-password", PASS)
                    page.click("#btn-login-submit")
                    page.wait_for_selector("#app-shell:not(.hidden)", timeout=10000)
                    apply_theme(page, theme)
                    page.wait_for_timeout(900)

                for tab in AUTH_TABS:
                    # Click desktop rail tab or mobile tab (or switch via visible tab selector)
                    if w >= 1025:
                        sel = f".nav-item[data-tab='{tab}']"
                    else:
                        sel = f".mtab-btn[data-tab='{tab}']"
                    loc = page.locator(sel)
                    if loc.count() > 0 and loc.first.is_visible():
                        loc.first.click()
                    else:
                        page.evaluate(
                            "(tb) => { const btn = document.querySelector(`.nav-item[data-tab='${tb}']`); if (btn) btn.click(); }",
                            tab,
                        )
                    page.wait_for_timeout(500)
                    tkey = f"auth-{tab}-{key}"
                    # Capture all tabs on desktop-dark and mobile-dark; overview on all 4 viewport/theme combos
                    capture_this = (tab == "overview") or (theme == "dark")
                    if capture_this:
                        t_overflow, t_h, t_sec, t_fp, t_focused = collect_metrics(
                            page, os.path.join(OUT, f"{tkey}.png"), tabs_count=3
                        )
                        report["authenticated"][tkey] = {
                            "console_errors": list(console_errors),
                            "failed_requests": list(failed_requests),
                            "horizontal_overflow_px": t_overflow,
                            "scroll_height_px": t_h,
                            "secret_path_leaked_in_dom": t_sec,
                            "full_fingerprint_leaked_in_dom": t_fp,
                            "tab_focus_sample": t_focused,
                        }
            ctx.close()
    browser.close()

with open(os.path.join(OUT, "report.json"), "w", encoding="utf-8") as f:
    json.dump(report, f, ensure_ascii=False, indent=2)
print("saved to", OUT)
