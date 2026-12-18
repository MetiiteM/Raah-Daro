# Managing paired nodes from one panel

This feature is optional. Startup without `managed-nodes.json` opens no management listener. Pairing alone does not grant remote control. Use matching versions on both nodes. The regular web panel still requires authenticated controls. No service, firewall or profile is configured automatically.

## Enrollment

1. Use the existing pairing workflow. Verify both node IDs and pinned fingerprints. Keep private keys and panel credentials on their own nodes.
2. Choose one specific local management IP per node on an operator-controlled network. Use a dedicated port independent of profile listeners. Each side needs network access to the other node's management address for reciprocal management. For a single controlling panel only the controlled node needs an inbound management connection. Both sides still need configured local addresses for automated tests.
3. Place `managed-nodes.json` in each daemon's node directory, owned by the service user and mode 0600. The daemon reads it at startup. The examples use documentation-only addresses and placeholder IDs. They do not create any tunnel. To start a profiles-only daemon without active profiles, use `version: 1` and `tunnels: []` in `tunnels.yaml`.
4. Grant only the required actions. Use the existing administrative network and restrict management access to the paired nodes. Avoid exposing the management listener to the public Internet. Changes to enrollment require restarting the affected daemon during a maintenance window. Removing a peer prevents new requests.
5. After authorized activation open Tunnels, then Manage nodes. The first selection is local. Choose the remote node by its verified ID. Confirm which node is selected before saving. The editor applies one side at a time. An edit on one side never silently creates a counterpart.

### A local panel manages B

On A, use the following example. The grants in A's file control what B can do to A. Here A allows test coordination only.

```json
{
  "listen": "192.0.2.10:18443",
  "test_port": 22100,
  "nodes": {
    "REPLACE_WITH_B_ID": {
      "address": "192.0.2.20:18443",
      "read": false,
      "write": false,
      "test": true,
      "test_port": 22200
    }
  }
}
```

On B, A is allowed to inspect profiles paired to A and edit those matching the listed addresses. This example grants one reverse listener, one optional mapping and one target. Adjust the exact values deliberately. Omit mapping grants if unused.

```json
{
  "listen": "192.0.2.20:18443",
  "test_port": 22200,
  "nodes": {
    "REPLACE_WITH_A_ID": {
      "address": "192.0.2.10:18443",
      "read": true,
      "write": true,
      "test": true,
      "test_port": 22100,
      "endpoints": ["tcp-tls://192.0.2.20:18051"],
      "listens": ["127.0.0.1:18081"],
      "targets": ["127.0.0.1:18082"]
    }
  }
}
```

Remote writes require both read and write grants. The service checks the requesting node against the old and new profile, matching endpoint, listen and target strings exactly. Listens and targets are separate lists. Every combination of allowed values can be selected. Port grants cover the transport options in the editor, including UDP when selected. The requesting node may only manage its own side of a pairing on the remote node. Local panel operators retain control of local profiles. No permission permits shell commands, changing grants, or managing a third node through a relay.

## Profile editor

Create the listening side first, then the dialing side. Use complementary directions and the correct paired node. New profiles start disabled in the form. The node, name, endpoint, direction, enable state, TCP/UDP setting, limits, buffer profile, fine tune and mappings are stored in the selected node's profile file. For details see [TUNNELS.md](TUNNELS.md).

The editor checks a revision hash, validates the complete resulting document and preflights local listeners. Saving rewrites YAML formatting and comments. The previous file is retained as `tunnels.yaml.bak` or the explicit path plus `.bak`. To restore, inspect the backup, then atomically replace the intended profile file with a copy. One previous revision is retained. Reload usually takes up to five seconds. An active profile edit can interrupt that profile. Saving confirms persistence. Check subsequent live state to verify connectivity. Edits and outcomes are recorded in the daemon logger.

## Automatic test and history

Both nodes must explicitly allow tests. The top-level test port is local. The peer test port is the other node's base port. Keep these unused by permanent services. The two-way test uses temporary TCP ports at offsets 0, 1, 6 and 7 and UDP at offset 9 on the configured addresses. The panel sends no arbitrary test target. The controller tests the selected peer first, then requests a reverse run toward its own configured address. Direct and reverse refer to the initiator. Upload and download are relative to the tester in each run.

The quick sweep covers TCP/TLS, WSS, HTTP/2, Split-HTTP and QUIC. Each successful protocol transfers 512 KiB each way per initiator, about 10 MiB of payload for a full two-way sweep plus overhead. The temporary receivers close after each leg. The first receiver also expires after 60 seconds if coordination is lost. Recommendations are advisory.

Select the peer and use 24h history to read local stored results even after daemon restart. The daemon writes `link-history.json` atomically with owner-only file permissions. Each paired node retains up to 48 protocol observations per peer within a rolling 24-hour window. A malformed history file is left untouched and an error is logged. Archive the damaged file for diagnosis before restoring a validated copy. Test tokens and private keys are not stored in the history.

