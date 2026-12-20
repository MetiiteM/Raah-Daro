  /* =========================================================
     TAB 3: TUNNELS (CARRIERS + PATHS) & PORT MAPPINGS
  ========================================================= */
  const pendingProtocols = new Set();
  let protocolRevision = 0;
  async function saveProtocol(payload) {
    const name = payload.name;
    if (!state.controlsEnabled || pendingProtocols.has(name)) return;
    pendingProtocols.add(name);
    renderTunnels();
    try {
      const reply = await apiPost("/api/v1/transports/update", payload);
      const changed = reply?.transports?.find(e => e.spec.name === name);
      if (!changed) throw new Error(state.lang === "en" ? "Missing protocol status" : "وضعیت پروتکل دریافت نشد");
      protocolRevision++;
      state.transports.transports = state.transports.transports.map(e => e.spec.name === name ? changed : e);
      toast(state.lang === "en" ? "Protocol saved" : "وضعیت پروتکل ذخیره شد", "ok");
    } catch (err) {
      toast(err.message, "bad");
    } finally {
      pendingProtocols.delete(name);
      renderTunnels();
    }
  }

  const profileTimings=new Map();
  function renderProfileMonitor(rows) {
    const banner = $("profile-recommendations");
    if (banner) {
      clearEl(banner);
      for (const row of rows.filter(p=>p.best)) {
        const paired = new Set((row.history || []).map(h=>h.direction)).size===2;
        const heading = state.lang==="en" ? (paired ? "Recommended" : "Only direction measured") : (paired ? "پیشنهاد بر اساس دو جهت" : "فقط یک جهت اندازه‌گیری شده");
        banner.appendChild(el("div",{class:"lt-meta-bar"},el("span",{text:heading+" · "+row.name}),el("bdi",{class:"badge badge-ok",text:row.best})));
      }
      banner.hidden = !banner.children.length;
    }
    const box = $("profile-monitor");
    if (!box) return;
    const open = new Set(Array.from(box.querySelectorAll("details[open]"), d => d.dataset.name));
    const focused = box.contains(document.activeElement) && document.activeElement.closest("details");
    clearEl(box);
    box.hidden = !rows.length;
    if (box.hidden) return;
    const fa = state.lang !== "en";
    const label = (en, persian) => fa ? persian : en;
    const states = {LIMIT_REACHED:"سقف مصرف پر شد", UP:"متصل", WAITING:"در انتظار", RECOVERING:"بازیابی", DEGRADED:"افت کیفیت", ONE_WAY:"قطع یک‌طرفه", STALLED:"توقف انتقال", ERROR:"خطا", OFF:"خاموش", DOWN:"قطع"};
    const short=id=>id?String(id).slice(0,10):"—";
    const peers=[...new Set(rows.map(r=>r.peer_id).filter(Boolean))];
    const active=rows.filter(r=>r.paths>0&&["UP","DEGRADED"].includes(r.state)&&!(Date.now()-Date.parse(r.observed)>20000));
    const lat=active.filter(r=>r.rtt>0);
    const speed=active.reduce((a,r)=>a+(r.up||0)+(r.down||0),0);
    const side=(title,id)=>el("div",null,el("small",{text:title}),el("bdi",{text:id}));
    box.append(el("div",{class:"rd-route"},
      side(label("Local","محلی"),short(state.status?.node_id)),
      el("div",null,el("bdi",{dir:"ltr",text:"⇄  "+(lat.length?Math.round(lat.reduce((n,r)=>n+r.rtt,0)/lat.length)+" ms":"—")+" · "+(active.length?speed.toFixed(1)+" Mbps":"—")+"  ⇄"}),
        el("small",{text:label("Active tunnels","تونل فعال")+" · "+active.length+" / "+rows.length})),
      side(label("Remote","مقابل"),peers.length>1?peers.length+label(" nodes"," گره"):short(peers[0]))));
    const title = label("Independent tunnels", "تونل‌های مستقل");
    box.appendChild(el("div", {class:"section-label-row"}, el("h2",{class:"sub-heading",text:title}),
      el("span",{class:"badge badge-muted",text:String(rows.length)})));
    const list = el("div",{class:"profile-list"});
    box.appendChild(list);
    const number = n => Number(n || 0).toFixed(1);
    const cell = (key, val) => el("div",{class:"profile-cell"},el("span",{text:key}),el("bdi",{text:val}));
    for (const row of rows) {
      const item = el("details",{class:"profile-item"});
      item.dataset.name = row.name;
      item.open = open.has(row.name);
      const online = row.paths > 0;
      const stale = Date.now() - Date.parse(row.observed) > 20000 && Math.abs(Date.now() - Date.parse(state.status.observed_at)) < 20000;
      const status = stale ? label("Stale","قدیمی") : fa ? states[row.state] || row.state : row.state;
      const fmtUp = sec => sec > 3600 ? Math.floor(sec/3600)+"h "+Math.floor((sec%3600)/60)+"m" : sec > 60 ? Math.floor(sec/60)+"m" : sec > 0 ? sec+"s" : "—";
      const top = el("summary",null,
        el("div",{class:"profile-name"},el("bdi",{text:row.name}),el("small",{dir:"ltr",text:(row.direction||"")+" · "+row.protocol+(row.peer_ip?" · "+row.peer_ip:"")})),
        el("span",{class:"profile-health", text:status}),
        cell(label("Connections","اتصال فعال"), String(row.connections)+(row.uptime_sec?" · "+fmtUp(row.uptime_sec):"")),
        cell(label("Send / receive","ارسال / دریافت"), online ? number(row.up)+" / "+number(row.down)+" Mbps":"—"),
        cell(label("RTT / loss / retx","تأخیر / افت / بازارسال"),online ? number(row.rtt)+" ms / "+number(row.loss)+"%"+(row.retransmit_pct!=null?" / "+number(row.retransmit_pct)+"%":""):"—"),
        el("span",{class:"profile-arrow",text:"⌄"}));
      item.dataset.state = stale ? "STALE" : row.state;
      const tools=el("div",{class:"rd-tools"});
      const history=profileTimings.get(row.name)||[];
      if(row.observed&&history.at(-1)?.at!==row.observed){
        history.push({at:row.observed,v:online?row.rtt:0});if(history.length>24)history.shift();
        profileTimings.set(row.name,history);
      }
      const spark=el("div",{class:"rd-spark",role:"img","aria-label":"RTT · ms",dir:"ltr"});
      const peak=Math.max(1,...history.map(x=>x.v||0));
      for(const h of history){
        const bar=el("i",{title:h.v?Number(h.v).toFixed(1)+" ms":"—"});
        bar.style.height=Math.max(2,Math.round(24*h.v/peak))+"px";spark.append(bar);
      }
      tools.append(el("bdi",{class:"rd-dir",text:row.direction==="direct"?"Direct":"Reverse"}),spark,
        el("bdi",{text:label("Ports","پورت‌ها")+" · "+(row.ports?.join(", ")||"—")}));
      if(state.controlsEnabled){
        const sw=managedButton(null,row.state==="OFF"?"OFF":"ON",e=>switchLocal(row,e.currentTarget));
        sw.setAttribute("role","switch");sw.setAttribute("aria-checked",String(row.state!=="OFF"));sw.setAttribute("aria-label",row.name);
        tools.append(sw);
      }
      tools.append(profileQuota(row));
      item.appendChild(top);
      const info = el("div",{class:"profile-info"});
      info.appendChild(cell(label("Sent / received","حجم ارسال / دریافت"),fmtBytes(row.tx)+" / "+fmtBytes(row.rx)));
      info.appendChild(cell(label("Jitter","نوسان"), online ? number(row.jitter)+" ms":"—"));
      info.appendChild(cell(label("Last outage","آخرین قطعی"),row.outage ? fmtDateTime(row.outage):"—"));
      info.appendChild(cell(label("Recovered","بازگشت اتصال"),row.recovery ? fmtDateTime(row.recovery):"—"));
      const peer = row.peer;
      if (peer) {
        info.appendChild(cell(label("Remote ports","پورت‌های سمت مقابل"), peer.stale ? label("Stale","قدیمی") :
          (peer.port_sync||[]).map(p=>p.port+(p.udp?" TCP+UDP":" TCP")).join(", ") || "—"));
        if (!peer.stale && peer.test_sync) info.appendChild(cell(label("Peer test","تست سمت مقابل"),peer.test_sync.progress+"%"));
      }
      if (row.test) info.appendChild(cell(label("Local test","تست محلی"),row.test.progress+"%"));
      if (row.best) info.appendChild(cell(label("Best measured · 24h","بهترین نتیجهٔ ثبت‌شده در ۲۴ ساعت"), row.best));
      item.appendChild(info);
      if (row.history && row.history.length) {
        const log = el("div",{class:"profile-log"});
        log.appendChild(el("strong",{text:label("Link tests · last 24 hours · tester TX / RX","تست‌های ۲۴ ساعت اخیر · ارسال / دریافت از دید آزمایش‌کننده")}));
        for (const v of row.history) log.appendChild(el("div",{dir:"ltr",text:fmtDateTime(v.at)+" · "+v.protocol+" / "+v.direction+" · "+(v.passed ? number(v.up)+" / "+number(v.down)+" Mbps" : label("incomplete","ناقص"))+" · RTT "+number(v.rtt)+" ms · Jitter "+number(v.jitter)+" ms · Loss "+number(v.loss)+"%"}));
        item.appendChild(log);
      }
      list.appendChild(el("article",{class:"rd-card"},item,tools));
      if (focused && focused.dataset.name===row.name) top.focus({preventScroll:true});
    }
  }

  function renderTunnels() {
    initManaged();
    renderProfileMonitor((state.status || {}).profiles || []);
    const st = state.status || {};
    const ps = state.paths || {};
    const polResp = state.policy || {};
    const pol = polResp.policy || {};
    const trResp = state.transports || {};
    const active = ps.active_paths || [];
    const conns = ps.connectors || [];
    const drained = new Set(pol.drained_paths || []);
    const effMode = pol.mode || st.routing_mode || "quality";

    document.querySelectorAll(".seg-btn").forEach(function (btn) {
      btn.setAttribute("aria-pressed", btn.getAttribute("data-mode") === effMode ? "true" : "false");
    });

    if ($("policy-pin-badge")) {
      const pinPath = pol.pinned_path_id || "";
      const pinCar = pol.pinned_carrier || "";
      let pinTxt = state.lang === "en" ? "auto" : "خودکار";
      if (pinPath) {
        const pParts = pinPath.split(":");
        pinTxt = "pin: " + (pParts[0] || pinPath) + (pParts.length >= 3 ? " #" + pParts[pParts.length - 1].slice(0, 6) : "");
      } else if (pinCar) {
        pinTxt = "pin: " + pinCar;
      }
      $("policy-pin-badge").textContent = pinTxt;
    }

    const fbPol = pol.fallback || {};
    const fbState = st.fallback_state || "PRIMARY";
    const fbBadge = $("tunnels-fallback-badge");
    if (fbBadge) {
      const isCdn = String(fbState).toUpperCase() === "CDN_FALLBACK";
      fbBadge.className = "badge mono ltr-val " + (isCdn ? "badge-warn" : "badge-ok");
      fbBadge.textContent = fbState;
    }
    if ($("fb-enabled") && document.activeElement !== $("fb-enabled")) {
      $("fb-enabled").checked = Boolean(fbPol.enabled);
    }
    if ($("fb-endpoints") && document.activeElement !== $("fb-endpoints")) {
      const eps = fbPol.backup_endpoints || st.backup_endpoints || [];
      $("fb-endpoints").value = eps.join(", ");
    }

    // 1. Registered Carriers Grid
    const trList = trResp.transports || [];
    if ($("carriers-count")) $("carriers-count").textContent = String(trList.length);
    const grid = $("carriers-grid");
    if (grid) {
      const en = state.lang === "en";
      const focus = grid.contains(document.activeElement) ? document.activeElement.dataset.control : "";
      const opened = new Set(Array.from(grid.querySelectorAll("details[open]"), d => d.dataset.name));
      const items = document.createDocumentFragment();
      for (const entry of trList) {
        const spec = entry.spec || {}, elig = spec.eligible_for || {}, av = entry.availability || {};
        const name = spec.name;
        if (!name) continue;
        const title = entry.display_name || name;
        const emergency = spec.role === "emergency";
        const on = !!(spec.enabled && elig.real_traffic);
        const healthOnly = !!(spec.enabled && elig.health_check && !on);
        const status = on ? (en ? "ON" : "روشن") : healthOnly ? (en ? "Health only" : "فقط سلامت")
          : spec.enabled ? (en ? "No traffic" : "بدون ترافیک") : (en ? "OFF" : "خاموش");
        const role = emergency ? t("carrier_emergency", "Emergency") :
          spec.role === "primary" ? t("carrier_primary", "Primary") : t("carrier_backup", "Backup");
        const control = key => name + "/" + key;
        const locked = !state.controlsEnabled || pendingProtocols.has(name);
        const sw = el("button", {
          type: "button", class: "switch-btn carrier-ctrl", role: "switch",
          "data-control": control("traffic"), "aria-checked": String(on),
          "aria-label": title + (en ? " real traffic" : " ترافیک واقعی")
        }, el("span", {class: "switch-knob"}));
        sw.disabled = locked;

        function change(trigger, payload) {
          const apply = () => saveProtocol(payload);
          const stopping = on && (!payload.enabled || payload.eligible_for?.real_traffic === false);
          if (stopping || (emergency && !spec.enabled && payload.enabled)) {
            openConfirmModal({
              title, trigger, onConfirm: apply,
              message: stopping ? (en ? "Stop real traffic on this protocol?" : "ترافیک واقعی این پروتکل قطع شود؟")
                : (en ? "Enable emergency protocol?" : "پروتکل اضطراری فعال شود؟"),
              warning: stopping ? (en ? "Active connections may drop." : "ممکن است اتصال‌های فعال قطع شوند.")
                : (en ? "Requires CAP_NET_RAW on both peers." : "هر دو گره به مجوز CAP_NET_RAW نیاز دارند."),
              confirmLabel: en ? "Confirm" : "تأیید"
            });
          } else apply();
        }

        sw.onclick = () => change(sw, {name, enabled: !on});
        function option(key, label, checked) {
          const cb = el("input", {type:"checkbox", class:"carrier-ctrl", "data-control":control(key)});
          cb.checked = checked;
          cb.disabled = locked;
          cb.onchange = function () {
            const value = cb.checked;
            cb.checked = checked;
            const scopes = {health_check:!!elig.health_check, real_traffic:!!elig.real_traffic,
              load_balancing:!!elig.load_balancing};
            let enabled = !!spec.enabled;
            if (key === "only") {
              enabled = value;
              scopes.real_traffic = false;
              if (value) scopes.health_check = true;
            } else {
              scopes[key] = value;
              if (key === "health_check" && healthOnly && !value) enabled = false;
            }
            change(cb, {name, enabled, eligible_for:scopes});
          };
          return el("label", {class:"scope-chk"}, cb, label);
        }
        const advanced = el("details", {"data-name":name, class:"protocol-options"},
          el("summary", {"data-control":control("advanced"), text:en ? "Advanced" : "پیشرفته"}),
          el("div", {class:"carrier-scopes"},
            option("only", en ? "Health only" : "فقط بررسی سلامت", healthOnly),
            option("health_check", t("scope_hc", "Health checks"), !!elig.health_check),
            option("load_balancing", t("scope_lb", "Load balancing"), !!elig.load_balancing)));
        advanced.open = opened.has(name);
        items.appendChild(el("div", {class:"carrier-card"+(on?" is-enabled":"")+(emergency?" is-emergency":""),
          "aria-busy":String(pendingProtocols.has(name))},
          el("div",{class:"carrier-head"},el("strong",{dir:"ltr",text:title}),sw),
          el("div",{class:"carrier-badges"},
            el("span",{class:"badge "+(on?"badge-ok":healthOnly?"badge-warn":"badge-muted"), text:status}),
            el("span",{class:"badge "+(emergency?"badge-emergency":"badge-muted"),text:role}),
            el("span",{class:"mono",text:(en?"Priority ":"اولویت ")+(spec.priority||0)})),
          advanced,
          el("div",{class:"carrier-foot"},
            el("bdi",{class:"mono",text:name}),
            el("span",{text:(en?"Paths ":"مسیر ")+(av.active_paths||0)+" · "+(en?"Errors ":"خطا ")+(av.consecutive_failures||0)}))));
      }
      grid.replaceChildren(items);
      if (focus) Array.from(grid.querySelectorAll("[data-control]")).find(c => c.dataset.control === focus)?.focus({preventScroll:true});
    }

    // 2. Live Active Paths & Outbound Connectors (when non-empty)
    const pathsBox = $("active-paths-box");
    const pathsList = $("live-paths-list");
    if ($("connectors-count")) $("connectors-count").textContent = active.length + " / " + conns.length;
    if (pathsBox && pathsList) {
      clearEl(pathsList);
      if (active.length === 0 && conns.length === 0) {
        pathsBox.classList.add("hidden");
      } else {
        pathsBox.classList.remove("hidden");
        const stack = el("div", { class: "compact-list" });
        for (const p of active) {
          const info = p.info || {};
          const pm = formatPathMeta(p);
          const pid = pm.pid;
          const isBest = pid !== "" && pid === st.best_path_id;
          const isDrained = drained.has(pid);
          const isPinned = pol.pinned_path_id === pid;
          const stInfo = stateBadgeInfo(isDrained ? "DRAINING" : info.state);

          const pinBtn = el("button", { type: "button", class: "btn btn-sm ctrl-need", text: isPinned ? t("unpin_btn", "لغو پین") : (state.lang === "en" ? "Pin" : "پین") });
          pinBtn.disabled = !state.controlsEnabled;
          pinBtn.addEventListener("click", function () {
            runAction(pinBtn, async function () {
              await apiPost("/api/v1/policy/pin", isPinned ? { unpin: true } : { path_id: pid, strict: false });
            });
          });

          const drainBtn = el("button", { type: "button", class: "btn btn-sm ctrl-need", text: isDrained ? t("qa_undrain", "بازگردانی") : t("qa_drain", "تخلیه") });
          drainBtn.disabled = !state.controlsEnabled;
          drainBtn.addEventListener("click", function () {
            runAction(drainBtn, async function () {
              await apiPost("/api/v1/paths/drain", { path_id: pid, drain: !isDrained });
            });
          });

          stack.appendChild(el("div", { class: "ledger-row" + (isBest ? " is-best" : ""), title: pid },
            el("div", { class: "head-actions" },
              el("span", { class: "badge badge-muted mono ltr-val", text: pm.carrier }),
              pm.dirLabel ? el("span", { class: "badge badge-muted", text: pm.dirLabel }) : null,
              el("strong", { class: "mono ltr-val", style: "font-size:12.5px;", text: pm.label }),
              isBest ? el("span", { class: "badge badge-info", text: t("path_best_lbl", "بهترین") }) : null,
              el("span", { class: "badge " + stInfo.cls, text: stInfo.label }),
              unitTextEl(fmtDurText(info.ewma_rtt || info.last_rtt)),
              unitValEl((Number(info.loss_rate || 0) * 100).toFixed(1), "%")
            ),
            el("div", { class: "head-actions" }, pinBtn, drainBtn)
          ));
        }
        for (const c of conns) {
          const cBadge = stateBadgeInfo(c.state);
          const noteTxt = c.last_error
            ? c.last_error
            : (c.attempts > 0 ? ((state.lang === "en" ? "attempts: " : "تلاش ") + c.attempts) : "");
          stack.appendChild(el("div", { class: "ledger-row" },
            el("div", { class: "head-actions" },
              el("span", { class: "badge badge-muted", text: t("conn_outbound_lbl", "کانکتور خروجی") }),
              el("span", { class: "mono ltr-val", style: "font-size:12.5px;", text: c.target_addr }),
              el("span", { class: "badge " + cBadge.cls, text: cBadge.label })
            ),
            noteTxt ? el("span", { class: "mono ltr-val", style: "font-size:12px;color:var(--text-3);", text: noteTxt }) : null
          ));
        }
        pathsList.appendChild(stack);
      }
    }
  }

  function renderMappings() {
    const list = (state.mappings && state.mappings.mappings) || [];
    const tbody = $("mappings-tbody");
    const mob = $("mappings-mobile");
    if (!tbody || !mob) return;
    clearEl(tbody);
    clearEl(mob);

    if (list.length === 0) {
      function makeEmpty() {
        const box = el("div", { class: "empty-state-box" },
          el("div", { svg: "portLg" }),
          el("div", { class: "empty-state-title", text: t("empty_mappings", "قانون پورتی ثبت نشده است") })
        );
        const addBtn = el("button", { type: "button", class: "btn btn-sm btn-primary ctrl-need", text: t("add_port_btn", "+ افزودن پورت") });
        addBtn.disabled = !state.controlsEnabled;
        addBtn.addEventListener("click", function () {
          if ($("btn-add-map")) $("btn-add-map").click();
        });
        box.appendChild(addBtn);
        return box;
      }
      tbody.appendChild(el("tr", null, el("td", { colspan: "5" }, makeEmpty())));
      mob.appendChild(makeEmpty());
      return;
    }

    for (const m of list) {
      const r = m.rule || {};
      const rid = r.id || "";
      const proxyV2 = r.proxy_protocol && r.proxy_protocol !== "none";
      const totalBytes = Number(m.bytes_sent || 0) + Number(m.bytes_received || 0);

      const qBytes = Number(r.quota_bytes || 0);
      const rMbps = Number(r.rate_limit_mbps || 0);
      const qHit = Boolean(m.quota_exceeded);

      const makeLimitsBtn = function () {
        const b = el("button", {
          type: "button",
          class: "btn btn-sm ctrl-need",
          text: state.lang === "en" ? "Limits" : "سهمیه"
        });
        b.disabled = !state.controlsEnabled;
        b.addEventListener("click", function () { openMappingLimitsModal(m, b); });
        return b;
      };

      const makeDel = function () {
        const btn = el("button", { type: "button", class: "btn btn-sm btn-danger ctrl-need", text: t("delete_btn", "حذف") });
        btn.disabled = !state.controlsEnabled;
        btn.addEventListener("click", function () {
          openConfirmModal({
            title: t("delete_btn", "حذف") + " " + rid,
            message: (r.listen_addr || "-") + " -> " + (r.target_addr || "-"),
            confirmLabel: t("delete_btn", "حذف"),
            trigger: btn,
            onConfirm: function () {
              runAction(btn, async function () {
                await apiPost("/api/v1/mappings/remove", { id: rid });
                toast(rid + " removed", "warn");
              });
            }
          });
        });
        return btn;
      };

      const capNotes = [];
      if (qBytes > 0) capNotes.push((state.lang === "en" ? "Cap " : "سقف ") + fmtBytes(qBytes));
      if (rMbps > 0) capNotes.push(rMbps.toFixed(1) + " Mbps");

      tbody.appendChild(el("tr", null,
        el("td", null,
          el("div", { class: "mono ltr-val", style: "font-weight:600;", text: (r.listen_addr || "-") + " → " + (r.target_addr || "-") }),
          el("div", { class: "mono ltr-val", style: "font-size:11.5px;color:var(--text-3);", text: rid })
        ),
        el("td", null, el("span", { class: "badge badge-muted mono ltr-val", text: String(r.protocol || "tcp").toUpperCase() })),
        el("td", null, proxyV2 ? el("span", { class: "badge badge-info", text: "v2" }) : el("span", { style: "color:var(--text-3);", text: "—" })),
        el("td", null,
          el("div", { class: "head-actions" },
            unitTextEl(fmtBytes(totalBytes)),
            el("span", { class: "mono ltr-val", style: "font-size:11.5px;color:var(--text-3);", text: "(" + (m.active_streams || 0) + "/" + (m.total_streams || 0) + ")" }),
            qHit ? el("span", { class: "badge badge-bad", text: state.lang === "en" ? "Quota" : "سقف تکمیل" }) : null
          ),
          capNotes.length ? el("div", { class: "lt-row-note mono ltr-val", text: capNotes.join(" · ") }) : null
        ),
        el("td", null, el("div", { class: "head-actions" }, makeLimitsBtn(), makeDel()))
      ));

      mob.appendChild(el("div", { class: "mobile-card" },
        el("div", { class: "mobile-card-head" },
          el("strong", { class: "mono ltr-val", text: (r.listen_addr || "-") + " -> " + (r.target_addr || "-") }),
          el("span", { class: "badge badge-muted mono ltr-val", text: String(r.protocol || "tcp").toUpperCase() })
        ),
        capNotes.length ? el("div", { class: "lt-row-note mono ltr-val", text: capNotes.join(" · ") }) : null,
        el("div", { class: "mobile-card-foot" },
          el("div", { class: "head-actions" },
            proxyV2 ? el("span", { class: "badge badge-info", text: "PROXY v2" }) : null,
            qHit ? el("span", { class: "badge badge-bad", text: "Quota" }) : null,
            unitTextEl(fmtBytes(totalBytes))
          ),
          el("div", { class: "head-actions" }, makeLimitsBtn(), makeDel())
        )
      ));
    }
  }

  /* =========================================================
     TAB 4: MANAGE (SECURITY / BOT / BACKUP / DOCTOR)
  ========================================================= */
  function renderManage() {
    renderBackupTab();
    renderDoctorAndLogs();
  }

  function renderBackupTab() {
    const peersList = (state.peers && state.peers.peers) || [];
    const peersBody = $("peers-body");
    const peersMob = $("peers-mobile");
    if (peersBody && peersMob) {
      clearEl(peersBody);
      clearEl(peersMob);
      if (peersList.length === 0) {
        peersBody.appendChild(el("tr", null, el("td", { colspan: "5", class: "empty-inline", text: t("empty_peers", "همتایی جفت نشده است") })));
        peersMob.appendChild(el("div", { class: "empty-inline", text: t("empty_peers", "همتایی جفت نشده است") }));
      } else {
        for (const p of peersList) {
          const nodeID = p.node_id || "";
          const fp = p.fingerprint || "-";
          const fpCell = el("td", null);
          if (fp !== "-") {
            const fpWrap = el("span", { class: "secret-inline" });
            renderMaskedSecret(fpWrap, shortFingerprint(fp), fp, fp);
            fpCell.appendChild(fpWrap);
          } else {
            fpCell.textContent = "—";
          }

          const makeRevoke = function () {
            const b = el("button", { type: "button", class: "btn btn-sm btn-danger ctrl-need", text: t("delete_btn", "حذف") });
            b.disabled = !state.controlsEnabled;
            b.addEventListener("click", function () { openRevokeConfirm(nodeID, b); });
            return b;
          };

          peersBody.appendChild(el("tr", null,
            el("td", { class: "mono ltr-val", text: nodeID.slice(0, 14) + (nodeID.length > 14 ? "…" : "") }),
            el("td", { text: roleLabel(p.role) }),
            el("td", { class: "mono ltr-val", text: p.last_address || "—" }),
            fpCell,
            el("td", null, makeRevoke())
          ));

          peersMob.appendChild(el("div", { class: "mobile-card" },
            el("div", { class: "mobile-card-head" },
              el("strong", { class: "mono ltr-val", text: nodeID.slice(0, 14) }),
              el("span", { class: "badge badge-ok", text: roleLabel(p.role) })
            ),
            el("div", { class: "mobile-card-foot" },
              el("span", { class: "mono ltr-val", text: p.last_address || shortFingerprint(fp) }),
              makeRevoke()
            )
          ));
        }
      }
    }

    const up = (state.systemIntegrations && state.systemIntegrations.updater) || {};
    const rbBadge = $("updater-rollback-badge");
    if (rbBadge) {
      rbBadge.textContent = up.has_rollback_backup
        ? (state.lang === "en" ? "Rollback Ready" : "بکاپ بازگشت موجود")
        : (up.has_state ? (up.version || "tracked") : (state.lang === "en" ? "CLI Backup" : "بکاپ CLI"));
      rbBadge.className = "badge " + (up.has_rollback_backup ? "badge-ok" : "badge-muted");
    }

    const statusRows = $("backup-status-rows");
    if (statusRows) {
      clearEl(statusRows);
      const mkRow = function (k, v) {
        return el("div", { class: "ledger-row" },
          el("span", { class: "meta-k", text: k }),
          el("span", { class: "mono ltr-val", text: v || "—" })
        );
      };
      statusRows.append(
        mkRow(state.lang === "en" ? "Updater Version" : "نسخه ثبت‌شده", up.version || (state.status && state.status.version) || "—"),
        mkRow(state.lang === "en" ? "Last Operation" : "آخرین عملیات", up.last_operation || "—"),
        mkRow(state.lang === "en" ? "Active SHA-256" : "SHA-256 فعال", up.active_sha256 ? shortFingerprint(up.active_sha256) : "—")
      );
    }

    const cliList = $("backup-cli-list");
    if (cliList) {
      clearEl(cliList);
      const cmds = [
        "sudo raah-daro backup create --dir /var/lib/raah-daro --out ./node-backup.rdbak",
        "sudo raah-daro backup inspect --in ./node-backup.rdbak",
        "sudo raah-daro backup restore --dir /var/lib/raah-daro --in ./node-backup.rdbak --dry-run"
      ];
      for (const cmd of cmds) {
        const cpBtn = el("button", { type: "button", class: "mini-link-btn", text: t("copy_btn", "کپی") });
        cpBtn.addEventListener("click", function () { copyToClipboard(cmd, cpBtn, t("copied_btn", "کپی شد")); });
        cliList.appendChild(el("div", { class: "cli-row" },
          el("code", { class: "cli-code", text: cmd }),
          cpBtn
        ));
      }
    }
  }

  function renderDoctorAndLogs() {
    const docBox = $("doctor-list");
    if (docBox) {
      clearEl(docBox);
      const checks = (state.doctor && state.doctor.checks) || [];
      if (checks.length === 0) {
        docBox.appendChild(el("div", { class: "empty-inline", text: "—" }));
      } else {
        for (const c of checks) {
          const bInfo = stateBadgeInfo(c.status);
          docBox.appendChild(el("div", { class: "ledger-row" },
            el("div", null,
              el("div", { style: "font-weight:600;", text: c.name }),
              el("div", { style: "font-size:12px;color:var(--text-3);", text: c.summary }),
              el("div", {class:"doctor-remedy",text:(state.lang==="fa" && c.suggestion_fa) || c.suggestion || ""})
            ),
            el("span", { class: "badge " + bInfo.cls, text: bInfo.label })
          ));
        }
      }
    }

    const evBox = $("events-stream");
    if (evBox) {
      clearEl(evBox);
      if ($("events-seq")) $("events-seq").textContent = "seq: " + ((state.events && state.events.latest_seq) || 0);
      const events = ((state.events && state.events.events) || []).slice().reverse();
      if (events.length === 0) {
        evBox.appendChild(el("div", { style: "color:var(--text-3);", text: "—" }));
      } else {
        for (const ev of events) {
          evBox.appendChild(el("div", {
            class: "log-line",
            style: ev.severity === "critical" ? "color:var(--bad-text);" : ev.severity === "warn" ? "color:var(--warn-text);" : "color:var(--text-2);",
            text: "[" + fmtClockShort(ev.timestamp) + "] [" + String(ev.severity || "info").toUpperCase() + "] " + ev.type + " | " + (ev.path_id || ev.to_path_id || "-") + " | " + (ev.message || "")
          }));
        }
      }
    }
    const kernBox = $("ops-kernel-list");
    const kernBadge = $("ops-kernel-badge");
    const kernAudit = (state.opsTelemetry && state.opsTelemetry.kernel_audit) || null;
    if (kernBadge) {
      if (kernAudit) {
        kernBadge.textContent = kernAudit.score_pct + "% (" + kernAudit.aligned_count + "/" + kernAudit.total_count + ")";
        kernBadge.className = "badge " + (kernAudit.score_pct >= 80 ? "badge-ok" : "badge-warn") + " mono ltr-val";
      } else {
        kernBadge.textContent = "—";
      }
    }
    if (kernBox) {
      clearEl(kernBox);
      const params = (kernAudit && kernAudit.params) || [];
      if (params.length === 0) {
        kernBox.appendChild(el("div", { class: "empty-inline", text: "—" }));
      } else {
        for (const p of params) {
          kernBox.appendChild(el("div", { class: "ops-param-row" },
            el("div", null,
              el("div", { class: "mono ltr-val", style: "font-weight:600;", text: p.key }),
              el("div", { class: "ltr-val", style: "font-size:11.5px;color:var(--text-3);", text: p.description + " (rec: " + p.recommended + ")" })
            ),
            el("div", { class: "head-actions" },
              el("span", { class: "mono ltr-val", style: "font-size:11.5px;color:var(--text-2);", text: p.current || "—" }),
              el("span", { class: "badge " + (p.aligned ? "badge-ok" : "badge-warn"), text: p.aligned ? "OK" : "Tune" })
            )
          ));
        }
      }
    }

    renderLogEntries();
  }

  function renderLogEntries() {
    const logBox = $("log-stream");
    if (!logBox) return;
    clearEl(logBox);
    const filtered = state.logs.slice().reverse().filter(function (l) {
      return state.logFilter === "all" || l.level === state.logFilter;
    });
    if (filtered.length === 0) {
      logBox.appendChild(el("div", { style: "color:var(--text-3);", text: "—" }));
      return;
    }
    for (const l of filtered) {
      const color = l.level === "ERROR" ? "var(--bad-text)" : l.level === "WARN" ? "var(--warn-text)" : "var(--text-2)";
      logBox.appendChild(el("div", {
        class: "log-line",
        style: "color:" + color + ";",
        text: "[" + fmtDateTime(l.ts) + "] [" + (l.level || "INFO") + "] [" + (l.component || "core") + "] " + (l.msg || "")
      }));
    }
  }

  /* =========================================================
     MANAGE: SETTINGS, SECURITY, DOMAIN & BOT LOADERS
  ========================================================= */
  async function loadManageData() {
    const [cfg, integ] = await Promise.all([
      apiGet("/api/v1/panel/settings"),
      apiGet("/api/v1/system/integrations").catch(function () { return null; })
    ]);
    state.panelSettings = cfg;
    state.systemIntegrations = integ;
    renderSettingsView(cfg);
    renderBackupTab();
    loadDomainStatus().catch(function () {});
    loadBotStatus().catch(function () {});
  }

  function toggleCustomTLSFields(mode) {
    if ($("set-custom-tls-box")) {
      $("set-custom-tls-box").classList.toggle("hidden", mode !== "custom");
    }
  }

  function renderSettingsView(cfg) {
    if (!cfg) return;
    if ($("set-listen-addr") && document.activeElement !== $("set-listen-addr")) {
      $("set-listen-addr").value = cfg.listen_addr || "";
    }
    if ($("set-base-path") && document.activeElement !== $("set-base-path")) {
      $("set-base-path").value = cfg.base_path || "/";
    }
    if ($("set-tls-mode")) {
      $("set-tls-mode").value = cfg.tls_mode || "auto";
      toggleCustomTLSFields(cfg.tls_mode);
    }
    if ($("set-tls-cert") && document.activeElement !== $("set-tls-cert")) {
      $("set-tls-cert").value = cfg.tls_cert_path || "";
    }
    if ($("set-tls-key") && document.activeElement !== $("set-tls-key")) {
      $("set-tls-key").value = cfg.tls_key_path || "";
    }
    if ($("set-controls-switch")) {
      $("set-controls-switch").setAttribute("aria-checked", cfg.controls_enabled ? "true" : "false");
    }
    if ($("set-tls-badge")) {
      $("set-tls-badge").textContent = cfg.tls_mode === "off" ? "HTTP" : ("HTTPS · " + cfg.tls_mode);
      $("set-tls-badge").className = cfg.tls_mode === "off" ? "badge badge-muted" : "badge badge-ok";
    }
    if ($("set-live-url")) {
      const bp = cfg.base_path || "/";
      const fullURL = window.location.origin + bp;
      const maskedURL = bp !== "/" ? (window.location.origin + "/••••••/") : fullURL;
      renderMaskedSecret($("set-live-url"), maskedURL, fullURL, fullURL);
    }
    if ($("cred-username") && document.activeElement !== $("cred-username")) {
      $("cred-username").value = cfg.username || "";
    }
    if ($("set-auth-method-badge")) {
      $("set-auth-method-badge").textContent = cfg.has_password ? "PBKDF2" : (cfg.has_token ? "Token" : "Loopback");
    }

    const totpOn = Boolean(cfg.totp_enabled);
    if ($("set-totp-badge")) {
      $("set-totp-badge").textContent = totpOn ? t("carrier_active", "فعال") : t("carrier_inactive", "خاموش");
      $("set-totp-badge").className = totpOn ? "badge badge-ok" : "badge badge-muted";
    }
    if ($("totp-off-panel")) $("totp-off-panel").classList.toggle("hidden", totpOn);
    if ($("totp-on-panel")) $("totp-on-panel").classList.toggle("hidden", !totpOn);
    if ($("set-rec-remaining")) $("set-rec-remaining").textContent = String(cfg.recovery_codes_remaining || 0);

    const pks = cfg.passkeys || [];
    if ($("set-pk-count-badge")) $("set-pk-count-badge").textContent = String(pks.length);

    const elig = cfg.passkey_eligibility || {};
    const eligBox = $("pk-eligibility-box");
    const enrollBtn = $("btn-pk-enroll");
    if (eligBox) {
      if (elig.eligible && window.PublicKeyCredential) {
        eligBox.className = "notice-box is-ok";
        eligBox.textContent = "WebAuthn OK (" + (elig.rp_id || window.location.hostname) + ")";
        if (enrollBtn) enrollBtn.disabled = false;
      } else {
        eligBox.className = "notice-box is-warn";
        eligBox.textContent = elig.reason_text || "Requires HTTPS + Domain";
        if (enrollBtn) enrollBtn.disabled = true;
      }
    }

    const pkList = $("pk-list");
    if (pkList) {
      clearEl(pkList);
      if (pks.length === 0) {
        pkList.appendChild(el("div", { class: "empty-inline", text: "—" }));
      } else {
        for (const pk of pks) {
          const delPkBtn = el("button", { type: "button", class: "btn btn-sm btn-danger", text: t("delete_btn", "حذف") });
          delPkBtn.addEventListener("click", function () {
            openConfirmModal({
              title: pk.label || "Passkey",
              message: (pk.label || "Passkey") + "?",
              confirmLabel: t("delete_btn", "حذف"),
              trigger: delPkBtn,
              onConfirm: function () {
                runAction(delPkBtn, async function () {
                  await apiPost("/api/v1/panel/passkeys/remove", { id: pk.id });
                  toast("Passkey removed", "warn");
                  await loadManageData();
                });
              }
            });
          });
          pkList.appendChild(el("div", { class: "ledger-row" },
            el("div", null,
              el("div", { style: "font-weight:600;", text: pk.label || "Passkey" }),
              el("div", { class: "mono ltr-val", style: "font-size:11.5px;color:var(--text-3);", text: (pk.rp_id || "-") + " · " + fmtDateTime(pk.created_at) })
            ),
            delPkBtn
          ));
        }
      }
    }
  }

  async function loadDomainStatus() {
    const data = await apiGet("/api/v1/panel/domain");
    if (!data) return;
    if ($("set-domain-input") && document.activeElement !== $("set-domain-input")) {
      $("set-domain-input").value = data.domain || "";
    }
    if ($("set-domain-url-preview")) {
      if (data.domain) {
        const port = window.location.port ? ":" + window.location.port : "";
        const proto = window.location.protocol;
        const base = (state.panelSettings && state.panelSettings.base_path) || "/";
        const cleanBase = base.startsWith("/") ? base : "/" + base;
        const fullUrl = proto + "//" + data.domain + port + cleanBase;
        const maskedUrl = cleanBase !== "/" ? (proto + "//" + data.domain + port + "/••••••/") : fullUrl;
        $("set-domain-url-preview").textContent = maskedUrl;
        $("set-domain-url-preview").href = fullUrl;
      } else {
        $("set-domain-url-preview").textContent = "—";
        $("set-domain-url-preview").removeAttribute("href");
      }
    }
    if ($("domain-sans-list")) {
      clearEl($("domain-sans-list"));
      (data.sans_dns || []).forEach(function (dns) {
        $("domain-sans-list").appendChild(el("span", { class: "chip chip-dns", text: dns }));
      });
      (data.sans_ip || []).forEach(function (ip) {
        $("domain-sans-list").appendChild(el("span", { class: "chip chip-ip", text: ip }));
      });
    }
    if ($("domain-dns-badge")) {
      const badge = $("domain-dns-badge");
      if (!data.domain) {
        badge.textContent = "—";
        badge.className = "badge badge-muted";
      } else if (data.dns_resolves_to_server) {
        badge.textContent = "DNS OK";
        badge.className = "badge badge-ok";
      } else {
        badge.textContent = "DNS Pending";
        badge.className = "badge badge-warn";
      }
    }
  }

  async function applyDomain() {
    const domain = $("set-domain-input") ? $("set-domain-input").value.trim() : "";
    if (!domain) {
      toast("Domain required", "warn");
      return;
    }
    const btn = $("btn-apply-domain");
    setButtonLoading(btn, "...");
    try {
      const data = await apiPost("/api/v1/panel/domain/apply", { domain: domain });
      toast(data.message || "Domain applied", "ok");
      await loadDomainStatus();
    } catch (e) {
      toast(e.message, "bad");
    } finally {
      clearButtonLoading(btn);
    }
  }

  async function loadBotStatus() {
    const data = await apiGet("/api/v1/panel/bot");
    if (!data) return;
    if ($("bot-enabled-toggle")) $("bot-enabled-toggle").checked = Boolean(data.enabled);
    if ($("bot-token-input") && data.token_masked) $("bot-token-input").placeholder = data.token_masked;
    if ($("bot-chats-input") && document.activeElement !== $("bot-chats-input") && data.allowed_chat_ids) {
      $("bot-chats-input").value = data.allowed_chat_ids.join(", ");
    }
    if ($("bot-service-badge")) {
      const st = data.service_status || "inactive";
      $("bot-service-badge").textContent = st;
      $("bot-service-badge").className = "badge " + (st === "active" ? "badge-ok" : st === "failed" ? "badge-bad" : "badge-muted");
    }
  }

  async function saveBotConfig() {
    const token = $("bot-token-input") ? $("bot-token-input").value.trim() : "";
    const rawChats = $("bot-chats-input") ? $("bot-chats-input").value.trim() : "";
    const enabled = $("bot-enabled-toggle") ? $("bot-enabled-toggle").checked : true;
    const chatIDs = rawChats.split(/[\s,]+/).map(Number).filter(function (n) { return !isNaN(n) && n !== 0; });
    const btn = $("btn-save-bot");
    setButtonLoading(btn, "...");
    try {
      const data = await apiPost("/api/v1/panel/bot", {
        enabled: enabled,
        bot_token: token,
        allowed_chat_ids: chatIDs,
        restart_service: true
      });
      toast(data.message || "Bot saved", "ok");
      if ($("bot-token-input")) $("bot-token-input").value = "";
      await loadBotStatus();
    } catch (e) {
      toast(e.message, "bad");
    } finally {
      clearButtonLoading(btn);
    }
  }

  async function testBotAlert() {
    const btn = $("btn-test-bot");
    setButtonLoading(btn, "...");
    try {
      const data = await apiPost("/api/v1/panel/bot/test", {});
      toast(data.message || "Sent", "ok");
    } catch (e) {
      toast(e.message, "bad");
    } finally {
      clearButtonLoading(btn);
    }
  }

  function restartBotService() {
    const btn = $("btn-restart-bot");
    openConfirmModal({
      title: "raah-daro-bot",
      message: "Restart raah-daro-bot service?",
      confirmLabel: "Restart",
      btnClass: "btn-primary",
      trigger: btn,
      onConfirm: async function () {
        setButtonLoading(btn, "...");
        try {
          const data = await apiPost("/api/v1/panel/bot/service", { action: "restart" });
          toast(data.message || "Restarted", "ok");
          await loadBotStatus();
        } catch (e) {
          toast(e.message, "bad");
        } finally {
          clearButtonLoading(btn);
        }
      }
    });
  }
