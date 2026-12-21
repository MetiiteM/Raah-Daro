# Editing tunnel profiles

Select a profile on the dashboard to inspect its local node, peer, state and RTT. The selector only changes the display. The throughput graph and totals cover all profiles.

The panel previews creation and editing before saving. Back restores the form, including unsaved entries. A preview validates the proposed configuration but does not test connectivity or reserve ports.

## Partial updates

Read the opaque `revision` returned by `GET /api/v1/tunnels`. Send that revision and only the changed fields to `PATCH /api/v1/tunnels/{name}`. Use `?dry_run=true` for a preview. Send the same payload without the query parameter to apply.

```json
{"revision":"<revision from list>","enabled":false}
```

Supported fields are `enabled`, `endpoint`, `preset`, `quota_gb` and `tcp_mss_clamp`. Explicit false and zero values are meaningful. Nulls and unknown fields are rejected. Omitted fields, including port mappings and per-profile limits, are preserved.

If another writer changes the configuration, the server can return HTTP 409. Refresh the tunnel list, reopen the profile, review the current values and submit a new preview. Do not retry a stale edit with a new revision automatically.

The existing PUT route remains a full-profile operation. Clients should use PATCH to change individual fields. In read-only mode, edits and previews are unavailable.
