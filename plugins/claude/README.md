# Middle Monitor for Claude

Ask "why is production failing?" and Claude reads the answer from your own telemetry: open incidents, application errors, logs, traces and metrics collected by [Middle Monitor](https://middlemonitor.io/?utm_source=claude-plugin).

## What you get

- **`/middle-monitor:investigate`**, a skill that goes from the open incident to the failing request, then to the line of code when the service is the repository you have open. Claude also uses it on its own when you ask why something is down or slow.
- **Nine read tools**: `get_health`, `list_incidents`, `list_errors`, `get_error`, `search_logs`, `search_traces`, `list_metric_names`, `query_metrics` and `explain_error`.

Things to ask:

- Is anything broken right now?
- Why did checkout start returning 500 this morning?
- Did the last deploy make the API slower?

## Setup

You need a Middle Monitor organization that already receives data.

1. [Create an account](https://middlemonitor.io/get-started?utm_source=claude-plugin).
2. In Middle Monitor, open Settings, then API Keys, and create a key.
3. Install the plugin and enter the key when Claude asks.

This plugin talks to the hosted service. For a self-hosted instance (version 0.3.4 or later), add the same tools with your own API URL:

```
claude mcp add --transport http middle-monitor https://YOUR_HOST/api/v1/mcp --header "Authorization: Bearer YOUR_API_KEY"
```

## What it sends

- The plugin runs nothing on your computer. Claude calls one address, `https://api.middlemonitor.io/api/v1/mcp`, with your API key and the filters it chose, such as a service name or a time range.
- It reads, and never changes your monitoring configuration. The one request that is not a plain read is `explain_error`, which asks Middle Monitor to write and cache an explanation. Middle Monitor may use a language model hosted by Groq for it, and sends the error name and message, file and line, service name, timestamp, and the method and URL of the failing request. It adds what surrounds the error: recent event messages, the names of related services and checks and the hosts they target, failing trace steps, and traffic figures. Log contents, request bodies and headers are not sent. See the [privacy policy](https://middlemonitor.io/privacy).
- An organization API key can write to the Middle Monitor API. These tools do not, but the key itself is not limited, so treat it as a write credential. Claude Code keeps it in its credential store.
- What the tools return enters your conversation with Claude, including log lines and error messages.

## Support

[Documentation](https://middlemonitor.io/docs?utm_source=claude-plugin#mcp-setup), [contact](https://middlemonitor.io/contact), or [an issue on GitHub](https://github.com/middle-monitor/middle-monitor/issues).
