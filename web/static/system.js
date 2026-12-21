export async function system({api,h,pillClass,action,toast,renderSettings},box){
  let capRow = h("div", { class: "muted", text: "Checking CAP_NET_RAW…" });
  try {
    const cap = await api("/api/v1/system/capabilities");
    capRow = h("div", { class: "btn-row" },
      h("span", { class: pillClass(cap.enabled ? "ok" : "warn"), text: "CAP_NET_RAW: " + (cap.status || (cap.enabled ? "ENABLED" : "MISSING")) }),
      action("Enable CAP_NET_RAW (1-Click)", async () => {
        try {
          await api("/api/v1/system/capabilities", { method: "POST", body: {} });
          toast("CAP_NET_RAW enabled");
          renderSettings();
        } catch (e) { toast(e.message, "err"); }
      }, "amber btn-sm")
    );
  } catch (_) {}
  box.append(h("div", { class: "form-stack" },
    capRow,
    h("div", { class: "code-box", text: "sudo bash scripts/tune-linux-tunnel.sh" }),
    h("div", { class: "code-box", text: "sudo rd backup create --out /root/node.rdbak" }),
    h("div", { class: "code-box", text: "sudo journalctl -u raah-daro -n 50 --no-pager" })
  ));
}
