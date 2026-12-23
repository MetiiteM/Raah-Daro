export function cards({$,h,t,fa,state,fmtUptime,fmtBytes,muted,action,badge,clear,placeholder,openShareModal,openEditModal,toggleTunnel,confirmDelete,switchView}) {
  const number=(n,unit="")=>Number.isFinite(n)?n.toFixed(1)+unit:"—";
  const stat=(title,text)=>h("div",{class:"tc-stat"},h("span",null,title),h("strong",{class:"ltr-val",text}));
  const grid = $("tunnels-grid");
  const focus=grid.contains(document.activeElement)?Array.from(grid.querySelectorAll("button")).indexOf(document.activeElement):-1;
  clear(grid);
  if (placeholder(grid)) return;
  state.tunnels.forEach((tn) => {
    const quotaPct = tn.quota_gb > 0 ? Math.min(100, (Number(tn.used_bytes || 0) / (tn.quota_gb * 1e9)) * 100) : 0;
    const fillCls = "quota-fill" + (quotaPct >= 90 ? " crit" : quotaPct >= 70 ? " warn" : "");
    const card = h("article", { class: "tunnel-card","aria-label":tn.name },
      h("div", { class: "tc-head" },
        h("div", { class: "tc-name ltr-val", text: tn.name }),
        badge(tn.state || "OFF")
      ),
      h("div", { class: "tc-badges" },
        h("span", { class: "pill pill-cyan ltr-val", text: tn.direction }),
        h("span", { class: "pill pill-amber ltr-val", text: tn.protocol || "tcp-tls" }),
        tn.mode === "l3" ? h("span", { class: "pill pill-info ltr-val", text: "L3 TUN" }) : null
      ),
      muted((tn.endpoint||"—") + (tn.peer_ip ? "  ⇄  " + tn.peer_ip : "")),
      tn.reason?h("div",{class:"tc-reason",dir:"auto",text:tn.reason}):null,
      h("div", { class: "tc-stats" },
        stat(fa("تأخیر / نوسان","RTT / Jitter"),(tn.rtt > 0 ? tn.rtt.toFixed(1) : "—") + " / " + number(tn.jitter) + " ms"),
        stat(fa("افت / ارسال مجدد","Loss / Retx"),number(tn.loss,"%")+" / "+number(tn.retransmit_pct,"%")),
        stat(fa("سرعت ↓/↑","Speed ↓/↑"),number(tn.down)+" / "+number(tn.up) + " Mbps"),
        stat(fa("مدت فعالیت","Uptime"),fmtUptime(tn.uptime_sec))
      ),
      tn.quota_gb > 0 ? h("div", null,
        h("div",{class:"muted"},quotaPct>=100?fa("سهمیه تمام شد","Limit reached"):fa("مصرف","Usage")," · ",
          h("bdi",{dir:"ltr",text:fmtBytes(tn.used_bytes)+" / "+tn.quota_gb+" GB ("+Math.floor(quotaPct)+"%)"})),
        h("div", { class: "quota-bar" }, h("div", { class: fillCls, style: "width:" + quotaPct.toFixed(1) + "%" }))
      ) : null,
      h("div", { class: "tc-actions" },
        action(t("share_qr"),()=>openShareModal(tn.name),"amber btn-sm"),
        action(t("edit"),()=>openEditModal(tn),"ghost btn-sm"),
        action(t(tn.enabled?"disable":"enable"),()=>toggleTunnel(tn),"ghost btn-sm"),
        action(fa("لاگ","Logs"),()=>switchView("monitor",true,tn.name),"ghost btn-sm",false),
        action(t("del"),()=>confirmDelete(tn.name),"danger btn-sm")
      )
    );
    card.dataset.status=String(tn.state||"off").toLowerCase();
    card.dataset.name=tn.name;
    grid.append(card);
  });
  filterCards(grid,$("find-tunnel").value);
  if(focus>=0)grid.querySelectorAll("button")[focus]?.focus({preventScroll:true});
}


export function filterCards(grid,text) {
  const term=text.trim().toLowerCase();
  let count=0;
  for(const card of grid.querySelectorAll("article")){
    card.hidden=!card.dataset.name.toLowerCase().includes(term);
    if(!card.hidden)count++;
  }
  document.getElementById("find-none").hidden=!term || count>0 || !grid.querySelector("article");
}
