package services

import (
	"fmt"
	"html"
	"log/slog"
	"math"
	"time"
)

// SendTrialEmail tells an org admin that the Pro trial ends soon, or has ended.
func SendTrialEmail(toEmail, name, orgName string, endsAt time.Time, ended bool) error {
	appURL := frontendBaseURL()
	if appURL == "" {
		appURL = "https://middlemonitor.io"
	}
	org := html.EscapeString(orgName)
	limits := fmt.Sprintf("%d host, %d monitored service, %d SDK service and %d-day data retention",
		FreeMaxHosts, FreeMaxMonitoredServices, FreeMaxErrorServices, FreeRetentionDays)

	badge, title, subject, lead := "PRO TRIAL", "", "", ""
	if ended {
		title = "Your Pro trial has ended"
		subject = "Your Middle Monitor Pro trial has ended"
		lead = fmt.Sprintf(`<strong>%s</strong> is now on the Free plan: %s. Data older than %d days is deleted at the next nightly cleanup.`,
			org, limits, FreeRetentionDays)
	} else {
		days := int(math.Ceil(time.Until(endsAt).Hours() / 24))
		if days < 1 {
			days = 1
		}
		title = fmt.Sprintf("Your Pro trial ends in %d day%s", days, plural(days))
		subject = fmt.Sprintf("Your Middle Monitor Pro trial ends in %d day%s", days, plural(days))
		lead = fmt.Sprintf(`The Pro trial of <strong>%s</strong> ends on %s. The organization then moves to the Free plan: %s.`,
			org, endsAt.UTC().Format("Monday 2 January"), limits)
	}

	htmlBody := fmt.Sprintf(`<!DOCTYPE html>
<html lang="en">
<head><meta charset="UTF-8"><meta name="viewport" content="width=device-width,initial-scale=1"></head>
<body style="margin:0;padding:0;background:#f0f2f5;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;">
<table width="100%%" cellpadding="0" cellspacing="0" style="padding:40px 16px;">
<tr><td align="center">
<table width="560" cellpadding="0" cellspacing="0" style="background:#ffffff;border-radius:12px;overflow:hidden;box-shadow:0 1px 4px rgba(0,0,0,0.12);max-width:560px;width:100%%;">
  <tr><td style="background:%s;padding:28px 32px;">
    <span style="display:inline-block;background:rgba(255,255,255,0.2);color:#ffffff;font-size:11px;font-weight:700;padding:3px 10px;border-radius:4px;letter-spacing:0.8px;">%s</span>
    <div style="padding-top:10px;color:#ffffff;font-size:22px;font-weight:700;line-height:1.3;">%s</div>
  </td></tr>
  <tr><td style="padding:32px 32px 0;">
    <p style="margin:0;font-size:16px;color:#111827;font-weight:600;">Hi %s,</p>
    <p style="margin:12px 0 0;font-size:14px;color:#374151;line-height:1.7;">%s</p>
    <p style="margin:12px 0 0;font-size:14px;color:#374151;line-height:1.7;">
      Alerting and notification channels, root cause analysis and profiling are part of Pro,
      with up to %d hosts, %d monitored services and %d-day retention, for 49 EUR per month.
    </p>
  </td></tr>
  <tr><td style="padding:24px 32px 8px;">
    <a href="%s/pricing" style="display:inline-block;background:%s;color:#ffffff;text-decoration:none;font-size:14px;font-weight:600;padding:12px 28px;border-radius:8px;">Upgrade to Pro &#8594;</a>
  </td></tr>
  <tr><td style="padding:8px 32px 32px;">
    <p style="margin:0;font-size:13px;color:#6b7280;line-height:1.6;">A question before deciding? Reply to this email.</p>
  </td></tr>
  <tr><td style="padding:16px 32px 20px;border-top:1px solid #f0f2f5;font-size:12px;color:#9ca3af;">
    Middle Monitor &mdash; middlemonitor.io
  </td></tr>
</table>
</td></tr>
</table>
</body>
</html>`,
		brandPrimary, badge, title, html.EscapeString(name), lead,
		ProMaxHosts, ProMaxMonitoredServices, ProRetentionDays, appURL, brandPrimary)

	if err := sendSMTP([]string{toEmail}, subject, htmlBody); err != nil {
		slog.Error("trial email failed", "to", toEmail, "ended", ended, "error", err)
		return err
	}
	return nil
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}
