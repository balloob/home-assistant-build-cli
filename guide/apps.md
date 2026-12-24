# App management

Apps are containerized applications managed by Supervisor. They were previously called add-ons. Use an administrator account on a Home Assistant installation with Supervisor.

## Discover

```bash
hab app list --json
hab app list --available --search mqtt --json
hab app get core_mosquitto --available --json
```

Use exact slugs from the list. `--available` reads the app store, including apps that are not installed. Lists also support `--brief`, `--count`, and `--limit`.

## Install and configure

```bash
hab app install core_mosquitto --plan
hab app install core_mosquitto
hab app get core_mosquitto --json
hab app configure core_mosquitto --data '{"boot":"auto","watchdog":true}' --plan
hab app configure core_mosquitto --data '{"boot":"auto","watchdog":true}'
hab app start core_mosquitto
hab app get core_mosquitto --json
```

`app get` includes the current options and their schema. Treat its output as sensitive: options can contain credentials.

Configuration accepts JSON or YAML through `--data`, `--file`, or stdin. Supported fields are `options`, `boot`, `auto_update`, `watchdog`, `ingress_panel`, `network`, `audio_input`, and `audio_output`. Omitted fields stay unchanged. Supply the complete `options` or `network` object when changing it. A null value resets options, network, or audio settings to their defaults.

Supervisor validates app-specific options. Changes do not automatically restart the app. Use `hab app restart <slug> --force` when needed.

## Operate and remove

```bash
hab backup create
hab app update core_mosquitto --plan
hab app update core_mosquitto --timeout 20m
hab app restart core_mosquitto --force
hab app stop core_mosquitto --force
hab app uninstall core_mosquitto --plan
hab app uninstall core_mosquitto --force
hab app list --json
```

Stop, restart, and uninstall require confirmation. `--force` skips it. Uninstall preserves the app configuration directory by default. Add `--remove-config` to delete that directory too.

All mutations support `--plan` and its alias `--dry-run`. Plans perform local checks without connecting to Home Assistant. They do not check the app state or validate its options against the server schema. Configuration values are hidden in plans.

Mutations wait up to ten minutes by default. Use `--timeout` to change the limit. A timeout or interrupted connection does not cancel an operation on Supervisor. Check the app state before retrying. Create a backup before updates or removal.

## Query an app's API

Many apps expose their API only through Home Assistant ingress. `app request` reaches it the way the app's web UI does:

```bash
hab app request ccab4aaf_frigate /api/stats --json
hab app request a0d7b954_adguard /control/status --json
hab app request a0d7b954_adguard /control/protection --method POST --data '{"enabled":false}' --plan
hab app request 5c53de3b_esphome /ws --websocket --send '{"command":"ping","message_id":"1"}' --count 2 --json
```

The path is relative to the app and may carry a query string. HTTP returns the status, headers, and body, with JSON bodies parsed. A status of 400 or more fails the command, and the error details hold the full response. Redirects are not followed. `--timeout` (default 30s) limits the wait for the HTTP answer, WebSocket handshake, or WebSocket writes. `--websocket` sends each `--send` (text) and `--send-binary` (hex, such as `0d0a`) message in the order given, then collects what the app sends until `--count` messages arrive, a message matches the `--until` regular expression, `--listen` (default 5s) elapses, or the app closes the connection. HTTP output omits bodies over 10 MiB. WebSocket output retains up to 10 MiB of payload across at most 4096 messages. If another message exceeds either limit, the result contains the previous messages and reports `stopped_by: too_large`.

The app must be installed, running, and have ingress. The ingress session is never printed and the Home Assistant token is not sent to the app. Credential headers such as `Authorization` and `Set-Cookie` are hidden in output and plans, and so are credential query parameters such as `apikey` in plans. GET, HEAD, OPTIONS, and listen-only WebSockets only read; other methods, `--send` and `--send-binary` may change the app, and an interrupted change reports an unknown outcome instead of a retryable error. DELETE requires confirmation; `--force` skips it. Text output shortens nested JSON, so use `--json` to read a body in full.

### Binary messages and terminals

Binary messages are replaced with their size unless `--binary-as-text` decodes them as UTF-8, with `\uFFFD` in place of invalid bytes. An app may cut a message in the middle of a character. Objects and arrays in them are parsed as JSON; anything else stays text.

The terminal of the Advanced SSH app is [ttyd](https://github.com/tsl0922/ttyd). It takes the `tty` subprotocol, one JSON message with the window size, then input prefixed with `0`. Its output messages start with `0` too:

```bash
m=$RANDOM
hab app request a0d7b954_ssh /ws --websocket -H 'Sec-WebSocket-Protocol: tty' \
  --send '{"AuthToken":"","columns":160,"rows":40}' --send "0echo done-$m-\$((40+2))"$'\r' \
  --binary-as-text --until "done-$m-42" --json
```

A terminal redraws old output on connect and echoes what you type, so `--until` needs a marker that is new on every run and is not in the typed command. With a fixed one, the second run stops at the first run's output while its own command is still running. The example puts `$RANDOM` in the marker and lets the app's shell compute the `42`.

Keep `--json`. At a terminal, the default text output shows only the first 10 messages, which hides the `--until` match at the end, and prints terminal control bytes raw.

`--until` matches the raw bytes of each message on its own and misses text split across two messages; `--listen` still ends the wait. `$RANDOM` and the `$'...'` quoting that sends the Enter key (`\r`) are bash syntax. The command runs in the app's real shell, which may be a session someone else is using.

Use `hab guide management` for integration and repair flows, Assist, statistics, app administration, host and network settings, mounts, credentials, archive transfers, core settings, and media.
