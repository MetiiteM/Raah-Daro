# Raah-Daro v1.0.0-rc.2 + protocols

This source snapshot keeps the RC.2 version string. Use matching builds on both ends. No Go modules were added and vendor is unchanged. The add-on does not implement WireGuard or dnstt interoperability with other programs.

## Carrier review

- `wg-udp` wraps native QUIC streams with a WG-style packet codec. The submitted codec restarted an AEAD counter under the same key on both peers and reconnects. This revision uses XChaCha20-Poly1305 with a fresh random 16-byte extension beside the 8-byte counter. This changes the packet format. The outer wrapper is not a substitute for the pinned QUIC session. Benchmark keys are public test fixtures. Production authentication still depends on the pinned inner session. The test opens a mux stream and reads the echo before closing the parent.
- `dnstt` is emergency-only and disabled by default. The daemon uses pinned TLS. The probe uses ephemeral TLS and LT1. Stop-and-wait retries retain the same sequence and transaction, reject mismatched questions and responses, and replay the last answer to duplicate requests. Gaps are not delivered. Four unsuccessful 500 ms attempts close the stream. Session count, queue size, DNS labels, idle lifetime and close drain are bounded. This is a low-rate test of the peer listener, not a recursive DNS test.
- `split-http` sends batches of at most four 32 KiB POSTs. A batch completes before later sequence numbers can advance. The receiver serializes delivery through the pipe, rejects malformed or oversized POSTs, ignores duplicate chunks and limits future sequences to a 16-chunk window. Closing cancels pending requests. A failed batch closes the stream since some bytes could already have been accepted. No WAN speed multiplier is claimed. The existing standalone split HTTP speed probe measures its own HTTP adapter, not the daemon pipeline.

## Connection direction

`direct` remains the default for compatibility. `both` finishes the direct sweep first. It then requests one reverse benchmark at a time over the LT1 TLS control connection. A temporary listener accepts only the selected protocol and uses a new ticket. The remote benchmark runner dials the observed control peer. An override cannot redirect it to a third party. Control uses the existing ephemeral certificate and token model, not daemon certificate pinning. Only use trusted peers and networks. A blocked callback, unavailable capability or refusal produces a separate SKIPPED row with a reason. Check the error before interpreting an absent result.

```sh
raah-daro linktest serve --bind 127.0.0.1 --port 27410 --enable-dnstt
raah-daro linktest run --host 127.0.0.1 --port 27410 --token "$TOKEN" --direction both --protocols tcp-tls,wss-tls,h2-tls,split-http,quic,udp-obfs,wg-udp,dnstt
```

- `--direction direct|reverse|both` controls connection initiation. Both uploads and downloads are measured on each row. Rates are reported from the initiating operator's local perspective. DIR is distinct from the payload direction. JSON includes `direction` and `recommended_direction`. Scores are recomputed together across the matrix. History distinguishes protocol and direction.
- `--reverse-bind` defaults to the local control address. `--reverse-host` optionally asserts the IP observed by the server. `--reverse-port` defaults to an automatically selected port, or accepts 1024–65535. Direct listeners use the base through base+10, with optional DNS on base+11. Temporary listeners close after each row.
- `wg-udp` is included by default. Request `dnstt` explicitly with `--protocols` and start the receiver with `--enable-dnstt`. DNS transfer samples are 4096 bytes per direction. Raw non-spoofed `asymmetric-quic` requires Linux capability support at both ends. No spoof source is accepted by callback configuration. Test variants `asymmetric-spoof` and `ws-plain` are outside the nine registered transports and have no reverse adapter.
- The HTTP API accepts `direction`, `reverse_host`, `reverse_bind` and `reverse_port`. Receiver setup accepts `enable_dns`. Managed two-node jobs use their own enrolled two-way exchange. Seven carriers are tested normally. For the optional emergency probes use the matching `test_dnstt` and `test_asymmetric_quic` booleans in both managed node configurations. A missing capability is not evidence of a failed network path.

## Profiles and verification

All nine carrier schemes are supported by the profile parser in direct and reverse mode. A reverse endpoint is a local bind. Asymmetric profiles require an explicit unicast IPv4 address, a recorded paired IPv4 and a matching peer on direct connections. Profiles do not import global spoof options. No privilege changes are made. WG tuning accepts FEC and QUIC rate settings. DNS accepts a bounded domain suffix.

Local tests cover eight carriers in both directions using actual TCP or UDP sockets, an invalid callback host, unsupported raw capability, a duplicate/out-of-order pipeline, a mismatched DNS transaction with retry and parsing all 18 profile combinations. Linux raw packet runtime, WAN conditions and production upgrades were not tested. The evidence directory accompanying the source contains the final run results.

```sh
go test -mod=vendor -race ./internal/... ./cmd/...
make check
```

The Linux installer is unchanged. Its full integration test requires a Linux host.
