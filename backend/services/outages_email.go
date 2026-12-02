package services

import (
	"fmt"
	"log/slog"
	neturl "net/url"
	"time"
)

// SendOutageConfirmationEmail asks a new subscriber of /outages to confirm their address.
func SendOutageConfirmationEmail(toEmail, token string) error {
	appURL := frontendBaseURL()
	if appURL == "" {
		appURL = "https://middlemonitor.io"
	}
	confirmURL := fmt.Sprintf("%s/outages?confirm=%s", appURL, neturl.QueryEscape(token))
	unsubscribeURL := fmt.Sprintf("%s/outages?unsubscribe=%s", appURL, neturl.QueryEscape(token))

	htmlBody := fmt.Sprintf(`<!DOCTYPE html>
<html lang="en">
<head><meta charset="UTF-8"><meta name="viewport" content="width=device-width,initial-scale=1"></head>
<body style="margin:0;padding:0;background:#f0f2f5;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;">
<table width="100%%" cellpadding="0" cellspacing="0" style="padding:40px 16px;">
<tr><td align="center">
<table width="560" cellpadding="0" cellspacing="0" style="background:#ffffff;border-radius:12px;overflow:hidden;box-shadow:0 1px 4px rgba(0,0,0,0.12);max-width:560px;width:100%%;">

  <tr><td style="background:%s;padding:28px 32px;">
    <span style="display:inline-block;background:rgba(255,255,255,0.2);color:#ffffff;font-size:11px;font-weight:700;padding:3px 10px;border-radius:4px;letter-spacing:0.8px;">OUTAGE TRACKER</span>
    <div style="padding-top:10px;color:#ffffff;font-size:22px;font-weight:700;line-height:1.3;">Confirm your outage alerts</div>
  </td></tr>

  <tr><td style="padding:32px 32px 0;">
    <p style="margin:0;font-size:14px;color:#374151;line-height:1.7;">
      You asked to hear from the Middle Monitor outage tracker, which measures popular
      developer services every minute and compares what it sees with their official status pages.
    </p>
    <p style="margin:12px 0 0;font-size:14px;color:#374151;line-height:1.7;">
      Confirm this address and we will email you when the tracker goes public. Nothing is sent until you confirm.
    </p>
  </td></tr>

  <tr><td style="padding:24px 32px 8px;">
    <a href="%s" style="display:inline-block;background:%s;color:#ffffff;text-decoration:none;font-size:14px;font-weight:600;padding:12px 28px;border-radius:8px;">Confirm my email &#8594;</a>
  </td></tr>

  <tr><td style="padding:8px 32px 32px;">
    <p style="margin:0;font-size:12px;color:#9ca3af;line-height:1.6;">
      If the button doesn't work, copy and paste this link into your browser:<br>
      <a href="%s" style="color:%s;word-break:break-all;">%s</a>
    </p>
    <p style="margin:12px 0 0;font-size:12px;color:#9ca3af;line-height:1.6;">
      Didn't ask for this? Ignore this email, or <a href="%s" style="color:#9ca3af;">unsubscribe</a>.
    </p>
  </td></tr>

  <tr><td style="padding:16px 32px 20px;border-top:1px solid #f0f2f5;">
    <table cellpadding="0" cellspacing="0" width="100%%">
      <tr>
        <td style="font-size:12px;color:#9ca3af;">Middle Monitor &mdash; %s</td>
        <td align="right" style="font-size:12px;"><a href="https://middlemonitor.io" style="color:#9ca3af;">Open-source monitoring</a></td>
      </tr>
    </table>
  </td></tr>

</table>
</td></tr>
</table>
</body>
</html>`,
		brandPrimary, confirmURL, brandPrimary, confirmURL, brandPrimary, confirmURL, unsubscribeURL,
		time.Now().UTC().Format("2006-01-02"))

	if err := sendSMTP([]string{toEmail}, "Confirm your outage alerts — Middle Monitor", htmlBody); err != nil {
		slog.Error("failed to send outage confirmation email", "error", err)
		return err
	}
	return nil
}
