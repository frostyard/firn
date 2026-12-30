# Spec: Firn progress protocol (version 1)

This contract governs the machine-readable event stream firn emits with
`--json-progress` — the only supported interface for external consumers
(automation, tests, any GUI outside this repository), per
[ADR-0007](../adr/0007-tui-only-frontend-single-binary.md). The in-process
TUI consumes the same event model over a Go channel; this spec pins its
serialized form. It replaces fisherman's event stream and
`snosi-install`'s proto-1. See the [step engine](../design/architecture.md#the-step-engine)
and [ADR-0024](../adr/0024-release-in-use-storage-after-typed-confirmation.md)
for confirmed disk release.

## Interface

Framing: newline-delimited JSON (NDJSON) on **stdout**; one complete JSON
object per line; nothing else is written to stdout while the flag is
active (human/log output goes to stderr). Every event carries `event`
(string type tag).

| Event | Fields | Meaning |
| --- | --- | --- |
| `start` | `protocol` (int, `1`), `firn` (version string), `steps` (array of `{name, weight}`) | First event, exactly once. `steps` is the fully assembled pipeline, in order. |
| `step_start` | `index` (int, 0-based into `steps`), `name` | A step began. Strictly increasing `index`. |
| `step_progress` | `index`, `fraction` (0.0–1.0), `bytes`, `total_bytes` | Optional fine-grained progress when the fraction of the whole step is known. All fields are present: `total_bytes > 0` selects byte mode; otherwise `fraction` is authoritative, including `0.0`. Unused numeric fields are zero. |
| `step_activity` | `index`, `message`, optional `completed`, `total` | Current work when the fraction of the whole step is unknown. `message` is for display; do not parse it. When `total > 0`, it counts the requested app downloads for this step and `completed` counts attempts that have returned, including failures. Omitted numbers mean zero. Do not use these counts as a fraction of the whole step. |
| `info` | `message` | Human-readable narration; no machine meaning. |
| `warning` | `code` (string, stable), `message` | Non-fatal degradation (e.g. `no_tpm`, `flatpak_unreachable`). |
| `summary` | `items` (array of `{code, detail}`) | Once when non-empty, after cleanup warnings and immediately before either terminal event: everything the user must know (unreachable flatpaks, skipped enrollments), on success or failure. |
| `recovery_key` | `key` | Deliberate secret disclosure of a generated recovery key. The only event ever containing a secret; in `--json-progress` mode the literal key is present on stdout. |
| `done` | `ok` (bool, `true`) | Successful completion; final event. |
| `error` | `step` (string; empty for a run-level failure), `code`, `message` | Fatal failure; final event. Exit status is non-zero. |

An early version-1 draft listed an optional `done.boot_entry`, but no producer
ever emitted it and neither bundled consumer read it. It is not part of the
version-1 wire contract.

```json
{"event":"start","protocol":1,"firn":"0.1.0","steps":[{"name":"preflight","weight":2},{"name":"partition","weight":5}]}
{"event":"step_start","index":0,"name":"preflight"}
{"event":"warning","code":"no_tpm","message":"no TPM device; skipping enrollment"}
{"event":"done","ok":true}
```

## Rules

1. Exactly one `start` event, first; exactly one terminal event (`done`
   or `error`), last. A stream without a terminal event means firn died:
   consumers MUST treat it as failure. Cleanup warnings precede a non-empty
   `summary`, and that summary immediately precedes the terminal event on both
   success and failure. Firn's emitters reject any event after a terminal
   event; closing an in-process producer without one reports a truncated
   stream.
2. Consumers MUST ignore unknown event types and unknown fields;
   producers MAY add both within protocol 1. Removing or re-typing an
   existing field requires incrementing `protocol`.
3. `warning`/`summary`/`error` `code` values are stable identifiers:
   documented in this spec's companion table as they are added, never
   renamed within a protocol version.
4. No event except `recovery_key` may contain secret material; recipes,
   passphrases, password hashes, and key file contents MUST NOT appear
   in any `message` or `detail`.
5. Every line is valid standalone JSON under 64 KiB; consumers may
   process the stream with a line reader and no buffering lookahead.
6. Event order is the source of truth for progress; wall-clock pacing
   carries no meaning. `step_activity` belongs to the active step, identified
   by `index`. It is not a heartbeat or a completion signal. Consumers may
   display their own elapsed clock without using it to advance progress.

### Stable codes

