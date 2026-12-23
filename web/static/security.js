// Loaded only on sign-in and when opening Access & Security.
export function security({api, fa, h, t, field, action, showApp}, box, auth) {
  const post = (path, body={}) => api("/api/v1/"+path,{method:"POST",body});
  const supported = window.isSecureContext && window.PublicKeyCredential &&
    PublicKeyCredential.parseRequestOptionsFromJSON && PublicKeyCredential.parseCreationOptionsFromJSON &&
    PublicKeyCredential.prototype.toJSON;
  const pk = fa("کلید عبور","Passkey");
  const code = fa("کد شش‌رقمی","Six-digit code");
  const recovery = fa("کد بازیابی","Recovery code");
  const warning = fa("این مرورگر یا نشانی از کلید عبور پشتیبانی نمی‌کند.","Passkeys unavailable in this browser or origin.");
  const feedback = h("div",{role:"status",dir:"auto","aria-atomic":"true"});
  const note = text => h("div",{class:"muted",dir:"auto",text});
  const group = (...children) => h("div",{class:"form-stack"},children);
  const buttons = (...children) => h("div",{class:"btn-row"},children);
  const input = (type="password",autocomplete="off",value="") =>
    h("input",{class:"input ltr-val",required:true,autocomplete,type,value});
  const otp = () => h("input",{class:"input ltr-val",type:"text",required:true,
    autocomplete:"one-time-code",inputmode:"numeric",pattern:"[0-9]{6}",maxlength:6});
  const run = async (button,fn) => {
    if(button.disabled) return;
    feedback.className="muted";
    feedback.textContent="…";
    button.disabled=true;
    try {
      await fn();
      feedback.textContent="";
    } catch(e) {
      feedback.className="form-err";
      feedback.textContent=e.name==="NotAllowedError"?fa("عملیات لغو شد یا مهلت پایان یافت.","Cancelled or timed out."):e.message;
    } finally { button.disabled=false; }
  };
  function button(text,fn,color="ghost") {
    return action(text,e=>run(e.currentTarget,fn),color,false);
  }
  async function passkey(register,label) {
    const path=register?"panel/passkeys/register/":"auth/passkey/login/";
    const options=await post(path+"options",register?{label}:{});
    const publicKey=register?PublicKeyCredential.parseCreationOptionsFromJSON(options):
      PublicKeyCredential.parseRequestOptionsFromJSON(options);
    const credential=await navigator.credentials[register?"create":"get"]({publicKey});
    if(register&&!box.isConnected) return;
    const data=credential.toJSON();
    if(register) data.label=label;
    return post(path+"finish",data);
  }
  if(auth) {
    const login=document.getElementById("login-form");
    const factor=document.getElementById("login-totp");
    const user=document.getElementById("login-user");
    const password=document.getElementById("login-pass");
    const extra=group(feedback);
    extra.style.marginTop="12px";
    document.getElementById("login-options")?.remove();
    extra.id="login-options";
    login.after(extra);
    user.parentNode.hidden=!auth.password_enabled;
    password.parentNode.hidden=!(auth.password_enabled||auth.token_enabled);
    factor.parentNode.hidden=!auth.totp_enabled;
    factor.name="totp_code";
    factor.maxLength=6;
    factor.autocomplete="one-time-code";
    factor.required=!!auth.totp_enabled;
    if(auth.totp_enabled) {
      const toggle=action(recovery,()=>{
        const recover=factor.name!=="recovery_code";
        factor.value="";
        factor.name=recover?"recovery_code":"totp_code";
        factor.type=recover?"password":"text";
        factor.inputMode=recover?"text":"numeric";
        factor.maxLength=recover?9:6;
        factor.placeholder=recover?"XXXX-XXXX":"000000";
        factor.previousElementSibling.textContent=recover?recovery:code;
        toggle.textContent=recover?code:recovery;
        factor.focus();
      },"ghost",false);
      factor.previousElementSibling.textContent=code;
      extra.prepend(toggle);
    }
    if(auth.token_enabled) {
      const token=fa("توکن","Token");
      const mode=on=>{
        password.name=on?"token":"password";
        password.value="";
        password.previousElementSibling.textContent=on?token:t("password");
        user.parentNode.hidden=on;
      };
      mode(!auth.password_enabled);
      if(auth.password_enabled) {
        const toggle=action(token,()=>{
          mode(password.name!=="token");
          toggle.textContent=password.name==="token"?t("password"):token;
        },"ghost",false);
        extra.prepend(toggle);
      }
    }
    if(auth.passkey_enabled) {
      extra.prepend(supported&&auth.passkey_eligible?button(pk,async()=>{
        const result=await passkey(false);
        if(result.authenticated) showApp();
      },"amber"):note(auth.passkey_reason||warning));
      if(!auth.password_enabled&&!auth.token_enabled) login.hidden=true;
    }
    return;
  }

  const section=(title,...children)=>h("section",{class:"card form-stack",style:"align-content:start"},h("strong",{text:title}),children);
  const panel=(path,body)=>post("panel/"+path,body);
  const submit=(label,fn,color="amber")=>{
    const save=h("button",{type:"submit",class:"btn btn-"+color,text:label});
    return (...items)=>h("form",{class:"form-stack",onSubmit:e=>{
      e.preventDefault();
      if(!save.disabled) run(save,fn);
    }},items,save);
  };
  let generation=0;
  function display(...nodes) {
    generation++;
    feedback.className="muted";
    feedback.textContent="";
    box.replaceChildren(feedback,...nodes);
  }
  const back=()=>button(t("cancel"),refresh);
  function showCodes(result) {
    const codes=result.recovery_codes;
    if(!codes?.length) throw Error(fa("کد بازیابی دریافت نشد.","No recovery codes returned"));
    display(section(recovery,
      note(fa("هر کد یک بار قابل استفاده است. اکنون آن‌ها را در جایی امن ذخیره کنید. این فهرست دوباره نمایش داده نمی‌شود.",
        "Save these single-use codes securely now. They will not be displayed again.")),
      h("pre",{class:"code-box ltr-val",text:codes.join("\n")}),
      button(fa("کدها را ذخیره کردم","I saved the codes"),refresh,"amber")));
  }
  async function enroll() {
    const id=generation;
    const data=await panel("totp/setup");
    if(id!==generation||!box.isConnected) return;
    const value=otp();
    display(section("TOTP",
      note(fa("کد را با برنامهٔ رمزساز اسکن کنید یا کلید را دستی وارد کنید.","Scan with your authenticator or enter the key manually.")),
      h("img",{class:"qr-img",style:"width:100%",src:data.qr_svg_data_uri,alt:fa("کد راه‌اندازی برنامهٔ رمزساز","Authenticator setup QR code")}),
      h("code",{class:"code-box ltr-val",text:data.secret}),
      submit(t("enable"),async()=>showCodes(await panel("totp/enable",{secret:data.secret,code:value.value})))(field(code,value)),back()));
  }
  function confirm(title,text,fn) {
    display(section(title,note(text),buttons(button(t("apply"),fn,"danger"),back())));
  }
  function disable() {
    const value=otp();
    display(section(fa("غیرفعال‌سازی ورود دومرحله‌ای","Disable two-factor authentication"),
      submit(t("disable"),async()=>{
        await panel("totp/disable",{code:value.value});
        await refresh();
      },"danger")(field(code,value)),back()));
  }
  function credentials(s) {
    const username=input("text","username",s.username);
    const old=input("password","current-password");
    const next=input("password","new-password");
    const repeat=input("password","new-password");
    display(section(t("password"),
      note(fa("تغییر رمز، نشست‌های دیگر را باطل می‌کند.","Changing your password signs out other sessions.")),
      submit(t("save"),async()=>{
        if(next.value!==repeat.value) throw Error(fa("رمزها یکسان نیستند.","Passwords do not match."));
        await panel("credentials",{username:username.value.trim(),current_password:old.value,new_password:next.value});
        await refresh();
      })(field(t("username"),username),s.has_password&&field(fa("رمز فعلی","Current password"),old),
         field(fa("رمز جدید","New password"),next),field(fa("تکرار رمز","Repeat password"),repeat)),back()));
  }
  const title=fa("نشست‌ها","Sessions");
  async function sessions() {
    const data=await api("/api/v1/auth/sessions");
    const date=v=>new Date(v).toLocaleString(document.documentElement.lang);
    display(buttons(button(fa("بازگشت","Back"),refresh),button(t("refresh"),sessions)),
      ...data.sessions.map(s=>{
        const name=s.device+" · "+s.id.slice(0,6);
        return section(name,
          note(fa("ورود ","Signed in ")+date(s.created)),
          note(fa("آخرین درخواست ","Last request ")+date(s.last_seen)),
          note(fa("انقضا ","Expires ")+date(s.expires)),
          s.id===data.current?h("strong",{class:"pill pill-emerald",style:"justify-self:start",text:fa("همین نشست","Current")}):
          button(fa("قطع نشست","Sign out"),()=>confirm(title,name,async()=>{
            await post("auth/sessions",{id:s.id});
            await sessions();
          }),"danger"));
      }));
  }
  async function refresh() {
    const s=await api("/api/v1/panel/settings");
    if(!box.isConnected) return;
    const editable=!!s.config_file;
    const keys=s.passkeys||[];
    const elig=s.passkey_eligibility||{};
    const label=input("text");
    label.maxLength=64;
    const ready=s.has_password||s.has_token;
    const identity=section(fa("حساب مدیر","Administrator"),
      h("bdi",{text:s.username||"—"}),
      note([s.domain||s.effective_addr||s.listen_addr,s.tls_mode && "TLS "+s.tls_mode,s.base_path].filter(Boolean).join(" · ")),
      editable?button(t("password"),()=>credentials(s)):note(fa("ذخیرهٔ تنظیمات در دسترس نیست.","Settings storage is unavailable.")));
    if(ready||keys.length||s.totp_enabled) identity.append(button(title,sessions));
    const second=section(fa("ورود دومرحله‌ای","Two-factor authentication"),
      h("span",{class:"pill "+(s.totp_enabled?"pill-emerald":"pill-amber"),style:"justify-self:start",text:s.totp_enabled?fa("فعال","Enabled"):fa("غیرفعال","Disabled")}),
      s.totp_enabled&&note(recovery+" · "+s.recovery_codes_remaining),
      editable&&(s.totp_enabled?buttons(
        button(fa("کدهای جدید","New codes"),()=>confirm(recovery,fa("کدهای قبلی باطل می‌شوند.","All previous codes will be invalidated."),
          async()=>showCodes(await panel("recovery/regenerate")))),
        button(t("disable"),disable,"danger")):
        ready?button(t("enable"),enroll,"amber"):note(fa("ابتدا رمز تعیین کنید.","Set a password first."))));
    const devices=section(pk+" · "+keys.length);
    for(const key of keys) {
      const name=key.label||key.id.slice(0,10);
      devices.append(buttons(h("bdi",{text:name}),
        editable&&(keys.length>1||ready)&&button(t("del"),()=>confirm(t("del"),name,async()=>{
          await panel("passkeys/remove",{id:key.id});
          await refresh();
        }),"danger")));
    }
    if(editable && supported && elig.eligible) {
      devices.append(submit(fa("ثبت کلید","Register passkey"),async()=>{
        await passkey(true,label.value.trim());
        await refresh();
      })(field(fa("نام دستگاه","Device label"),label)));
    } else devices.append(note(elig.reason_text||warning));
    display(h("div",{class:"split-grid",style:"gap:12px 16px"},identity,second),devices);
  }
  box.textContent="…";
  refresh().catch(e=>{box.textContent=e.message;});
}
