package logs

import "regexp"

var (
	rePEMPrivateKey    = regexp.MustCompile(`(?is)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?(?:-----END [A-Z0-9 ]*PRIVATE KEY-----|$)`)
	reSetupURI         = regexp.MustCompile(`(?i)(?:rd-join|raahdaro)://[a-z0-9_.-]+`)
	rePairingCode      = regexp.MustCompile(`\bRD1-[A-Z2-7=]{8,}\b`)
	reTelegramURLToken = regexp.MustCompile(`(?i)\bbot\d{6,15}:[A-Za-z0-9_-]{20,}`)
	reTelegramBotToken = regexp.MustCompile(`\b\d{6,15}:[A-Za-z0-9_-]{25,}\b`)
	reBearer           = regexp.MustCompile(`(?i)\b(Bearer)\s+[A-Za-z0-9._~+/=-]{8,}`)
	reCookieHeader     = regexp.MustCompile(`(?i)\b(Cookie|Set-Cookie)\s*:\s*[^\r\n]+`)
	reTOTPHeader       = regexp.MustCompile(`(?i)\b(X-Raah-Daro-TOTP)\s*:\s*[^\r\n]+`)
	reOtpAuthURI       = regexp.MustCompile(`(?i)\botpauth://[^\s"'<>]+`)
	reJSONSecret       = regexp.MustCompile(`(?i)("(?:pairing_|bot_|panel_|xui_|totp_)?(?:secret|token|password|passwd|psk|private_key|privateKey|api_key|auth_token|botToken|panelToken|twoFactorCode|two_factor_code|totpSecret|totp_code)"\s*:\s*")([^"]*)(")`)
	reKVSecret         = regexp.MustCompile(`(?i)(\b(?:pairing_|bot_|panel_|xui_|totp_)?(?:secret|token|password|passwd|pass|psk|private_key|api_key|auth_token|cookie|3x-ui|totp|totp_code)\b\s*[:=]\s*)(?:"[^"]*"|'[^']*'|[^\s,;\]}]+)`)
)

// Redact removes private keys, pairing codes, Telegram/API tokens, cookies, TOTP secrets, and credentials before writing logs.
func Redact(input string) string {
	if input == "" {
		return ""
	}

	out := rePEMPrivateKey.ReplaceAllString(input, "[REDACTED:PRIVATE_KEY]")
	out = reSetupURI.ReplaceAllString(out, "[REDACTED:SETUP]")
	out = rePairingCode.ReplaceAllString(out, "RD1-[REDACTED:PAIRING_CODE]")
	out = reOtpAuthURI.ReplaceAllString(out, "otpauth://[REDACTED:TOTP_URI]")
	out = reTelegramURLToken.ReplaceAllString(out, "bot[REDACTED:BOT_TOKEN]")
	out = reTelegramBotToken.ReplaceAllString(out, "[REDACTED:BOT_TOKEN]")
	out = reBearer.ReplaceAllString(out, "${1} [REDACTED:TOKEN]")
	out = reCookieHeader.ReplaceAllString(out, "${1}: [REDACTED:COOKIE]")
	out = reTOTPHeader.ReplaceAllString(out, "${1}: [REDACTED:TOTP]")
	out = reJSONSecret.ReplaceAllString(out, "${1}[REDACTED:SECRET]${3}")
	out = reKVSecret.ReplaceAllString(out, "${1}[REDACTED:SECRET]")
	return out
}