| Code | Event surfaces | Meaning |
| --- | --- | --- |
| `cleanup_failed` | `warning` | A registered pipeline cleanup failed; the terminal event still follows and the run is unsuccessful. |
| `core_flatpaks_label_invalid` | `error` | Core Flatpaks were requested and the selected image's `org.frostyard.core-flatpaks` label is malformed ([core Flatpaks label](core-flatpaks-label.md)); raised in `preflight-image`, so no destructive step has run. |
| `core_flatpaks_label_unreadable` | `error` | Core Flatpaks were requested but the selected image's labels could not be read (its inspection failed although the image was otherwise resolved); raised in `preflight-image`, so no destructive step has run. Check registry access and retry. |
| `disk_release_blocked` | `error` | The confirmed plan changed or cannot be verified, release failed, or the initial partition guard found a holder. Firn has not started installing to the disk. Release actions may already have completed. The GUI's Try again rescans; the console can restart the wizard. Both require a fresh confirmation. |
| `disk_choice_changed` | `error` | The TUI or GUI could not verify the selected disk's identity at `preflight-disk`, before a write in `partition` (including its retry and signature wipes), or before the root partition type write in `retag-root`. This includes an unreadable disk sequence at retag step entry or an unreadable or changed sequence at the write boundary. The write does not run, but earlier writes remain. The message asks the user to choose the disk again; the wizard does not show a headless retry command. |
| `flatpak_unreachable` | `warning`, `summary` | A requested Flatpak could not be reached and was not installed. |
| `group_missing` | `warning`, `summary` | A requested supplementary user group was absent from the installed image. |
| `image_verification_failed` | `error` | Bootc image digest resolution or cosign verification failed in `preflight-image`; no destructive step has run. |
| `image_verification_retried` | `warning` | A cosign verification attempt in `preflight-image` failed (transient registry responses can do this) and a bounded retry follows; verification is not weakened, and the run still fails closed with `image_verification_failed` if the final attempt fails. |
| `install_in_progress` | `error` | A non-dry run (headless, TUI, or GUI) could not take an exclusive, non-blocking `flock` on `/run/firn/install.lock` because another firn process holds it, so only one firn install writes disks on this machine at a time. Raised after `start` and before the first step, with an empty `step`: no step has run and no disk was touched. Dry runs do not take the lock. The lock is held from before the first step until cleanup has unwound, because cleanup still touches the disk; the kernel drops it when the process exits, so a crashed firn leaves no stale lock, and the file is never removed. |
| `network_unreachable` | `error` | `preflight-image` could not resolve or verify the image, the diagnostic probe of its registry failed, and the machine has no routable network address (no non-loopback interface is up with a global unicast address). Takes precedence over `registry_unreachable`. No destructive step has run. |
| `no_core_set` | `warning`, `summary` | Core Flatpaks were requested but the selected image publishes no core set (no label, or an empty one); emitted in `preflight-image` and the install continues. |
| `no_tpm` | `warning` | No TPM was detected; only choices that do not require it remain valid. |
| `recipe_v1_deprecated` | `warning` | Accepted bootc version-1 recipe; message is the `deprecated-version` text in the [recipe schema](recipe-schema.md#bootc-version-1-compatibility). Emitted by install and the TUI before the first `step_start`. `firn validate` writes the deprecation to stderr instead of emitting progress and exits 0. Not emitted on and after 2026-12-30 (the end date in that spec section): validation fails instead, with the `expired-version` recipe issue. |
| `registry_unreachable` | `error` | `preflight-image` could not resolve or verify the image with a failure that positively looks like connectivity (DNS, dial, timeout), and a diagnostic probe of its registry (HTTPS `/v2/`, through the environment's proxy settings) also found no route to a server: a DNS or dial failure, a timeout, or a proxy answering 502/503/504. The message names the registry and the probe's cause, says the network or the registry may be responsible, and carries the original failure. Ambiguous failures keep their original code: TLS trust, alert and protocol failures and proxy 407/403 (a server or proxy answered), registry-level responses (`manifest unknown`, `unauthorized`, `denied`, rate limits), cosign verdicts (`no matching signatures`, ...), and anything without a connectivity marker (`step_failed`, or `image_verification_failed` for a signed recipe). `registries.conf` mirrors are not consulted. No destructive step has run. |
| `step_failed` | `error` | The pipeline failed without a more specific stable code, including cancellation between steps (empty `step`). In a headless install this includes `retag-root` if Firn cannot read the disk sequence at step entry or if the sequence cannot be verified again after unmounting and closing any LUKS mapper. The root partition type write does not run; earlier writes remain. Cancellation is not reported as a disk identity mismatch. |
| `store_cleanup_failed` | `warning` | Cleanup of the redirected bootc container-image store failed. |
| `store_umount_failed` | `warning` | Unmounting the redirected bootc container-image store failed; the run is unsuccessful and the target is not finalized. The terminal error tells the user to reboot into the live installer before retrying. |
| `stream_truncated` | consumer-synthesized `error` | The producer stream ended without `done` or `error`; consumers render this as failure, never user cancellation. |

## Recovery-key disclosure

The `recovery_key.key` value is the exact string used to unlock the disk.
For new `tpm2-luks` installs it is 32 lowercase modhex letters
(`cbdefghijklnrtuv`), with no spaces or hyphens
([ADR-0026](../adr/0026-shorten-generated-recovery-keys.md)). Older versions emitted
64 lowercase hexadecimal characters. Consumers should save the value
verbatim and not rely on a fixed length or alphabet across versions.

- **Interactive:** the `recovery_key` event remains in-process. Both
  installers show the key in four groups of eight for readability and hold
  the producer at the event before LUKS formatting. The terminal installer
  resumes on acknowledgement; the graphical installer resumes only after
  verifying its USB copy or matching the two requested groups from the
  user's copy ([ADR-0027](../adr/0027-check-graphical-recovery-key-copies.md)).
  Both clear the key on resume. A stop request on the terminal key screen
  asks before discarding the key. Confirmed cancellation stops the install without
  formatting the encrypted partition. Neither repeats the key to stdout,
  stderr, console scrollback, or ordinary logs after it exits.
- **Headless with `--json-progress`:** the literal key is the `key` field of
  the `recovery_key` NDJSON event on stdout. Consumers MUST treat the stream
  as secret-bearing and keep it out of ordinary logs. The producer does
  not wait for acknowledgement.
- **Headless human output:** without `--json-progress`, the human renderer
  prints the literal key to stderr. This is deliberate because there is no
  interactive acknowledgement screen; callers are responsible for securing
  stderr.

These are disclosure surfaces, not narration: no `info`, `warning`,
`summary`, `error`, recipe diagnostic, or post-TUI reproduction message may
contain the key.

## Derived artifacts

| Artifact | Derivation |
| --- | --- |
| TUI progress view | Renders the same event structs pre-serialization. Warning and error stable codes remain visible alongside their messages; `flatpak_unreachable` is expanded into an intelligible sentence without dropping the code, and `install_in_progress` heads the final screen "install not started" with a sentence saying another install is running and that nothing was touched, keeping the code and the message. A closed channel without a terminal event becomes `stream_truncated`. |
| GUI progress view | The graphical installer ([ADR-0021](../adr/0021-graphical-installer-separate-executable.md)) renders the same event structs in-process: weighted overall progress from `start` weights, per-step `step_progress`, warnings with their stable codes, `summary` items on the outcome screen, and the [recovery-key prompt](#recovery-key-disclosure). While the key is pending, ordinary window close is blocked; kiosk mode also blocks restart, power off and exit to the console installer. The key is never copied to the clipboard. `install_in_progress` becomes "Another installation is already running", a "Not started" step line, and a sentence saying nothing was touched, with the code chip kept. A closed channel without a terminal event becomes `stream_truncated`. |
| Long-running steps | Both interactive views show the current `step_activity`, time elapsed in the step, and an app-attempt count and bar when the total is known, in place of overall percentage. The screen reader says the wait hint once per step, not each update or tick. |
| Headless human renderer | Renders every event kind to stderr, including fraction- and byte-based `step_progress` and `step_activity` messages; the NDJSON framing and version are unchanged. |
| E2E test assertions | Tests assert on `code` values and terminal events. |

## References

- Rationale: [ADR-0007](../adr/0007-tui-only-frontend-single-binary.md),
  [ADR-0021](../adr/0021-graphical-installer-separate-executable.md)
  (the graphical installer's in-process consumer),
  [ADR-0016](../adr/0016-bootc-only-recipe-contract.md),
  [ADR-0018](../adr/0018-image-published-core-flatpaks-label.md)
  (`no_core_set`, `core_flatpaks_label_invalid`,
  `core_flatpaks_label_unreadable`; see
  [core Flatpaks label](core-flatpaks-label.md))
- Context: [design/architecture.md](../design/architecture.md)
