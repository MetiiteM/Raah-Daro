  function renderRouteSummary(st, active, best, drained) {
    const fa = state.lang === "fa";
    const primary = st.role === "primary";
    $("local-role").textContent = primary ? (fa ? "ایران" : "Iran") : (fa ? "خارج" : "Remote");
    $("peer-role").textContent = primary ? (fa ? "خارج" : "Remote") : (fa ? "ایران" : "Iran");
    $("local-id").textContent = st.node_id ? "#" + st.node_id.slice(0, 8) : "—";
    const backups = active.filter(p => best.path_id && p.info &&
      p.info.remote_node_id === best.remote_node_id && p.info.path_id !== best.path_id &&
      p.info.state === "UP" && !p.stale && !drained.has(p.info.path_id));
    const backup = backups.find(p => p.resume_ready) || backups[0];
    $("topology").classList.toggle("connected", !!best.path_id);
    $("topology").classList.toggle("has-backup", !!backup);
    const caption = $("backup-caption");
    caption.textContent = best.path_id ? (fa ? "بدون مسیر دوم سالم" : "No healthy alternate") : "—";
    if (backup) {
      caption.replaceChildren(el("bdi", {class: "mono", text: backup.info.carrier}),
        backup.resume_ready ? (fa ? " · آمادهٔ بازیابی" : " · Resume ready") : (fa ? " · متصل" : " · Connected"));
    }
    const sample = state.samples.at(-1);
    for (const key of ["rx", "tx"]) {
      const value = st.daemon_running ? sample?.[key] : null;
      $(key + "-rate").replaceChildren(unitValEl(rateText(value), "Mbps"));
    }
    const box = $("recent-events");
    const labels = fa ? {
      path_up: "اتصال مسیر", path_down: "قطع مسیر", path_health: "تغییر سلامت مسیر",
      route_switch: "تغییر مسیر", mapping_added: "افزودن پورت", mapping_removed: "حذف پورت"
    } : {};
    const events = (state.events?.events || []).slice(-3).reverse();
    box.replaceChildren();
    if (!events.length) box.textContent = fa ? "هنوز رویدادی ثبت نشده است." : "No events yet.";
    for (const event of events) {
      const title = labels[event.type] || String(event.type || "event").replaceAll("_", " ");
      const tone = event.type === "path_up" ? "rx" :
        event.type === "path_down" || event.severity === "warn" ? "event-warning" : "tx";
      const detail = [event.carrier, event.state, event.reason || event.message].filter(Boolean).join(" · ");
      box.appendChild(el("div", { class: "recent-row" },
        el("span", { class: "event-icon " + tone, text: event.type === "route_switch" ? "⇄" : "●" }),
        el("div", {}, el("strong", { text: title }), el("bdi", { text: detail, title: detail })),
        el("time", { class: "mono ltr-val", text: fmtClockShort(event.timestamp) })));
    }
  }

  function bindOverviewTools() {
    $("chart-window").addEventListener("change", renderChart);
    $("open-actions").addEventListener("click", function () {
      const actions = $("node-actions");
      actions.open = true;
      actions.querySelector("summary").focus();
      actions.scrollIntoView({block:"center"});
    });
    $("all-events").addEventListener("click", function () {
      setTab("manage");
      setManageSubtab("doctor");
      $("events-stream").scrollIntoView({block:"center"});
    });
    document.addEventListener("keydown", function (event) {
      const dialog = $("dialog-backdrop");
      if (event.key !== "Tab" || dialog.classList.contains("hidden")) return;
      const controls = Array.from(dialog.querySelectorAll("button,input,select,textarea,a[href],[tabindex]"))
        .filter(node => node.tabIndex >= 0 && !node.disabled && node.getClientRects().length);
      const first = controls[0], last = controls.at(-1);
      if (first && document.activeElement === (event.shiftKey ? first : last)) {
        event.preventDefault();
        (event.shiftKey ? last : first).focus();
      }
    });
  }
