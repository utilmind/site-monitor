# Site Monitor

A small, one-shot HTTP monitor for Linux cron or Windows Task Scheduler. Each run checks all configured URLs, appends the results to `monitor.log`, and sends Telegram alerts on failure and recovery. One executable, one JSON configuration, no external Go dependencies.

## Build and configure

Build with Go 1.22 or later:

```sh
go build -o site-monitor .
cp config.example.json config.json
chmod 600 config.json
./site-monitor -config config.json
```

Edit the configuration **before the first run**. On Windows use `go build -o site-monitor.exe .`, copy the example with `Copy-Item config.example.json config.json`, and run `.\site-monitor.exe -config config.json`. The target machine only needs the compiled binary, an HTTPS CA trust store and outbound access to the sites and Telegram. To build a Linux x86-64 binary on Windows in PowerShell:

```powershell
$env:GOOS = 'linux'
$env:GOARCH = 'amd64'
go build -o site-monitor .
```

Use `arm64` for a 64-bit ARM target. Remove the two environment variables before building for Windows in the same shell.

## Configuration

Use stable names as keys in `sites`. Each entry has a public HTTP(S) `url`, an exact final `status`, and a case-sensitive UTF-8 `text` marker in the response body. The monitor follows redirects, streams the body, and stops as soon as it finds the marker. It does not execute page JavaScript. Each site gets a 15-second timeout. Sites are checked sequentially.

In `telegram`, replace the bot token placeholder and set `recipients` to your numeric chat IDs. Start a private chat with the bot before expecting a private message. Negative group IDs are supported. Set `failure_threshold` to the number of consecutive failed checks required for a DOWN alert (example: 1). The first successful check after a confirmed outage triggers one UP alert. Healthy startup and repeated identical states are silent. `max_length` and `max_parts` limit Telegram message chunks and truncate excess text. Keep the real configuration private.

## Scheduling and files

Linux crontab, every five minutes:

```cron
*/5 * * * * /opt/site-monitor/site-monitor -config /opt/site-monitor/config.json
```

On Windows create a scheduled task that runs the full path to `site-monitor.exe` with arguments such as `-config "C:\Tools\site-monitor\config.json"`. Set the trigger to repeat every five minutes. A sleeping or offline computer cannot run scheduled checks.

The scheduler account needs write permission beside the configuration. `monitor.log` contains each check in UTC. Rotate it as needed. `state.json` keeps failure counts and pending messages per recipient. A failed delivery is retried on the next run. A crash between Telegram acceptance and saving state can duplicate a message. An OS lock prevents concurrent runs using the same directory. The empty `monitor.lock` can remain after exit. A site outage is a check result; configuration, state or delivery failures return a nonzero exit code.

To verify delivery, temporarily set one site's marker to a nonexistent phrase, run the monitor as many times as the threshold requires, restore the marker and run once more.

## Reuse the Telegram package

```go
import "github.com/utilmind/site-monitor/telegram"

// Inside a function with ctx, token and chatID:
client := telegram.Client{Bot: token, MaxLength: 4096, MaxParts: 12}
err := client.Send(ctx, "Backup completed.", chatID)
```

Pass additional int64 chat IDs as variadic arguments, or use `ids...` for a slice. `SendHTML` accepts well-formed, Telegram-supported HTML and preserves nested formatting across chunks. Escape literal markup in user input. Both methods return an error if any delivery fails and continue trying other recipients. The package has no dependency on the monitor, its files or scheduler.
