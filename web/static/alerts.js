// Loaded on demand from Settings.
export async function alerts({api,fa,h,field,pair,action},box) {
  const path="/api/v1/panel/bot";
  const post=(suffix,body)=>api(path+suffix,{method:"POST",body});
  const note=text=>h("div",{class:"muted",text});
  const row=(...items)=>h("div",{class:"btn-row"},items);
  const card=(...items)=>h("section",{class:"tunnel-card"},items);
  const title=text=>h("strong",{class:"tc-name",text});
  const check=checked=>h("input",{type:"checkbox",checked});
  const choice=(control,text)=>h("label",{class:"alert-choice"},control,text);
  const events=[
    ["all_paths_lost",fa("قطع همهٔ مسیرها","All paths lost")],
    ["paths_recovered",fa("بازیابی تونل","Tunnel recovered")],
    ["daemon_unreachable",fa("قطع ارتباط با دیمون","Daemon unreachable")],
    ["daemon_recovered",fa("بازیابی دیمون","Daemon recovered")],
    ["route_switch",fa("تغییر مسیر فعال","Active route changed")]
  ];
  async function draw(message="") {
    const s=await api(path);
    const enabled=check(s.enabled);
    const ids=h("input",{class:"input ltr-val",autocomplete:"off",value:(s.allowed_chat_ids||[]).join(", "),placeholder:"123456, -100123456"});
    const token=h("input",{class:"input ltr-val",type:"password",autocomplete:"new-password",
      disabled:s.environment_token,placeholder:s.environment_token?fa("از محیط اجرا","From environment"):
        s.has_token?fa("برای حفظ توکن خالی بگذارید","Leave blank to keep token"):"123456:…"});
    const delay=h("input",{class:"input ltr-val",type:"number",min:1,max:86400,value:s.cooldown_seconds,required:true});
    const picks=events.map(([key])=>check(!s.muted_events?.includes(key)));
    const feedback=h("div",{role:"status","aria-atomic":"true",class:"muted",dir:"auto",text:message});
    const form=h("div",{class:"form-stack"});
    let dirty=false,busy=false;
    const saved=s.has_config&&s.has_token&&s.allowed_chat_ids?.length;
    const button=(text,fn,style="ghost")=>action(text,async()=>{
      if(busy) return;
      busy=true;
      feedback.className="muted";
      feedback.textContent="";
      try { await fn(); }
      catch(e) { feedback.className="form-err";feedback.textContent=e.message; }
      finally { busy=false; }
    },style,false);
    const save=button(fa("ذخیره تنظیمات","Save settings"),async()=>{
      const parts=ids.value.trim().split(/[,،\s]+/);
      const chats=[...new Set(parts.map(Number))];
      if(parts.some(x=>!/^\-?\d+$/.test(x))||chats.some(n=>!Number.isSafeInteger(n)||!n))
        throw Error(fa("شناسه‌های عددی چت را با ویرگول جدا کنید.","Separate numeric chat IDs with commas."));
      if(!token.value.trim()&&!s.has_token) throw Error(fa("توکن ربات را وارد کنید.","Enter a bot token."));
      if(!delay.checkValidity()&&delay.value!==String(s.cooldown_seconds)) return delay.reportValidity();
      const body={enabled:enabled.checked,allowed_chat_ids:chats,muted_events:events.filter((_,i)=>!picks[i].checked).map(([key])=>key)};
      if(delay.value!==String(s.cooldown_seconds)) body.cooldown_seconds=Number(delay.value);
      if(token.value.trim()) body.bot_token=token.value.trim();
      if(!confirm(fa("چت‌های ثبت‌شده به فرمان‌های ربات دسترسی دارند. ذخیره شود؟","Listed chats can use bot commands. Save changes?"))) return;
      await post("",body);
      token.value="";
      await draw(fa("ذخیره شد. تغییرات با اجرای مجدد ربات اعمال می‌شوند.","Saved. Restart the bot to apply changes."));
    },"amber");
    const test=button(fa("ارسال آزمایشی","Send test"),async()=>{
      if(!confirm(fa("به همهٔ چت‌های ذخیره‌شده پیام آزمایشی ارسال شود؟","Send a test message to all saved chats?"))) return;
      feedback.textContent=fa("در حال ارسال…","Sending…");
      const r=await post("/test",{});
      feedback.className=r.delivered===r.total?"muted":"form-err";
      feedback.textContent=fa("پذیرفته‌شده توسط تلگرام","Accepted by Telegram")+" · "+r.delivered+" / "+r.total;
    });
    const service=button(s.enabled?fa("اجرای مجدد ربات","Restart bot"):fa("توقف ربات","Stop bot"),async()=>{
      if(!confirm(fa("فقط وضعیت سرویس ربات تغییر کند؟","Change only the bot service?"))) return;
      await post("/service",{action:s.enabled?"restart":"stop"});
      await draw(fa("درخواست سرویس انجام شد.","Service action completed."));
    });
    const reload=button(fa("تازه‌سازی","Refresh"),async()=>{
      if(!dirty||confirm(fa("تغییرات ذخیره‌نشده کنار گذاشته شوند؟","Discard unsaved changes?"))) await draw();
    });
    test.disabled=!saved;
    service.disabled=!s.has_config;
    form.addEventListener("input",()=>{
      dirty=test.disabled=service.disabled=true;
      feedback.className="muted";
      feedback.textContent=fa("برای تست یا تغییر وضعیت سرویس، ابتدا تغییرات را ذخیره کنید.","Save changes before testing or changing service state.");
    });
    const states={active:"فعال",inactive:"غیرفعال",activating:"در حال شروع",deactivating:"در حال توقف",failed:"خطا",unknown:"نامشخص"};
    form.append(row(title(fa("ربات تلگرام","Telegram bot")),
      h("span",{class:"pill "+(s.service_status==="active"?"pill-ok":s.service_status==="failed"?"pill-fail":"pill-warn"),
        text:fa(states[s.service_status]||s.service_status,s.service_status)}),
      note(fa("در صف","Queued")+" · "+(s.queue_count??"—")),reload),
      pair(card(choice(enabled,fa("فعال‌سازی ربات","Enable bot")),
        field(fa("توکن ربات","Bot token"),token),field(fa("شناسهٔ چت‌های مجاز","Authorized chat IDs"),ids),
        note(fa("شناسه‌ها را با ویرگول جدا کنید. هر چت به فرمان‌های ربات دسترسی دارد. فقط چت‌های مورد اعتماد را اضافه کنید.","Separate IDs with commas. Only add trusted chats. Each can use bot commands."))),
        card(title(fa("رویدادهای ارسالی","Notifications")),
          ...events.map(([,label],i)=>choice(picks[i],label)),
          field(fa("حداقل فاصلهٔ اعلان تغییر مسیر (ثانیه)","Route change cooldown (seconds)"),delay))),
      s.can_edit&&note(fa("پس از ذخیره، ربات را مجدد اجرا یا متوقف کنید. پیام‌های صف برای رویدادهای خاموش حذف می‌شوند.","After saving, restart or stop the bot. Muted events are discarded from the queue.")),
      s.can_edit?row(save,test,service):note(fa("فقط خواندنی","Read only")),feedback);
    if(!s.can_edit) form.querySelectorAll("input").forEach(el=>el.disabled=true);
    box.replaceChildren(form);
  }
  await draw();
}
