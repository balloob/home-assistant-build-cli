# Operations and Maintenance

Use this topic for system operations such as backups, health checks, diagnostics, repairs, networking, and integration maintenance.

## When to Use

- Before disruptive operations like restore, restart, or network reconfiguration.
- During incident response or maintenance windows.

## Prerequisites

- Authenticated admin session.
- Recent backup and rollback strategy.

## Discovery Sequence

1. `hab system health --json`
2. `hab backup list --json`
3. `hab repairs list --json`
4. `hab diagnostics list --json`

## Mutation Pattern

- Create/verify backup before risky changes. `hab backup create` saves the configuration only; `--full` also saves every app and folder. The backup runs in the background, so check it with `hab backup list --json` and `hab backup get <backup_id> --json`.
- Apply one operation at a time and re-check health.
- Track ignored repairs and revisit them intentionally.

## Common Commands

```bash
hab system health --json
hab backup create "Pre-maintenance"
hab repairs list --json
hab integration reload <entry_id>
hab network get --json
hab notification list --json
hab thread list --json
hab marketplace list --installed --json
```

## Restarting

`hab system restart --force --json` returns once Home Assistant is running again, waiting up to `--timeout` (default 5m), so no wait loop is needed after it. `--no-wait` returns as soon as the restart is requested. If the response is lost or the proxy returns 502, 503 or 504, `--no-wait` reports `unknown_outcome`. Home Assistant may still restart. Check `hab system health --json` and the logs, and do not restart again. A warning about recovery mode means Home Assistant came back without your configuration.

## Verification Commands

```bash
hab system health --json
hab diagnostics list --json
```

## Pitfalls

- Running restart/restore without a recent backup.
- Ignoring repairs without understanding their impact.

Use `hab guide management` for integration and repair flows, Assist, statistics, app administration, host and network settings, mounts, credentials, archive transfers, core settings, and media.
