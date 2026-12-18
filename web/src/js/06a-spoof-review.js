  function spoofText(english, persian) {
    return state.lang === "en" ? english : persian;
  }

  function spoofCandidates() {
    return ($("lt-spoof-candidates")?.value || "").split(",").map(x => x.trim()).filter(Boolean);
  }

  function spoofCoverageLabel(coverage) {
    const number = new Intl.NumberFormat(state.lang === "en" ? "en" : "fa");
    const value = key => number.format(coverage[key]);
    if (coverage.requested_ipv4 == null) {
      return spoofText(
        "Auto selection · " + value("tested") + " tested · active limit " + value("active_limit"),
        "انتخاب خودکار · " + value("tested") + " آزموده · سقف آزمون فعال " + value("active_limit")
      );
    }
    return [
      value("requested_ipv4") + spoofText(" unique IPv4 addresses", " آدرس یکتای IPv4"),
      value("candidate_ipv4") + spoofText(" candidates", " نامزد آزمون"),
      value("tested") + spoofText(" tested", " آزموده"),
      value("untested_ipv4") + spoofText(" untested in range", " آزمون‌نشده در رنج"),
      spoofText("active limit ", "سقف آزمون فعال ") + value("active_limit")
    ].join(" · ");
  }

  function spoofPreviewLabel(coverage) {
    if (coverage.requested_ipv4 == null) return spoofCoverageLabel(coverage);
    const number = new Intl.NumberFormat(state.lang === "en" ? "en" : "fa");
    const total = number.format(coverage.requested_ipv4);
    const candidates = number.format(coverage.candidate_ipv4);
    const limit = number.format(coverage.active_limit);
    return spoofText(
      "Offline preview · " + total + " unique addresses · " + candidates + " candidates · active limit " + limit,
      "پیش‌نمایش آفلاین · " + total + " آدرس یکتا · " + candidates + " نامزد · سقف آزمون فعال " + limit
    );
  }

  function setSpoofLine(id, text) {
    const node = $(id);
    node.textContent = text;
    node.classList.toggle("hidden", !text);
  }

  function spoofReference(target) {
    const report = state.linktestReport;
    if (!report?.done || !report.started_at ||
        String(report.target_host || "").trim().toLowerCase() !== target.trim().toLowerCase()) {
      return null;
    }
    const carriers = (report.results || []).filter(row =>
      row.protocol === "tcp-tls" || row.protocol === "wss-tls"
    ).map(row => ({
      protocol: row.protocol,
      upload: row.upload?.status || "NOT_RUN",
      download: row.download?.status || "NOT_RUN"
    }));
    return carriers.length ? { started_at: report.started_at, carriers: carriers } : null;
  }

  function renderSpoofReview() {
    const report = state.spoofReport;
    const box = $("lt-spoof-results");
    const summary = $("lt-spoof-summary");
    if (!box || !summary) return;
    clearEl(box);
    clearEl(summary);
    box.classList.toggle("hidden", !report?.results?.length);
    summary.classList.toggle("hidden", !report);
    $("btn-spoof-download").classList.toggle("hidden", !report);
    $("btn-apply-spoof").classList.toggle("hidden", !report?.recommended_csv);
    if (!report) return;

    if (report.completed_at) summary.appendChild(el("p", {
      text: spoofText("Completed ", "زمان تکمیل ") + fmtDateTime(report.completed_at)
    }));
    if (report.coverage) summary.appendChild(el("p", { text: spoofCoverageLabel(report.coverage) }));
    if (report.kernel_rst_check) {
      const rstCls = report.kernel_rst_check === "ok" ? "is-ok" : report.kernel_rst_check === "missing_rst_drop" ? "is-warn" : "";
      const rstLbl = report.kernel_rst_check === "ok"
        ? spoofText("Kernel TCP RST DROP: Verified", "حذف TCP RST کرنل: فعال و تاییدشده")
        : report.kernel_rst_check === "missing_rst_drop"
          ? spoofText("Kernel TCP RST DROP: Missing!", "هشدار: قانون حذف TCP RST کرنل یافت نشد!")
          : spoofText("Kernel TCP RST DROP: Check peers", "بررسی حذف TCP RST کرنل روی هر دو سرور");
      summary.appendChild(el("div", { class: "lt-rst-note " + rstCls },
        el("strong", { text: rstLbl }),
        report.kernel_rst_hint ? el("div", { class: "mono ltr-val", style: "margin-top:4px;font-size:11px;", text: report.kernel_rst_hint }) : null
      ));
    }
    if (report.control) {
      const { before_ms: before, after_ms: after, return_path: rp, return_hits: rh, return_note: rn } = report.control;
      let retText;
      if (rp === "measured_ok") {
        retText = spoofText(
          "Bidirectional verified: control " + before + "/" + after + " ms · return probes OK (" + (rh || 0) + " hits: " + (rn || "raw") + ").",
          "تست دوطرفه تایید شد: کنترل " + before + "/" + after + " میلی‌ثانیه · مسیر برگشت سالم (" + (rh || 0) + " بسته: " + (rn || "raw") + ")."
        );
      } else if (rp === "measured_blocked") {
        retText = spoofText(
          "Return path blocked: control " + before + "/" + after + " ms · 0 return L3 packets reached Iran.",
          "مسیر برگشت مسدود است: کنترل " + before + "/" + after + " میلی‌ثانیه · هیچ بسته L3 به ایران نرسید."
        );
      } else {
        retText = spoofText(
          "Authenticated control: " + before + " ms before, " + after + " ms after. Return L3 not measured.",
          "تبادل کنترل احرازشده: " + before + " میلی‌ثانیه قبل، " + after + " میلی‌ثانیه بعد. مسیر برگشت L3 سنجیده نشد."
        );
      }
      summary.appendChild(el("p", { text: retText }));
    }
    if (Array.isArray(report.matrix) && report.matrix.length) {
      const mStrip = el("div", { class: "lt-matrix-strip" });
      for (const m of report.matrix) {
        mStrip.appendChild(el("span", {
          class: "lt-matrix-chip " + (m.passed ? "is-ok" : "is-bad"),
          title: m.note || ""
        },
        el("strong", { class: "mono ltr-val", text: m.profile + ":" + (m.port || "") }),
        el("span", { class: "badge " + (m.passed ? "badge-ok" : "badge-bad"), text: (m.hits || 0) + "/" + (m.sent || 0) })
        ));
      }
      summary.appendChild(mStrip);
    }
    if (report.reference_linktest) {
      const ref = report.reference_linktest;
      const time = fmtDateTime(ref.started_at);
      const rows = ref.carriers.map(row => row.protocol + ": " +
        spoofText("send ", "ارسال ") + stateBadgeInfo(row.upload).label + " / " +
        spoofText("receive ", "دریافت ") + stateBadgeInfo(row.download).label);
      summary.appendChild(el("p", { text: spoofText("Earlier link test for this peer: ", "آزمون قبلی همین همتا: ") +
        time + " · " + rows.join(" · ") }));
    } else {
      summary.appendChild(el("p", { text: spoofText(
        "No completed TCP/TLS or WSS reference test for this peer is loaded.",
        "آزمون تکمیل‌شدهٔ TCP/TLS یا WSS برای مقایسهٔ همین همتا در پنل موجود نیست."
      ) }));
    }
    for (const item of report.results || []) {
      const evidence = item.evidence;
      const label = evidence === "received_as_sent"
        ? spoofText("Received", "دریافت شد")
        : evidence === "received_rewritten"
          ? spoofText("Source rewritten", "مبدأ تغییر کرد")
          : spoofText("Unobserved", "مشاهده نشد");
      box.appendChild(el("div", { class: "lt-spoof-chip " + (item.passed ? "is-ok" : "") },
        el("div", null,
          el("strong", { class: "mono ltr-val", text: item.ip }),
          el("div", { class: "lt-row-note ltr-val", text: evidence === "not_observed"
            ? spoofText("Peer recorded no matching packet; cause unknown.", "همتا بستهٔ منطبق ثبت نکرد؛ علت مشخص نیست.")
            : item.note || "" })
        ),
        el("span", { class: "badge " + (item.passed ? "badge-ok" : "badge-muted"),
          text: label + " · " + (item.hits || 0) + "/" + (item.sent || 0) })
      ));
    }
  }

  function resetSpoofReview() {
    state.spoofRun?.abort();
    state.spoofPreview?.abort();
    state.spoofRun = null;
    state.spoofPreview = null;
    state.spoofReport = null;
    if ($("lt-spoof-preview")) {
      $("btn-spoof-stop").classList.add("hidden");
      setSpoofLine("lt-spoof-preview", "");
      setSpoofLine("lt-spoof-progress", "");
      renderSpoofReview();
    }
  }

  function parseSpoofArchive(input) {
    const report = JSON.parse(input);
    const limit = 64;
    const validCount = (n, max) => Number.isSafeInteger(n) && n >= 0 && n <= max;
    const hasRows = Array.isArray(report?.results) && report.results.length <= limit;
    if (!hasRows || !validCount(report.total_tested, limit)) {
      throw new Error(spoofText("Invalid link test report.", "فایل گزارش آزمون معتبر نیست."));
    }
    const results = report.results.map(row => {
      if (!row || typeof row.ip !== "string" || row.ip.length > 45 ||
          !validCount(row.sent, 1000) || !validCount(row.hits, 1000000) ||
          !["received_as_sent", "received_rewritten", "not_observed"].includes(row.evidence)) {
        throw new Error(spoofText("Invalid observation in report.", "یکی از مشاهدات گزارش معتبر نیست."));
      }
      return { ip: row.ip, sent: row.sent, hits: row.hits, evidence: row.evidence,
        passed: row.evidence === "received_as_sent", note: typeof row.note === "string" ? row.note.slice(0, 160) : "" };
    });
    const coverage = { tested: report.total_tested, active_limit: limit };
    const counts = report.coverage;
    if (counts?.mode === "explicit" &&
        ["requested_ipv4", "candidate_ipv4", "untested_ipv4"].every(key => validCount(counts[key], 4294967296))) {
      Object.assign(coverage, { mode: "explicit", requested_ipv4: counts.requested_ipv4,
        candidate_ipv4: counts.candidate_ipv4, untested_ipv4: counts.untested_ipv4 });
    }
    const parsed = { coverage: coverage, results: results, total_tested: report.total_tested };
    if (typeof report.completed_at === "string" && Number.isFinite(Date.parse(report.completed_at))) {
      parsed.completed_at = report.completed_at;
    }
    if (typeof report.target_host === "string" && report.target_host.length <= 255) parsed.target_host = report.target_host;
    if (validCount(report.control?.before_ms, 300000) && validCount(report.control?.after_ms, 300000)) {
      const rp = ["measured_ok", "measured_blocked", "not_measured"].includes(report.control?.return_path)
        ? report.control.return_path : "not_measured";
      parsed.control = {
        before_ms: report.control.before_ms,
        after_ms: report.control.after_ms,
        return_path: rp,
        return_hits: validCount(report.control.return_hits, 10000) ? report.control.return_hits : 0,
        return_note: typeof report.control.return_note === "string" ? report.control.return_note.slice(0, 160) : ""
      };
    }
    if (typeof report.kernel_rst_check === "string" && ["ok", "missing_rst_drop", "unknown"].includes(report.kernel_rst_check)) {
      parsed.kernel_rst_check = report.kernel_rst_check;
      if (typeof report.kernel_rst_hint === "string") parsed.kernel_rst_hint = report.kernel_rst_hint.slice(0, 240);
    }
    if (Array.isArray(report.matrix) && report.matrix.length <= 16) {
      parsed.matrix = report.matrix.filter(m => m && typeof m.profile === "string").map(m => ({
        profile: m.profile.slice(0, 32),
        port: validCount(m.port, 65535) ? m.port : 0,
        sent: validCount(m.sent, 100) ? m.sent : 0,
        hits: validCount(m.hits, 1000) ? m.hits : 0,
        passed: Boolean(m.passed),
        note: typeof m.note === "string" ? m.note.slice(0, 160) : ""
      }));
    }
    const reference = report.reference_linktest;
    const outcomes = ["PASS", "PARTIAL", "FAILED", "CANCELLED", "NOT_RUN"];
    if (typeof reference?.started_at === "string" && Number.isFinite(Date.parse(reference.started_at)) &&
        Array.isArray(reference.carriers) && reference.carriers.length <= 2) {
      const carriers = reference.carriers
        .filter(row => row && ["tcp-tls", "wss-tls"].includes(row.protocol))
        .map(row => ({ protocol: row.protocol,
          upload: outcomes.includes(row.upload) ? row.upload : "NOT_RUN",
          download: outcomes.includes(row.download) ? row.download : "NOT_RUN" }));
      if (carriers.length) parsed.reference_linktest = { started_at: reference.started_at, carriers: carriers };
    }
    return parsed;
  }

  function bindSpoofReview() {
    const preview = $("btn-spoof-preview");
    const scan = $("btn-spoof-scan");
    if (!preview || !scan) return;
    const stop = $("btn-spoof-stop");
    $("lt-spoof-candidates").addEventListener("input", function () {
      state.spoofPreview?.abort();
      setSpoofLine("lt-spoof-preview", "");
    });
    preview.addEventListener("click", async function () {
      if (state.spoofPreview) return;
      const request = new AbortController();
      state.spoofPreview = request;
      setButtonLoading(preview, "…");
      try {
        const result = await apiPost("/api/v1/linktest/spoof-preview",
          { candidates: spoofCandidates() }, false, request.signal);
        if (!request.signal.aborted) setSpoofLine("lt-spoof-preview", spoofPreviewLabel(result));
      } catch (err) {
        if (!request.signal.aborted) setSpoofLine("lt-spoof-preview", err.message);
      } finally {
        if (state.spoofPreview === request) state.spoofPreview = null;
        clearButtonLoading(preview);
      }
    });

    scan.addEventListener("click", async function () {
      if (state.spoofRun) return;
      applyPastedLinktestCode(($("lt-token")?.value || "").trim());
      const host = ($("lt-host")?.value || "").trim();
      if (!host) {
        toast(spoofText("Target host is required.", "نشانی همتا الزامی است."), "warn");
        return;
      }
      const request = new AbortController();
      state.spoofRun = request;
      state.spoofPreview?.abort();
      setSpoofLine("lt-spoof-preview", "");
      setButtonLoading(scan, "…");
      stop.classList.remove("hidden");
      setSpoofLine("lt-spoof-progress", spoofText("Test running…", "آزمون در حال اجراست…"));
      try {
        const report = await apiPost("/api/v1/linktest/spoof-scan", {
          target_host: host,
          base_port: parseInt($("lt-port")?.value, 10) || 9990,
          token: ($("lt-token")?.value || "").trim() || "AUTO",
          candidates: spoofCandidates(),
          probes_per: 3
        }, false, request.signal);
        if (request.signal.aborted) return;
        state.spoofReport = Object.assign({}, report, { reference_linktest: spoofReference(host) });
        renderSpoofReview();
        setSpoofLine("lt-spoof-progress", "");
      } catch (err) {
        if (!request.signal.aborted) setSpoofLine("lt-spoof-progress", err.message);
      } finally {
        if (state.spoofRun === request) {
          state.spoofRun = null;
          stop.classList.add("hidden");
        }
        clearButtonLoading(scan);
      }
    });
    stop.addEventListener("click", function () {
      if (!state.spoofRun) return;
      state.spoofRun.abort();
      setSpoofLine("lt-spoof-progress", state.spoofReport ? spoofText(
        "Test cancelled. Previous completed report is kept.",
        "آزمون متوقف شد. گزارش تکمیل‌شدهٔ قبلی حفظ شد."
      ) : spoofText("Test cancelled.", "آزمون متوقف شد."));
    });

    $("btn-spoof-download").addEventListener("click", function () {
      if (!state.spoofReport) return;
      const blob = new Blob([JSON.stringify(state.spoofReport, null, 2)], { type: "application/json" });
      const url = URL.createObjectURL(blob);
      const link = document.createElement("a");
      link.href = url;
      link.download = "raah-daro-spoof-report.json";
      document.body.appendChild(link);
      link.click();
      link.remove();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
    });

    const reportFile = $("lt-spoof-report-file");
    $("btn-spoof-open").addEventListener("click", function () {
      if (!state.spoofRun) reportFile.click();
    });
    reportFile.addEventListener("change", async function () {
      const file = reportFile.files[0];
      reportFile.value = "";
      if (!file || state.spoofRun) return;
      const auth = state.authStatus;
      try {
        if (file.size > 250 * 1000) {
          throw new Error(spoofText("Report exceeds 250 KB.", "حجم گزارش بیشتر از ۲۵۰ کیلوبایت است."));
        }
        const report = parseSpoofArchive(await file.text());
        if (state.spoofRun || state.authStatus !== auth) return;
        state.spoofReport = report;
        renderSpoofReview();
        setSpoofLine("lt-spoof-progress", spoofText("Saved report opened locally.", "گزارش ذخیره‌شده به‌صورت محلی باز شد."));
      } catch (err) {
        if (state.authStatus === auth) setSpoofLine("lt-spoof-progress", err.message);
      }
    });

    $("btn-apply-spoof").addEventListener("click", function () {
      const ipInput = $("lt-spoof-ips");
      if (ipInput && state.spoofReport?.recommended_csv) {
        ipInput.value = state.spoofReport.recommended_csv;
        toast(spoofText("Addresses copied to test form", "آدرس‌ها به فرم تست منتقل شدند"), "ok");
      }
    });
  }
