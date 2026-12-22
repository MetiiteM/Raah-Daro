# Release candidate review

This checklist is for a development branch. It does not publish a release or authorize a deployment. Record the exact commit, build platform, test logs and any skipped checks for each run. Do not carry a pass forward from another commit.

## Automated checks

- [ ] Run `make check` on Linux, including the vendored Go tests and race checks. Review skips separately.
- [ ] Run `make test-installer` in a disposable environment. Check both Linux binaries and verify the generated checksum manifest. Do not publish these local artifacts.
- [ ] Run `bash tests/installer/upgrade.sh` with the baseline tag available locally. Check fresh installation, upgrade, manual rollback and failed restart recovery. This fixture replaces systemd and account operations.
- [ ] Run `make build` and `python3 tests/e2e/panel_pair.py bin/raah-daro`. Check that management changes stay on the selected node.
- [ ] Run the panel tests in the operator workflow, including usage history. Verify that the working tree has no generated changes after the build.

## Isolated operator rehearsal

- [ ] In a clean Linux VM with real systemd, use the candidate installer and matching offline binary. Check `rd version`, first interactive launch, `--no-menu`, reopening with `sudo rd` and non-root service ownership.
- [ ] On two disposable nodes, complete setup and confirm a request through a test mapping. Record recovery time, failed requests and the fate of open connections during an upgrade and a rollback. A running process alone does not establish availability.
- [ ] Verify recovery of settings, credentials and profile state from a protected backup. Compare permissions as well as file contents. A binary rollback does not undo data changes.
- [ ] Check terminal and panel workflows in both languages where supported. Exercise keyboard navigation, narrow screens and a physical phone. Record browser and OS versions. A WebKit emulator does not establish Safari compatibility.
- [ ] Review CPU, memory, disk growth and history gaps under sustained load. Distinguish accelerated history tests from wall-clock observations.

## Decision

Document unresolved issues, missing hardware coverage and rollback limitations. Keep the branch untagged until the release owner approves the candidate. The public one-line installer follows published releases and cannot validate an unpublished branch.
