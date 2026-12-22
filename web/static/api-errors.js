const known={
  "panel controls are disabled (read-only)":"پنل فقط خواندنی است.",
  "configuration changed, refresh before saving":"تنظیمات تغییر کرده است. پیش از ذخیره صفحه را تازه کنید.",
  "tunnel not found":"تونل پیدا نشد.",
  "management unavailable":"مدیریت تونل در دسترس نیست.",
  "revision required":"ابتدا آخرین تنظیمات را دریافت کنید.",
  "invalid name":"نام معتبر نیست.",
  "configuration too large":"حجم تنظیمات بیش از حد مجاز است.",
  "link is required":"لینک راه‌اندازی را وارد کنید.",
  "panel data directory unavailable":"پوشهٔ داده‌های پنل در دسترس نیست."
};
export const translate=message=>Object.hasOwn(known,message)?known[message]:message;
