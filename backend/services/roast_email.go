package services

import (
	"fmt"
	"html"
	"log/slog"
	neturl "net/url"
	"strings"
	"time"
)

func roastAppURL() string {
	if appURL := frontendBaseURL(); appURL != "" {
		return appURL
	}
	return "https://middlemonitor.io"
}

func roastHost(rawURL string) string {
	if u, err := neturl.Parse(rawURL); err == nil && u.Hostname() != "" {
		return u.Hostname()
	}
	return rawURL
}

// roastEmailHTML lays out both roast emails; body is trusted HTML built by the callers.
func roastEmailHTML(title, body, buttonLabel, buttonURL, unsubscribeURL string) string {
	return fmt.Sprintf(`<!DOCTYPE html>
<html lang="en">
<head><meta charset="UTF-8"><meta name="viewport" content="width=device-width,initial-scale=1"></head>
<body style="margin:0;padding:0;background:#f0f2f5;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;">
<table width="100%%" cellpadding="0" cellspacing="0" style="padding:40px 16px;">
<tr><td align="center">
<table width="560" cellpadding="0" cellspacing="0" style="background:#ffffff;border-radius:12px;overflow:hidden;box-shadow:0 1px 4px rgba(0,0,0,0.12);max-width:560px;width:100%%;">

  <tr><td style="background:%s;padding:28px 32px;">
    <span style="display:inline-block;background:rgba(255,255,255,0.2);color:#ffffff;font-size:11px;font-weight:700;padding:3px 10px;border-radius:4px;letter-spacing:0.8px;">UPTIME ROAST</span>
    <div style="padding-top:10px;color:#ffffff;font-size:22px;font-weight:700;line-height:1.3;">%s</div>
  </td></tr>

  <tr><td style="padding:32px 32px 0;font-size:14px;color:#374151;line-height:1.7;">%s</td></tr>

  <tr><td style="padding:24px 32px 8px;">
    <a href="%s" style="display:inline-block;background:%s;color:#ffffff;text-decoration:none;font-size:14px;font-weight:600;padding:12px 28px;border-radius:8px;">%s &#8594;</a>
  </td></tr>

  <tr><td style="padding:8px 32px 32px;">
    <p style="margin:0;font-size:12px;color:#9ca3af;line-height:1.6;">
      If the button doesn't work, copy and paste this link into your browser:<br>
      <a href="%s" style="color:%s;word-break:break-all;">%s</a>
    </p>
    <p style="margin:12px 0 0;font-size:12px;color:#9ca3af;line-height:1.6;">
      Didn't ask for this? Ignore this email, or <a href="%s" style="color:#9ca3af;">stop all Uptime Roast emails</a>.
    </p>
  </td></tr>

  <tr><td style="padding:16px 32px 20px;border-top:1px solid #f0f2f5;">
    <table cellpadding="0" cellspacing="0" width="100%%">
      <tr>
        <td style="font-size:12px;color:#9ca3af;">Middle Monitor &mdash; %s</td>
        <td align="right" style="font-size:12px;"><a href="https://middlemonitor.io" style="color:#9ca3af;">middlemonitor.io</a></td>
      </tr>
    </table>
  </td></tr>

</table>
</td></tr>
</table>
</body>
</html>`,
		brandPrimary, html.EscapeString(title), body,
		buttonURL, brandPrimary, buttonLabel,
		buttonURL, brandPrimary, html.EscapeString(buttonURL),
		unsubscribeURL, time.Now().UTC().Format("2006-01-02"))
}

func roastUnsubscribeURL(token string) string {
	return fmt.Sprintf("%s/roast?unsubscribe=%s", roastAppURL(), neturl.QueryEscape(token))
}

// SendRoastWatchConfirmationEmail asks the visitor to confirm before the week of checks starts.
func SendRoastWatchConfirmationEmail(toEmail, token, siteURL string) error {
	host := html.EscapeString(roastHost(siteURL))
	confirmURL := fmt.Sprintf("%s/roast?confirm=%s", roastAppURL(), neturl.QueryEscape(token))
	body := fmt.Sprintf(`<p style="margin:0;">You asked Uptime Roast to watch <strong>%s</strong> for 7 days.</p>
<p style="margin:12px 0 0;">Once you confirm, we check it every 5 minutes from our servers. In a week you get a second roast,
built on what actually happened: outages, slow responses and all. Nothing starts until you confirm.</p>`, host)
	htmlBody := roastEmailHTML("Confirm your 7-day watch", body, "Start watching "+host, confirmURL, roastUnsubscribeURL(token))
	if err := sendSMTP([]string{toEmail}, "Confirm your 7-day watch of "+roastHost(siteURL)+" — Uptime Roast", htmlBody); err != nil {
		slog.Error("failed to send roast confirmation email", "error", err)
		return err
	}
	return nil
}

// SendRoastReportEmail delivers the week's figures and links to the weekly roast.
func SendRoastReportEmail(toEmail, token string, report *Roast) error {
	host := html.EscapeString(roastHost(report.URL))
	w := report.Week
	reportURL := fmt.Sprintf("%s/roast/%s", roastAppURL(), neturl.PathEscape(report.PublicID))
	var facts strings.Builder
	fmt.Fprintf(&facts, `<li>Uptime: <strong>%.2f%%</strong> over %d checks</li>`, w.UptimePct, w.Samples)
	fmt.Fprintf(&facts, `<li>Outages: <strong>%d</strong>`, w.Incidents)
	if w.Incidents > 0 {
		fmt.Fprintf(&facts, ` (longest about %d min)`, w.LongestIncidentMin)
	}
	facts.WriteString(`</li>`)
	if w.Samples > w.Failures {
		fmt.Fprintf(&facts, `<li>Response time: %d ms on average, %d ms at p95, %d ms at worst</li>`, w.AvgMs, w.P95Ms, w.MaxMs)
	}
	body := fmt.Sprintf(`<p style="margin:0;">Your week is over. Here is what <strong>%s</strong> did while we watched:</p>
<ul style="margin:12px 0 0;padding-left:20px;">%s</ul>
<p style="margin:12px 0 0;">Score: <strong>%d/100</strong>. The roast that goes with it is waiting for you.</p>
<p style="margin:12px 0 0;">The watch has stopped. To hear about the next outage while it is happening,
Middle Monitor can keep checking %s and alert you, starting with a 14-day Pro trial, no card needed.</p>`, host, facts.String(), report.Score, host)
	htmlBody := roastEmailHTML("Your week in production, roasted", body, "Read my weekly roast", reportURL, roastUnsubscribeURL(token))
	subject := fmt.Sprintf("%s scored %d/100 this week — Uptime Roast", roastHost(report.URL), report.Score)
	if err := sendSMTP([]string{toEmail}, subject, htmlBody); err != nil {
		slog.Error("failed to send roast report email", "error", err)
		return err
	}
	return nil
}
