# Firn architecture

Living document. Rationale:
[ADR-0003](../adr/0003-rewrite-fisherman-as-firn.md),
[ADR-0004](../adr/0004-single-installer-scope-and-support-matrix.md),
[ADR-0005](../adr/0005-toml-recipe-model.md),
[ADR-0006](../adr/0006-install-time-offline-first-flatpaks.md),
[ADR-0007](../adr/0007-tui-only-frontend-single-binary.md),
[ADR-0021 (Accepted)](../adr/0021-graphical-installer-separate-executable.md),
[ADR-0022 (Accepted)](../adr/0022-draw-the-graphical-installer-with-frostui.md),
[ADR-0024 (Accepted)](../adr/0024-release-in-use-storage-after-typed-confirmation.md),
[ADR-0025 (Accepted)](../adr/0025-default-graphical-encryption-to-tpm2.md),
[ADR-0015 (Accepted)](../adr/0015-bootc-only-installer-scope.md),
[ADR-0016 (Accepted)](../adr/0016-bootc-only-recipe-contract.md),
[ADR-0010](../adr/0010-single-installer-iso-in-snosi.md) (media
boundary: firn ships the binaries and contracts; snosi ships the single
installer ISO, its kiosk units, and the graphical/console boot entries of
snosi [ADR-0022](https://github.com/frostyard/snosi/blob/main/docs/adr/0022-installer-graphical-and-console-boot-entries.md)).
Contracts: [specs/recipe-schema.md](../specs/recipe-schema.md),
[specs/progress-protocol.md](../specs/progress-protocol.md),
[specs/core-flatpaks-label.md](../specs/core-flatpaks-label.md).

<a id="prospective-post-cutoff-scope"></a>
## Current bootc-only recipe boundary

[ADR-0016](../adr/0016-bootc-only-recipe-contract.md) provides the accepted
v2 recipe boundary implemented below. [ADR-0015](../adr/0015-bootc-only-installer-scope.md)
(Accepted) sets the bootc-only installer scope.
[Roadmap Phase 9](../plans/roadmap.md#phase-9-proposed-post-cutoff-bootc-only-transition-bounded-cross-repo-not-started)
tracks the remaining published-ISO hardware qualification and separate
authorization.

## Overview

Firn is a single Go binary that installs bootc OCI images from a version-2
TOML recipe, either headless (`firn install recipe.toml`) or through a
built-in TUI wizard that generates the same recipe and runs the same
pipeline in-process. A separate graphical installer, `firn-gui`, does the
same for the installer ISO's graphical boot entry and live desktop sessions
([below](#graphical-installer-gui)).

```
 interactive ──► TUI wizard (bubbletea/huh)
                     │  serializes
                     ▼
                recipe (TOML) ◄──── headless: firn install recipe.toml
                      │  load + validate (fail-closed)
                      ▼
                  preflight ──► bootc pipeline (assembled step list)
                                      │
                               progress events (Go channel)
                                │                   │
                         TUI view          --json-progress emitter
                                               (versioned NDJSON)
```

Before rendering image choices, the wizard validates the entire catalog with
the recipe package's canonical machine-independent image constraints. Built-in
entries are bootc Snow, Snowfield and Floe. An override at
`/etc/firn/catalog.json` containing an A/B entry or unknown field (such as
`product`) is rejected wholesale with a warning and bootc-only built-in
fallback; invalid, empty or unreadable overrides likewise fall back. The
wizard has no family page. The selected catalog entry remains the image state
for later pages and recipe assembly, including after a start-over.

After system selection, **Advanced options** shows the selected install
reference and exposes the engine's update and bootloader controls without
separating image identity from its catalog trust policy: `target_ref` and (when Secure Boot is inactive) `bootloader`.
Custom `ref` and `cosign_pub_key` values travel together through the catalog override.
Installer-environment SSH key paths and precomputed user password hashes stay
headless-only; the wizard instead accepts pasted keys and creates its own
private password files. The exact parity/delta table lives in the
[recipe schema](../specs/recipe-schema.md#interactive-wizard-parity).

The flatpaks page inspects the chosen image's
[core Flatpaks label](../specs/core-flatpaks-label.md) when it opens, behind a
progress spinner with a 30-second timeout, using preflight's local-first selection without signature
verification, and again whenever the chosen image changes. It lists a
published set's app names beside the toggle, initially on for each newly
chosen image; explains instead of offering
the toggle when the image publishes no set or a malformed one (and clears any
earlier answer); and keeps the toggle, also initially on, with an "available
at install time" note when inspection fails
([ADR-0019](../adr/0019-wizard-offers-core-flatpaks-by-default.md)). The preview never enters the recipe: preflight
reads the label again at install.

Each interactive run owns a randomly named 0700 directory below `/run/firn`.
The reviewed recipe references only 0600 secret files in that directory, and
the wizard's canonical serializer returns the accepted review bytes directly
to the command layer. That layer writes them unchanged as `recipe.toml` beside
the secrets, reloads that file, and gives the loaded recipe to the engine.
Start-over, quit, abort, and pre-persistence errors remove abandoned plaintext.
A clean stop during preflight also removes the session. Otherwise, once the
recipe is persisted, the directory remains available for the printed headless
reproduction command until the installer environment reboots.

## Design

### Layers and packages

| Layer | Packages (indicative) | Dependency rule |
|---|---|---|
| Frontend | `internal/tui` | Charm stack allowed (ADR-0007) |
| Frontend (GUI) | `gui/internal/installer`, `gui/cmd/firn-gui` (nested module `github.com/frostyard/firn/gui`) | mygo (ADR-0021), frostui (ADR-0022), and `github.com/skip2/go-qrcode` ([ADR-0027](../adr/0027-check-graphical-recovery-key-copies.md)) allowed in `gui/` only |
| Shared frontend data | `internal/catalog` | stdlib + `internal/recipe` |
| Pipeline | `internal/pipeline`, `internal/steps/*` | stdlib + host tools only |
| Domain | `internal/recipe`, `internal/disk`, `internal/luks`, `internal/enroll`, `internal/sysconfig`, `internal/flatpak`, `internal/progress`, `internal/runner` | stdlib + host tools only (TOML decoder excepted, ADR-0005) |

Like fisherman, privileged work shells out to host tools (`sfdisk`,
`cryptsetup`, `bootc`/`podman`, `flatpak`, `systemd-cryptenroll`,
`mokutil`, …) through a `runner` package with an injectable executor for
tests.

### The step engine

The pipeline is an assembled, ordered list of **steps** — not a
procedural main. Each step declares a name, a progress weight, whether it
is destructive, and `Run(ctx, *Env) error`; `Env` carries the validated
recipe, resolved image metadata, mount/mapper state, and the progress
emitter. Assembly happens once, up front, from the validated bootc recipe;
options (encryption, TPM, Secure Boot,
flatpaks, slurp-style extras later) splice steps in or out. The assembled
list is inspectable, which gives dry-run, step weights for overall progress,
and per-step tests for free. Adding a step means writing one and adding it to
assembly — one place, replacing the four-places-per-step bookkeeping of
fisherman's 1,200-line `main()`.

Teardown mirrors assembly: every step that mounts, opens, or maps
something registers an undo on a cleanup stack that runs on any exit
path — closing the mount/mapper-leak class of bug documented in
`snosi-install`. Cleanup warnings are emitted during that unwind, followed by
any accumulated user-facing summary and then the single terminal event on
both success and failure.
Both in-process and NDJSON emitters reject events after the first terminal
event. The step engine retains the first emission failure, stops before
starting another step, unwinds every registered cleanup, and returns the
failure without trying to report it through the same failed emitter. If the
in-process producer disappears before a terminal event, the TUI
and command result synthesize the protocol's `stream_truncated` failure rather
than attributing the crash to user cancellation. The headless human renderer
also consumes fine-grained `step_progress` and `step_activity`, so all
three renderers can show the same pipeline facts. When installing the
system image and apps, the tool output supplies real milestones but no
whole-step fraction. Both interactive views show that activity and their
local elapsed clock rather than estimating a percentage. `step_activity`
can also show how many app download attempts have returned.

### Preflight

Before anything destructive: UEFI check (refuse BIOS machines with a
clear diagnostic, ADR-0004), required-tool checks derived from the
assembled step list (each step declares the binaries it needs, so the
check list cannot drift from the code), and disk eligibility and identity.
Headless preflight is strict by default (`disk.RefusalReason`), refusing
mounts and storage such as RAID and LVM members. With a wizard-confirmed
release plan or `--release-disk`, preflight instead uses `disk.PlanRelease`
as described [below](#releasing-in-use-storage). Both paths protect the
running system and recognized installer media. Preflight has no
minimum-size refusal. The removed A/B path derived its minimum from the
published disk artifact's own size, never from a hand-copied table, and that
check left with the path
([ADR-0015](../adr/0015-bootc-only-installer-scope.md),
[ADR-0016](../adr/0016-bootc-only-recipe-contract.md)). A bootc image
publishes no installed-size minimum to derive one from. Unsupported recipes
fail validation before assembly or disk writes.
For bootc recipes that set `image.cosign_pub_key`, preflight selects the
same embedded-or-remote source the install will consume, resolves it to an
immutable digest, verifies that digest with cosign, and carries the pinned
reference into both native-bootc and podman installation paths. A bootc
recipe without that field pins the same way but without verification: a
registry reference installs the digest preflight selected, and a source that
reports no valid digest keeps the tag
([ADR-0020](../adr/0020-pin-preflight-digest-for-unsigned-registry-installs.md)).
When the image cannot be resolved (or, for a signed recipe, its signature cannot
be verified) with a failure whose text positively shows connectivity (DNS, dial,
timeout), preflight probes the registry with an HTTPS request to its `/v2/`
endpoint through the environment's proxy settings. A probe that finds no route
to a server (DNS or dial failure, timeout, or a proxy answering 502/503/504)
turns the error into `registry_unreachable`, naming the registry and the cause
and saying the network or the registry may be responsible. If that attempt
failed on a machine with no routable address (no non-loopback interface up with
a global unicast address) it is `network_unreachable` instead; the interface
check only words a failure, it never runs ahead of the attempt. Both keep the
original failure attached. Ambiguous outcomes keep the original error and code:
a TLS trust, alert or protocol failure, a proxy demanding credentials, a
registry-level skopeo response, a cosign verdict, or an error with no
connectivity marker. The probe is supplemental evidence, never a gate or a
pre-check: skopeo's outcome stays authoritative, a cached image still installs
offline, and caller cancellation is never reported as a network failure. It is
injected through `pipeline.Env.RegistryProbe`; nil disables it.

### Releasing in-use storage

The GUI and TUI scan with `disk.PlanRelease`. A supported disk in use or
recognized as a storage member is selectable but never preselected. A
single typed disk path approves erasure and the displayed plan. The
confirmation lists affected peer disks separately; they may lose access to
shared storage, but Firn does not partition, wipe, or format them.

Under the install lock, `preflight-disk` recomputes the plan and rejects a
mismatch with the confirmed snapshot. `release-disk`, the first work step
before `partition`, compares the preflight plan with a fresh scan and
re-probes after each operation. It closes only reviewed holders, in
holder-before-backing-device order: unmounts, swap shutdown, VG
deactivation, Linux MD stop, and LUKS close as needed. It does not force
closes, kill processes, or use lazy unmount. A failed or partial release
stops before partitioning without rolling back successful closes. Between
operations, the remaining device, membership, holder and affected-disk
identities must be a subset of the previous scan. Disappearing devices or
members and changes to display text do not invalidate the remaining plan;
a new identity does. The plan records unassigned PVs alongside grouped
members. A fresh plan can acknowledge missing PVs of an inactive VG (for
example, after a LUKS PV was closed on a prior attempt); it discloses
missing members and known peers without deactivating that group. An active
VG with missing members is refused. Partitioning still requires a fresh
kernel busy check.

Headless `--release-disk` authorizes the plan read by preflight, subject to
the same checks before and during release. A dry run can preview the plan
but never releases anything. Recipes do not carry this authorization.
See [ADR-0024](../adr/0024-release-in-use-storage-after-typed-confirmation.md),
[`disk_release_blocked`](../specs/progress-protocol.md#stable-codes) and
[roadmap Phase 12](../plans/roadmap.md#phase-12--release-in-use-storage).

### The bootc path

Carried from fisherman substantially intact (copy-with-attribution,
ADR-0003): GPT partitioning profiles (grub2 and systemd-boot layouts),
optional LUKS root (passphrase and/or TPM2 modes), mkfs for
xfs/ext4/btrfs (including `@`/`@home`/`@snapshots` subvolumes),
mount orchestration, `bootc install to-filesystem` via podman or direct
with the same argument-building logic, install-time TPM2 enrollment
against the deployed UKI's signed PCR 11 policy, the secure-install
(schema-1) contract, and filesystem
finalization. Fisherman's incident comments come along with the code.
The port includes lower-level ZFS partitioning and formatting helpers, but
recipe schema v2 rejects ZFS because the end-to-end bootable install path is
not implemented.

**Retagging the root** (`retag-root`, systemd-boot layouts): `bootc install`
boots through gpt-auto discovery, which needs the root partition to carry the
DPS root type GUID, for an encrypted root too. Retyping needs the partition
free for the GPT re-read, so the step unmounts the target tree, closes the
LUKS mapper on the encrypted path, retypes the partition, reopens the mapper
under the same name (`firn-root`, so `RootDev` still resolves) and mounts the
tree again. Before unmounting, Firn reads the Linux disk sequence from the
open whole-disk device named by the layout. Immediately before
`sfdisk --part-type`, Firn opens it again and requires the same sequence,
including in headless mode. The check requires Linux `BLKGETDISKSEQ`
support, which preflight does not test. An unreadable sequence or a mismatch
stops the retag with `disk_choice_changed` for a wizard and `step_failed`
for a headless install. Firn also rechecks the original wizard choice before
writing; a stable disk at step entry is not a new choice.
`sfdisk` opens the path itself, so this check is not atomic with that open.

Every LUKS close (this one, the stale-mapper close in
`luks.Open` and the `luks-format` cleanup defer) goes through `luks.Close`:
it runs `udevadm settle` before each `cryptsetup luksClose`, and on exit
status 5 (device still in use) it tries again, 5 tries in total, 1 s apart.
A short-lived holder after the unmount (a udev probe, a btrfs worker) made a
single close fail ([#177](https://github.com/frostyard/firn/issues/177)).
Any other exit status fails at once. After the 5th busy failure, the error
names the holders: the entries of `/sys/block/dm-N/holders` and the
`/proc/self/mountinfo` lines that name the mapper (`unknown` when a read
fails).

**Installing from the all-in-RAM ISO** ([ADR-0012](../adr/0012-bootc-install-from-ram-installer.md)):
the single installer ISO ([ADR-0010](../adr/0010-single-installer-iso-in-snosi.md))
boots entirely into RAM, so `/var/lib/containers`, `/var/tmp`, and the
root are memory-backed and `pivot_root` cannot pivot off the initramfs.
When it detects that environment (`bootcimg.StorageSpaceConstrained`),
the bootc-install step redirects podman's image store and blob staging
onto the target disk (bind mounts), disables `pivot_root`
(`no_pivot_root` via a scoped `CONTAINERS_CONF_OVERRIDE`), and hides its
on-target scratch from bootc's empty-`/target` check by self-binding the
scratch base into a mount point — all while staying on the
`containers-storage` transport, deliberately **not** fisherman's
`skopeo`→`oci:` redirect (which trips hardened images' signature policy).
Disk-backed hosts (the loop-device E2E) skip this redirect.

The bootc-install step unwinds the storage binds even if installation fails
or is canceled. Recursive unmount can start retries for up to 30 seconds per
tree after the first busy result; this window never interrupts an unmount
already flushing writes. Podman's background cleanup can still be writing
its database after `podman run` exits; a lazy unmount would allow that
writer to interfere with the later read-only remount. If any bind cannot
be unmounted normally, Firn preserves the scratch tree and fails the step
before retagging or finalizing, with best-effort holder and mount
information from `/proc`. Target cleanup does not cover leftover binds
outside the target tree, and those binds can prevent a LUKS mapper from
closing. After `store_umount_failed`, restart the live installer by rebooting
into it before retrying. The same recursive unmount is used by retagging
and target cleanup.

### The A/B path

Retired in the bootc-only implementation ([ADR-0016](../adr/0016-bootc-only-recipe-contract.md));
there is no A/B pipeline in Firn. See [ADR-0009](../adr/0009-ab-installs-require-partition-isolation.md)
for the historical partition-isolation requirement.

### System configuration (`internal/sysconfig`)

One package owns the semantics of every `[system]` feature — hostname,
user + groups + password, locale, timezone, keyboard, root/user SSH
authorized keys, flatpak set. Each feature is written through the
**deployment writer**:

- **deployment writer** (bootc): writes into the deployment's `/etc`
  (composefs- and ostree-aware, carried from fisherman's `post` package),
  users via `useradd --root`/chroot, homes in the stateroot.

Shared recipe validation owns input semantics: for example,
user full names accept empty and Unicode GECOS text but reject passwd field
and record delimiters before the writer runs.
Flatpaks follow ADR-0006: copy from the medium's seeded
repo, download the remainder into the mounted target, report (never
silently drop) what was unreachable. With `core_flatpaks`, the core set
comes from the selected image's `org.frostyard.core-flatpaks` label
([ADR-0018](../adr/0018-image-published-core-flatpaks-label.md),
[spec](../specs/core-flatpaks-label.md)). `preflight-image` reads it from
the same inspection that selects the source, before any disk write: a
malformed label fails the install there, and an image with no set is
reported as `no_core_set`. An unsigned registry recipe installs the digest
that inspection selected, so the label describes the deployed image
([ADR-0020](../adr/0020-pin-preflight-digest-for-unsigned-registry-installs.md)).
The flatpak step installs the recipe's explicit apps, then the core set,
each once. Firn no longer reads first-setup's
`core.json` or the ISO's `/usr/share/firn/core-flatpaks.json`.

### Trust

Bootc cosign trust is implemented in `internal/bootcimg`, carried from
fisherman with digest pinning: `image.cosign_pub_key` makes Firn resolve and
verify the immutable source digest before disk writes, while retaining the
recipe tag only as the installed system's day-two update reference. The
built-in TUI bootc catalog supplies the installer medium's
`/usr/lib/snosi/cosign.pub`; override catalogs may supply their own key path.
Headless recipes that omit the field rely on the host container policy and
cached-image provenance; Firn does not claim independent cosign verification
for that case. Such a recipe is still installed at the digest preflight
selected, so the install is reproducible, not verified: the pinned digest
proves what was deployed, never who built it
([ADR-0020](../adr/0020-pin-preflight-digest-for-unsigned-registry-installs.md)).
A source that reports no valid digest keeps the tag, and that residual
tag-movement race stays.

### Startup keyboard

[ADR-0029](../adr/0029-save-the-supported-startup-keyboard-hint.md) extends
[the original US guidance](../adr/0028-explain-startup-keyboard-layout-at-passphrase-entry.md).
A local wizard can replace the US warning only after verifying an immutable
source whose config advertises `io.snosi.bootc.unlock-layout=1` and applying
its matching default `us`, `de` or `fr` map for disk passphrase entry. MOK
entry remains US and is separate; the local TUI restores the full US map
when leaving localized passphrase entry. Client-controlled sessions, other
layouts (including variants), GRUB, and unsupported images keep US guidance.

The [recipe](../specs/recipe-schema.md#security) records the matching layout
and image digest, with the original update reference preserved. Preflight
rechecks both the signature and the config label before any disk writes.
After deployment Firn verifies the target ESP is mounted and writes only
`EFI/frostyard/unlock-layout` with the layout ID and one LF. Without an
explicit promise Firn writes nothing, even if the selected image supports
this feature. The UKI implements hint reading and fallback; Firn neither
edits it nor changes enrollment or updating.

<a id="graphical-installer-gui"></a>
### Graphical installer (gui/)

[ADR-0021](../adr/0021-graphical-installer-separate-executable.md) adds a
second frontend, `firn-gui`, built from the nested module in `gui/`
(Go pinned in `gui/go.mod`, `replace github.com/frostyard/firn => ../`). It imports
firn's `internal/` packages directly (Go's internal rule is path-based in
module mode); nothing in the root module imports it, so the `firn` binary
and `make check` are unchanged. Both modules pin the same Go release, each in its own
go.mod. `make gui-build` writes `build/firn-gui`; `make gui-check` is its
gate (tidy diff, gofmt, the pinned golangci-lint, vet, tests).
CI runs it as the `gui` job of `.github/workflows/ci.yml`, with Go from
`gui/go.mod` and Pango and Cairo installed, and the release workflow runs
it after `make verify` and before GoReleaser.
`ci.yml` runs on pushes to `main` and on pull requests into `main` or the
`mygo-1.0` port branch (MyGo 1.0); nothing publishes from `mygo-1.0`:
`snapshot.yml` follows only a successful `Tests` run from a push, and
pushes run `Tests` on `main` only
(`cmd/firn-cli/port_branch_workflow_contract_test.go`).
The UI is mygo native UI (`github.com/egoist/mygo`, exact pin in
`gui/go.mod`; MyGo 1.0, see ADR-0021's amendment): GTK 4 (4.14 or later),
Pango and Cairo loaded with `dlopen`, drawn with Vulkan where there is a GPU
and with GTK's Cairo renderer on the CPU where there is none, no cgo, no
webview. It is drawn in frostyard's
Frostyard look through frostui (`github.com/frostyard/frostui`, exact pin
in `gui/go.mod`;
[ADR-0022](../adr/0022-draw-the-graphical-installer-with-frostui.md)); see
[Look](#gui-look) below.

Releases build it with GoReleaser (build id `firn-gui`, `dir: gui`, linux
amd64/arm64, `CGO_ENABLED=0`). The workflows set up the root module's Go
and `actions/setup-go` exports `GOTOOLCHAIN=local`. The build sets
`GOTOOLCHAIN=auto`, so `gui/go.mod` can require a newer Go than the root
module; when the pins match, no extra toolchain is fetched. It ships as a
`firn-gui_*` archive and the `frostyard-firn-gui` package (deb, rpm, apk):

- `/usr/libexec/firn-gui/firn-gui`, alone in its directory, and a
  `/usr/bin/firn-gui` symlink to it: at startup mygo deletes every
  `.*.old-*` entry beside its executable (its self-updater's leftovers),
  so the binary must never sit in a shared directory such as `/usr/bin`.
  `main.guardUpdateCleanup` also refuses to start where any such entry
  exists;
- `/usr/share/applications/firn-gui.desktop` (from `gui/data/`), which
  runs `firn-gui` unprivileged and lets it elevate;
- `/usr/share/polkit-1/actions/org.frostyard.firn.gui.policy`, whose
  `org.freedesktop.policykit.exec.path` names
  `/usr/libexec/firn-gui/firn-gui` (pkexec runs the resolved path), so
  pkexec's prompt describes the installer. Only an active local session
  may run it, with an administrator's password every time (`auth_admin`;
  `no` for inactive and remote sessions).

Like `frostyard-firn`, the package declares no dependencies: the
libraries are loaded with `dlopen`, and the media that carry it provide
them, `pkexec` and the install tools. Each archive and package names its
build ids, so `frostyard-firn` and the `firn_*` archive keep only `firn`.
The package is for installer media only: the installer ISO's graphical
boot entry runs it full screen in cage as root, with no `pkexec`, and falls
back to the TUI kiosk when there is no usable display (snosi
[ADR-0022](https://github.com/frostyard/snosi/blob/main/docs/adr/0022-installer-graphical-and-console-boot-entries.md)). Installed images must not include it, or every
desktop would get a launcher that can erase a disk; snosi's
`test/firn-gui-scope-test.sh` fails a build that lists it outside the
installer profile.

It follows the TUI's model exactly: a recipe generator running the
pipeline in-process.

- **State and view.** The view is built once (MyGo 1.0) and follows one
  revision signal, `app.rev`. The state stays plain Go in `app`;
  `app.changed` derives what follows from it (the Secure Boot bootloader,
  the disk notice), revalidates it and bumps the revision. Handlers made
  with `app.act` and every function the pipeline or a scan posts back
  (`app.post`) call it, and code that changes the state elsewhere, a test
  included, must call it too. Parts that show state are remade on a new
  revision (`app.follow`, `app.shows`, the page in a `ui.DynamicOn`);
  controls bind their own signals to the state (`app.text`, `app.flag`),
  so a text input is never remade while the user types.

- **Pages.** Welcome (keyboard picker, network check in the snosi kiosk,
  machine capabilities, catalog notices) → System
  (catalog entry; **Advanced options** shows catalog references and exposes
  `target_ref` and bootloader, with GRUB 2 offered only with Secure Boot
  inactive) → Storage (disk cards with availability and refusal reasons from `disk.PlanRelease`, filesystem, btrfs
  subvolumes) → Region (hostname, locale, timezone searchable by city name,
  root SSH keys) → Secure Boot (MOK enroll/skip when active) → Security
  (encryption modes, TPM modes disabled without a TPM) → Account (user, groups from
  `catalog.Groups` preselected by the entry's `default_groups`, user SSH
  keys) → Apps (core Flatpaks preview, extra Flatpak IDs) → Review (including
  an edit link from Keyboard layout back to Welcome) → Install. Initial selections match the TUI except for encryption: the GUI
  checks for a TPM device with major version 2 and preselects `tpm2-luks`
  when detected (`none` otherwise), subject to `--tpm` overrides. Security
  shows the default and keeps **No encryption** visible; navigating the
  wizard does not reset the choice. The recipe still records an explicit
  mode ([ADR-0025](../adr/0025-default-graphical-encryption-to-tpm2.md)).
  [Startup keyboard guidance](#startup-keyboard) describes the layout at
  the disk passphrase field without consulting the passphrase itself.
  The GUI prefills locale and time zone from the session (`$LC_ALL`/`$LANG`,
  `/etc/localtime`) and hostname from the image name. The live kiosk starts on
  English (US). It checks that the XKB map compiles and can type the characters
  the wizard requires, then restarts Cage for Account with answers passed in
  memory. The TUI changes the keymap on a local VT only. On a managed live seat,
  the wizard records the applied account layout or explains its US fallback.
  Serial, SSH and separate live desktops keep control of their own keyboard;
  the wizard records the chosen sign-in layout and explains that the user must
  activate it on the client for account entry.
  MOK entry always uses US. Committing a different keyboard clears passwords
  and explains why. A kiosk switch preserves the startup promise with the
  other answers in the in-memory handoff.
- **Network on Welcome.** In kiosk mode, if every catalog entry is under
  `ghcr.io/frostyard/` and uses the built-in signing-key path, the GUI probes
  the shared registry before scanning disks. A failed transport
  check with no routable network address keeps the user on Welcome; the screen
  offers Ethernet or shows how to run the ISO's `firn-wifi` tool with the
  keyboard selected there (`nmtui` in US on older media). It retries every two
  seconds after an offline result; **Check again** retries without waiting.
  Other transport failures are advisory because the direct registry check does
  not know about Skopeo mirrors. The normal image checks run before disk writes.
  On the local terminal, the wizard releases its VT and runs `firn-wifi` there.
  The helper runs `nmtui` with the chosen temporary map and restores US before
  returning; it and Firn's VT password steps share a lock. Serial and SSH
  never run the helper, and Wi-Fi never restarts the graphical session.
- **Validation.** `validateChoices` (`gui/internal/installer/validate.go`)
  assembles a recipe from the current answers with every secret pointing
  at one 0600 placeholder file, round-trips it through `recipe.Marshal`,
  `recipe.Parse` and `recipe.Validate`, and maps each issue's dotted field
  to the page that collects it (`pageFields`). The GUI adds only what the
  schema cannot know: secrets entered and confirmed, a usable disk, and
  the chosen image's preview having arrived. Missing values show after a
  failed attempt to continue; wrong values show at once. Unclaimed issues
  surface on the review page as a wizard bug.
- **Session and secrets.** Each run owns a 0700 `gui-session-*` directory
  under `/run/firn`. The review page shows `reviewBytes`, whose secret
  paths name files in that directory without writing them. Confirming
  writes the 0600 secret files, re-marshals and refuses if the bytes differ
  from the reviewed ones, writes them as `recipe.toml`, reloads and
  validates it, then calls `steps.Assemble(l).Run` with a
  `progress.Channel` (`persist`, `realBackend.Install`). Abandoned sessions
  are removed on exit; a persisted one stays for the printed
  `firn install --confirm <disk> <recipe>` until reboot. After a failure,
  the GUI offers "Back to review", "Choose disk again" when disk identity
  cannot be verified, or "Try again" on `disk_release_blocked`. "Try again"
  rescans in Storage and requires a fresh confirmation. Both disk-specific
  failures suppress the headless command. After `store_umount_failed`, it
  offers neither an in-session retry nor a headless command and asks the
  user to reboot into the live installer before retrying. A retry from the
  GUI uses a fresh session.
- **Disks.** Disk cards show path, size, transport, partition labels,
  serial and WWN (the TUI picker's identity fields), as do the review and
  the confirmation. Only the first scan chooses a disk by itself, and only
  if it is verified idle and needs no release consent. A rescan never moves
  the choice, and clears it with a notice when the chosen disk is gone,
  has a different identity, or is newly refused (`app.setDisks`).
- **Confirmation and cancel.** Installing requires typing the exact target
  disk path in a dialog; one install runs at a time. Release details scroll
  separately from the peer warning, path input, and action buttons. While a
  disk scan runs, the dialog does not open and the install does not start
  (`app.openConfirm`, `confirmDialog`). Any finished rescan closes the
  dialog and clears the typed path, whether or not a disk changed. If you
  had already opened the confirmation and the disk is still selected,
  Review asks you to check it and confirm again (`app.setDisks`). A keyboard
  restart preserves that reminder, not the dialog or anything typed in it.
  During the install, Stop cancels the pipeline's context so it unwinds
  its cleanups, and the pipeline's own returned error is kept on the
  outcome screen
  (`installState.finish`). For `tpm2-luks`, the GUI delivers the
  `recovery_key` event to the dialog and blocks the emitting pipeline
  before it formats the LUKS partition. Context cancellation ends the
  wait without continuing the install. There is no Copy
  button and the key is not selectable: mygo hands the clipboard to the
  desktop's clipboard manager on quit, and the key must stay in-process.
- **Closing and signals.** `app.closeAllowed` refuses to close the window
  while an install runs or a recovery key is pending.
  `app.takeSignals` replaces mygo's SIGINT/SIGTERM handling (quit at once,
  `os.Exit` on a second signal): a signal during an install cancels it
  and quits once the pipeline has unwound, except that a pending key
  holds the first signal. A second signal can cancel and quit then too.
  An `OnBeforeQuit` listener holds ordinary quits while a key is pending,
  or cancels and waits for a running pipeline otherwise, and `app.shutdown` cancels
  and waits for a pipeline still running when the event loop ends.
- **Kiosk.** `--kiosk` (`installer.Options.Kiosk`, `app.kiosk`) is for the
  installer ISO, where snosi's `firn-gui.service` runs `firn-gui` full
  screen in cage as root and gives tty1 to the console (TUI) installer
  when `firn-gui` exits 0. Without it, a Close or Ctrl+Q would drop the
  user to the TUI with no explanation. In kiosk mode Ctrl+Q does nothing,
  and a window close request or any other quit (`app.closeAllowed`,
  `app.beforeQuitPrevented`) is refused without a dialog. Two exits stay:
  "Use the console installer" (`app.useConsole`, which sets `app.leaving`
  and closes the window, so `Run` returns nil and the process exits 0 for
  the service to start the TUI) and the quit a signal forces
  (`app.forceQuit`). The end screen has no Close: it offers "Use the
  console installer", "Power off" (`backend.PowerOff`, `systemctl
  poweroff`) and "Restart". On failure it also offers "Back to review",
  "Choose disk again" if disk identity could not be verified, or "Try again"
  on `disk_release_blocked`. After `store_umount_failed`, there is no
  in-session retry; "Restart" is the primary action. Before the install,
  the console installer is a button on
  the Welcome page and in the rail, and a confirmation first when answers
  would be lost (mid-wizard; nothing is on disk yet). Restart, power off and
  the console installer follow the recovery-key rule: `app.exitHeld` refuses
  them while an install runs or a recovery key is pending, as it refuses
  `app.reboot` outside kiosk mode too. Signals follow the same
  rules as outside kiosk mode. snosi's `firn-gui-session`
  passes `--kiosk` once a firn release ships it.
- **Privilege.** `firn-gui` takes flags only (a stray argument is an
  error, so no flag after it is silently ignored) and needs root. Started
  unprivileged, it
  `syscall.Exec`s `pkexec` on itself, forwarding an allowlist of display
  and locale variables as `--session-env` flags (`WAYLAND_DISPLAY` made
  absolute, since root keeps its own `XDG_RUNTIME_DIR`) and the desktop's
  light/dark preference from `gsettings` as `--appearance`. `--demo` swaps
  in `demoBackend` (made-up disks, preview and progress events from the
  real step assembly) and runs unprivileged without touching a disk.
- **Keyboard.** Every action has a shortcut, bound in `app.shortcuts`:
  Alt+←/→ (and mouse back/forward) move between steps, Ctrl+Enter
  continues or opens the install confirmation, Alt+1…9 jumps to a reached
  step whose predecessors are complete, Ctrl+R/F5 rescans disks, F1 or
  Ctrl+/ lists the shortcuts, Ctrl+Shift+L switches appearance, Ctrl+Q
  quits (asking first mid-wizard, refused mid-install). In kiosk mode
  Ctrl+Q is unbound and the list does not show it; Ctrl+Shift+T uses the
  console installer, and on the outcome screen Ctrl+Shift+R restarts and
  Ctrl+Shift+P powers off (`app.kioskShortcuts`; mygo matches the
  modifiers exactly, so Ctrl+Shift+R is not the storage page's Ctrl+R).
  Cards are radio groups, so the arrow keys choose images, disks and
  encryption modes.
- <a id="gui-look"></a>**Look.** A watch in `app.view` sets
  `frostui.FrostyardTheme` for a chosen appearance (`--appearance`,
  Ctrl+Shift+L) with the desktop's high contrast and text size but not its
  accent, and follows changes to either. `frostui.Adapt` registers the
  kit's Inter and, with no chosen appearance, sets Frostyard or Frostyard
  light for the desktop's, also without its accent. The window is a rail of steps on the kit's chrome (the current
  step is the kit's selected row: selected fill, accent rule, selected
  text), a header with the step as a `frostui.Label` and the page title as
  `frostui.Title`, the page, and a footer of actions on the chrome. Pages
  use the kit's components (`Card`, `IconTile`, `IconPill`, `Pill`,
  `Shortcut`, `LabeledButton`, `IconButton`, `Hero` on Welcome,
  `KeyValues` on Review, `Loading`, `Problem`, `ShortcutsBody` in the help
  dialog); `style.go` builds what the kit lacks from its colors and
  metrics: choice cards, titled notes (`callout`), case-keeping tags,
  the gradient forward button, the destructive button, the dialog panel
  and the strength meter. MyGo's own alert dialogs (quit, stop, close
  refused) take the theme's colors. The installer's icons (`firnIcons`,
  `icons.go`) are handed to `frostui.NewIcons` as embedded icons, so they
  win over the desktop's icon theme, the names the kit's components draw
  included (`TestIconsAreTheInstallers`); `TestFrostyardLook` holds the
  theme, font and accent for each appearance source.
- **Tests.** `ui.NewTester` drives pages headless (`app_test.go` walks the
  wizard by keyboard and installs through the demo backend);
  `FIRN_GUI_SNAPSHOTS=<dir>` renders every page in both appearances to
  PNG; `FIRN_GUI_WINDOW_TEST=<png>` opens the real window and captures it.
  The README's screenshots in `docs/images/` are copies of its
  `03-storage` and `09-installing` frames in each appearance.
  mygo's text engine loads Pango and Cairo; without them it falls back to
  a stub that lays out every rune as half an em and draws nothing, and the
  tests still pass. CI installs them so the tests exercise real text
  layout, and snapshots are only worth reading with them.

### Command-line surface

`cmd/firn/` is the cobra layer and `cmd/firn-cli/` the clix entry point. The
common forms are:

```sh
firn                          # open the interactive wizard
firn validate recipe.toml     # check a recipe against the schema and this machine
firn install --confirm /dev/nvme0n1 recipe.toml   # install; --confirm must equal [target].disk
firn install --dry-run recipe.toml                # preflight only; no confirmation required
firn install --release-disk --confirm /dev/nvme0n1 recipe.toml  # opt in to releasing the target
firn install --release-disk --dry-run recipe.toml # preview the release plan
firn install --json-progress --confirm /dev/nvme0n1 recipe.toml   # install, NDJSON progress
```

A non-dry-run headless install is destructive, so it requires
`--confirm <target-disk>`, whose value must exactly equal the recipe's
`[target].disk`; a mismatch fails before the first step. A headless
`--dry-run` modifies no disk, so it requires no confirmation.

`--dry-run`/`-n` is a clix-owned common flag across the whole command tree.
Firn install reads `clix.DryRun` instead of defining a local flag. The inherited
flag is rejected for bare `firn` before the wizard starts and for
`firn validate` before validation; the error names the supported
recipe-backed preflight command `firn install --dry-run <recipe.toml>`.

Detection overrides reach `firn install`: `--secure-boot`, `--tpm` and
`--uefi`, each `auto|on|off`, force the machine-capability probes when the
operator knows better than autodetection, for example in a VM. They also reach
the wizard through `firn install` with no recipe. Bare `firn` always
autodetects. `--uefi` is `install`-only: `firn validate` accepts
`--secure-boot` and `--tpm` but not `--uefi`, which it does not consume.

```sh
firn-gui                      # needs root; re-runs itself through pkexec when started without it
firn-gui --demo               # unprivileged: simulated disks and install, nothing written
firn-gui --appearance dark    # light or dark; default follows the desktop
firn-gui --kiosk              # installer media: no Close or Ctrl+Q; end screen offers restart, power off or the console installer
```

`firn-gui` takes only flags: a positional argument is refused before any
window opens.

| Flag | Effect |
|---|---|
| `--demo` | simulate the machine and the install; nothing is written to disk |
| `--secure-boot`, `--tpm`, `--uefi` | each `auto\|on\|off`: the same detection overrides as `firn install` |
| `--appearance` | `light` or `dark`; empty follows the desktop |
| `--kiosk` | installer media: Close and Ctrl+Q do nothing; the end screen offers restart, power off or the console installer |
| `--no-elevate` | fail instead of re-running through pkexec when not root |
| `--version` | print the version and exit |
| `--session-env` | a display variable forwarded through pkexec; set by `firn-gui` itself when it re-runs |

### Progress and frontends

`internal/progress` defines one event model (step start, progress and activity,
info, warning, summary items such as unreachable flatpaks, recovery-key
disclosure, and terminal completion or failure). The TUI consumes it over a
channel in-process, as does the graphical installer
([ADR-0021](../adr/0021-graphical-installer-separate-executable.md));
`--json-progress` serializes the same events as
versioned NDJSON for automation — the only supported external interface
(ADR-0007), replacing fisherman's stream and snosi's proto-1. The frontend
split preserves warning and error information: the TUI keeps and displays
each stable code alongside a human-readable message. No ordinary
event may contain secrets; recovery-key disclosure is the sole explicit
exception. Both interactive channels render the 32-letter recovery key in
four groups of eight and pause the emitting step before LUKS formatting
([ADR-0026](../adr/0026-shorten-generated-recovery-keys.md)). The TUI resumes
on acknowledgement and does not repeat the key into logs after it exits.
The terminal command alone listens for SIGINT/SIGTERM. During recipe
collection a signal cancels the wizard context. In the install view it
becomes a stop request: the view asks before discarding a visible recovery
key, and waits for pipeline cleanup before exiting. Bubble Tea does not
subscribe separately: its signal send could block shutdown after a context
cancellation.
The GUI resumes after it reads back a USB file that matches the key, or
matches the two groups it requested while hiding the key and QR
([ADR-0027](../adr/0027-check-graphical-recovery-key-copies.md)). The GUI
creates the file only on a verified, separately mounted physical USB
volume. Its QR encoder runs in-process and never opens a network resource.
Headless renderers do not pause; they expose the ungrouped key on their
selected progress stream.
The caller must protect that stream; the exact boundaries are pinned by the
[progress protocol](../specs/progress-protocol.md#recovery-key-disclosure).
Catalog-selected bootc images carry their cosign public-key path into the
same generated recipe reviewed by the user, so the interactive trust path
uses the same engine preflight as headless installation.

## Operational notes

- Documentation site: user guides live in `site/content/`, with ProperDocs +
  MaterialX under [core ADR-0070](https://github.com/frostyard/core/blob/main/docs/adr/0070-build-tool-docs-sites-with-materialx-on-github-pages.md).
  `make site` builds strict; [site.yml](../../.github/workflows/site.yml)
  deploys them to [frostyard.github.io/firn](https://frostyard.github.io/firn/).
  Maintainer contracts stay in this `docs/` tree.

- Firn runs as root from live media; every destructive action sits behind
  preflight plus (interactively) typed disk confirmation matching the
  exact configured target disk path — `snosi-install`'s rule, adopted
  everywhere. The disk picker identifies each path with its available vendor,
  model, serial, WWN, transport, size, and filesystem labels before selection;
  long identity records wrap rather than truncate. The TUI and GUI keep the
  displayed disk identity alongside the choice, separate from the recipe.
  Shared code checks it in preflight and immediately before writes in the
  initial `partition` step: `sfdisk --wipe=always --wipe-partitions=always`
  (systemd-boot and GRUB 2), its `--force --no-reread` retry, and any
  `wipefs` signature wipes in that retry path. The kernel guard also
  requires an idle target; the identity check does not compare partition
  signatures. Wiping signatures at the new partition offsets before the
  kernel sees the new layout prevents reassembly from old RAID metadata or
  probing it as the new filesystem. Failure to verify identity stops that
  write with `disk_choice_changed`
  without undoing earlier writes ([progress protocol](../specs/progress-protocol.md#stable-codes)).
  The systemd-boot `retag-root` step also checks the wizard choice and
  compares the disk with the device opened at step entry (see
  [Retagging the root](#the-bootc-path)). These checks are not atomic with
  the tool opening the device. Other later writes, such as creating
  filesystems and writing LUKS metadata, are not covered.
- Cleanup stack unwinding must be idempotent and release mounts and mappers
  opened by this install. It does not reactivate pre-existing storage closed
  by `release-disk`; `store_umount_failed` still requires a reboot.
- Only one firn install writes disks on a machine at a time: every non-dry
  run — headless, TUI, or GUI — takes an exclusive, non-blocking `flock` on
  `/run/firn/install.lock` after `start` and before the first step, and
  holds it until cleanup has unwound. A second run fails at once with
  `install_in_progress`, having started no step and touched no disk; dry
  runs take no lock, and the kernel drops the lock when the process exits,
  so a crashed install leaves no stale lock
  ([progress protocol](../specs/progress-protocol.md#stable-codes)).
- Space-constrained live environments (tmpfs/overlay roots) redirect
  scratch onto the target disk, carried from fisherman's
  `isSpaceConstrained` handling.
- TPM enrollment happens at install time against the deployed
  UKI's signed PCR 11 policy (firmware-independent). Firn deliberately does
  not use fisherman's PCR 7 first-boot staging: encrypted bootc must unlock
  before a staged first-boot unit could run.
- Release and distribution
  ([ADR-0017](../adr/0017-publish-debian-packages-through-apt-publisher.md)):
  a tag runs `.github/workflows/release.yml`, which creates the GitHub
  release, attests its assets' build provenance, and asks
  frostyard/apt-publisher to publish the `frostyard-firn` and
  `frostyard-firn-gui` `.deb` files to
  `https://repository.frostyard.org/debian/` (`trixie` and `forky`).
  apt-publisher refuses a release containing a package name its
  `config/producers.tsv` does not list for firn, so a new package is
  registered there before the first tag that ships it.
  apt-publisher then dispatches snosi's rebuild; the installer ISO installs
  its pinned firn version from `trixie`
  ([ADR-0010](../adr/0010-single-installer-iso-in-snosi.md)), with
  `frostyard-firn-gui` for its graphical boot entry (snosi
  [ADR-0022](https://github.com/frostyard/snosi/blob/main/docs/adr/0022-installer-graphical-and-console-boot-entries.md)). The nightly
  `dev` snapshot builds both packages but is never published to APT; it
  runs only after a successful `Tests` run that a push to `main` started.
  Every archive and package carries firn's `LICENSE` and `NOTICE` and the
  license and notice texts of the Go modules compiled into its binary
  ([ADR-0023](../adr/0023-ship-license-texts-and-third-party-notices-in-packages.md)):
  the deb at `/usr/share/doc/<package>/` (the GPL text as `copyright`, with
  `NOTICE` and `THIRD_PARTY_NOTICES`), the rpm (as `%license`) and the apk
  at `/usr/share/licenses/<package>/` (`LICENSE`, `NOTICE`,
  `THIRD_PARTY_NOTICES`). `scripts/third-party-notices.mjs` generates the
  committed `THIRD_PARTY_NOTICES` and `gui/THIRD_PARTY_NOTICES` from
  `go list -deps`; `make verify` and `make gui-check` fail when one is
  stale, and `cmd/firn-cli/release_packaging_contract_test.go` pins the
  package contents.

## References

- Rationale: [ADR-0003](../adr/0003-rewrite-fisherman-as-firn.md),
  [ADR-0004](../adr/0004-single-installer-scope-and-support-matrix.md),
  [ADR-0005](../adr/0005-toml-recipe-model.md),
  [ADR-0006](../adr/0006-install-time-offline-first-flatpaks.md),
  [ADR-0007](../adr/0007-tui-only-frontend-single-binary.md),
  [ADR-0012](../adr/0012-bootc-install-from-ram-installer.md),
  [ADR-0021](../adr/0021-graphical-installer-separate-executable.md),
  [ADR-0022](../adr/0022-draw-the-graphical-installer-with-frostui.md)
- Scope and contract: [ADR-0015 (Accepted)](../adr/0015-bootc-only-installer-scope.md),
  [ADR-0016 (Accepted)](../adr/0016-bootc-only-recipe-contract.md),
  [ADR-0018](../adr/0018-image-published-core-flatpaks-label.md),
  [roadmap Phase 9](../plans/roadmap.md#phase-9-proposed-post-cutoff-bootc-only-transition-bounded-cross-repo-not-started)
- Contracts: [specs/recipe-schema.md](../specs/recipe-schema.md),
  [specs/progress-protocol.md](../specs/progress-protocol.md),
  [specs/core-flatpaks-label.md](../specs/core-flatpaks-label.md)
- Release and distribution: [ADR-0017](../adr/0017-publish-debian-packages-through-apt-publisher.md),
  [ADR-0023](../adr/0023-ship-license-texts-and-third-party-notices-in-packages.md)
- Built in: [roadmap — Phases 1–7](../plans/roadmap.md); the graphical
  installer in [Phase 11](../plans/roadmap.md#phase-11-graphical-installer-medium-in-progress)
