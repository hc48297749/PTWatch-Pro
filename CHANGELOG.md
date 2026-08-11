# Changelog

## 2.1.1

- Added an official M-Team API adapter using encrypted Access Tokens and the `x-api-key` header.
- Added dedicated U2 account, UCoin, user-level and seeding parsing with portal-login detection.
- Added credential-aware site forms, automatic U2/M-Team plugin selection and API-key redaction from JSON endpoints.

## 2.1.0

- Added authenticated offline `.ptup` uploads in System Settings for in-place Docker upgrades.
- Added a persistent upgrade supervisor that atomically switches binaries and automatically rolls back failed startups.
- Added pre-upgrade backups and validation for product, version, SHA-256, OS, architecture, ELF machine and executable version.
- Added release-time Linux ARM64/AMD64 upgrade packages and ARM64 package execution checks.

## 2.0.1

- Fixed daily upload/download deltas by using the latest pre-midnight snapshot as the baseline and showing an unknown state until enough samples exist.
- Added NexusPHP seeding count and total-size collection through the authenticated seeding-list endpoint.
- Added explicit seeding-data validity flags so parse failures are not displayed as real zero values.
- Excluded snapshots belonging to deleted sites from trend responses, including the empty-site case.
- Fixed trend timezone buckets, deleted-site filtering, missing-value rendering and single-site links.
- Added database migration and regression tests for daily deltas, seeding collection and deleted-site isolation.

## 2.0.0

- Replaced JSONL history writes with migrated SQLite snapshots.
- Added retention cleanup, failure/anomaly records and monotonic counter filtering.
- Added multi-site cumulative, daily delta, seeding, bonus and ratio trends with zoom/hover markers.
- Added profile, trend and monthly PNG/WebP report templates with privacy controls and bundled Noto Sans SC.
- Added unified environment/file/default configuration, base-path hosting and UTC storage.
- Added multi-architecture Docker runtime, non-root user, health checks and graceful shutdown.
- Added Windows portable tray and native Windows service lifecycle scripts.
- Added portable ZIP backup/restore and cross-platform migration instructions.
