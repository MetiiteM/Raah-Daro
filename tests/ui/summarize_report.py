#!/usr/bin/env python3
"""Machine-checked summarizer for Playwright report.json and axe-core JSON output.

Usage:
  python3 tests/ui/summarize_report.py <report.json> [--axe <axe.json>]
  python3 tests/ui/summarize_report.py --axe <axe.json>

Exit codes:
  0  All Playwright and/or axe checks passed.
  1  One or more checks failed (console errors, failed requests, horizontal
     overflow > 0, secret/fingerprint DOM leaks, focus sample lacking
     outline=solid, or any critical/serious axe violation).
  2  Invalid CLI usage or unreadable input JSON.
"""

import argparse
import json
import sys

if hasattr(sys.stdout, "reconfigure"):
    sys.stdout.reconfigure(encoding="utf-8")
if hasattr(sys.stderr, "reconfigure"):
    sys.stderr.reconfigure(encoding="utf-8")


def summarize_playwright(path):
    with open(path, "r", encoding="utf-8") as f:
        data = json.load(f)

    groups = ("entry", "authenticated")
    total_views = 0
    total_console_errors = 0
    total_failed_requests = 0
    max_overflow = 0
    total_focus_samples = 0
    focus_missing_solid = 0
    secret_leaks = 0
    fp_leaks = 0
    failures = []

    print(f"=== Playwright Report Summary: {path} ===")
    for grp in groups:
        views = data.get(grp)
        if not isinstance(views, dict):
            continue
        for vname, m in views.items():
            total_views += 1
            cerrs = m.get("console_errors") or []
            freqs = m.get("failed_requests") or []
            overflow = int(m.get("horizontal_overflow_px", 0) or 0)
            scroll_h = int(m.get("scroll_height_px", 0) or 0)
            sec_leak = bool(m.get("secret_path_leaked_in_dom", False))
            fp_leak = bool(m.get("full_fingerprint_leaked_in_dom", False))
            focus = m.get("tab_focus_sample") or []

            total_console_errors += len(cerrs)
            total_failed_requests += len(freqs)
            if overflow > max_overflow:
                max_overflow = overflow
            if sec_leak:
                secret_leaks += 1
            if fp_leak:
                fp_leaks += 1

            bad_focus = [s for s in focus if "outline=solid" not in str(s)]
            total_focus_samples += len(focus)
            focus_missing_solid += len(bad_focus)

            status = "PASS"
            view_errs = []
            if cerrs:
                view_errs.append(f"console_errors={len(cerrs)}")
            if freqs:
                view_errs.append(f"failed_requests={len(freqs)}")
            if overflow > 0:
                view_errs.append(f"horizontal_overflow_px={overflow}")
            if sec_leak:
                view_errs.append("secret_path_leaked_in_dom=true")
            if fp_leak:
                view_errs.append("full_fingerprint_leaked_in_dom=true")
            if not focus:
                view_errs.append("tab_focus_sample=empty")
                focus_missing_solid += 1
            elif bad_focus:
                view_errs.append(f"focus_missing_solid={len(bad_focus)} ({bad_focus})")

            if view_errs:
                status = "FAIL"
                failures.append(f"{grp}/{vname}: " + ", ".join(view_errs))

            print(
                f"  {status} [{grp}] {vname}: console_errors={len(cerrs)} "
                f"failed_requests={len(freqs)} overflow_px={overflow} "
                f"scroll_h={scroll_h} focus={len(focus) - len(bad_focus)}/{len(focus)} solid"
            )

    if total_views == 0:
        failures.append("report.json contained 0 views in entry/authenticated groups")

    print(
        f"PLAYWRIGHT TOTALS: views={total_views} console_errors={total_console_errors} "
        f"failed_requests={total_failed_requests} max_overflow_px={max_overflow} "
        f"focus_solid={total_focus_samples - focus_missing_solid}/{total_focus_samples} "
        f"secret_leaks={secret_leaks} fp_leaks={fp_leaks}"
    )
    return failures


def summarize_axe(path):
    with open(path, "r", encoding="utf-8") as f:
        data = json.load(f)

    if not isinstance(data, dict) or not data:
        return ["axe JSON contained 0 audited pages"]

    total_pages = 0
    total_violations = 0
    total_critical = 0
    total_serious = 0
    failures = []

    print(f"=== axe-core Summary: {path} ===")
    for page_name, payload in data.items():
        total_pages += 1
        violations = (payload or {}).get("violations") or []
        crit = [v for v in violations if v.get("impact") == "critical"]
        ser = [v for v in violations if v.get("impact") == "serious"]
        mod = [v for v in violations if v.get("impact") == "moderate"]
        minor = [v for v in violations if v.get("impact") == "minor"]

        total_violations += len(violations)
        total_critical += len(crit)
        total_serious += len(ser)

        status = "FAIL" if (crit or ser) else "PASS"
        print(
            f"  {status} {page_name}: total={len(violations)} "
            f"critical={len(crit)} serious={len(ser)} moderate={len(mod)} minor={len(minor)}"
        )
        for v in violations:
            nodes = v.get("nodes") or []
            print(f"    - [{v.get('impact')}] {v.get('id')} ({len(nodes)} nodes): {v.get('help', '')}")
        if crit or ser:
            failures.append(f"axe/{page_name}: critical={len(crit)} serious={len(ser)}")

    print(
        f"AXE TOTALS: pages={total_pages} total_violations={total_violations} "
        f"critical={total_critical} serious={total_serious}"
    )
    return failures


def main():
    parser = argparse.ArgumentParser(description="Verify Playwright report.json and axe-core JSON summaries.")
    parser.add_argument("report", nargs="?", help="Path to Playwright report.json")
    parser.add_argument("--axe", dest="axe", help="Path to axe-core JSON output")
    args = parser.parse_args()

    if not args.report and not args.axe:
        parser.print_usage(sys.stderr)
        sys.exit(2)

    all_failures = []
    if args.report:
        all_failures.extend(summarize_playwright(args.report))
    if args.axe:
        all_failures.extend(summarize_axe(args.axe))

    if all_failures:
        print("FAILED CHECKS:", file=sys.stderr)
        for item in all_failures:
            print(f"  - {item}", file=sys.stderr)
        sys.exit(1)

    print("RESULT: ALL CHECKS PASSED")
    sys.exit(0)


if __name__ == "__main__":
    main()
