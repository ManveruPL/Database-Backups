# Archived Implementation Plans

These documents are preserved for historical context. They capture the original design plans for completed releases and are no longer maintained.

| Document | Release | Scope |
| --- | --- | --- |
| [PLAN.md](PLAN.md) | `0.1` | Core v2 architecture, backup engine (`ssh_stream`, `ssh_sftp`, `direct`), SQLite store, credential vault, scheduler, tray UI, and CLI |
| [RETENTION_PLAN.md](RETENTION_PLAN.md) | `0.2` | Automatic backup cleanup, per-profile retention policies (`days`, `count`, `both`, `gfs`), `retention_min_keep`, migration v3, and background sweep |
| [RESTORE_PLAN.md](RESTORE_PLAN.md) | `0.3` | Two-level verification (offline inspector + live sandbox test-restore), cross-server restore, streaming SQL filters, migration v4, CLI & wizard UI |

For current, maintained documentation, see [docs/README.md](../README.md).
