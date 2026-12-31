// Guards the local gate (#183): `make ci` is the 1 local gate (core ADR-0083),
// so it must reach every local check that `.github/workflows/ci.yml` runs on a
// pull request, and CI must run every part of it (core ADR-0073). `ci` is an
// aggregate of `ci-core` (the root module), `gui-check` and
// `e2e-harness-syntax`; the workflow runs each of the 3 targets as its own
// job, so a failure names the target that failed.
//
// The E2E harnesses need root, KVM and a VM, so hosted CI may only parse them.
// These cases hold that parsing to `bash -n`, 1 file per recipe line, with the
// failure of each position propagated: a target that ran a harness, dropped a
// file, batched the 3 into 1 command or lost an exit status would otherwise
// pass the required `E2E Harness Syntax` check.
//
// Every case that runs a target runs the real Makefile in a scratch copy
// whose 3 harness paths hold harmless synthetic scripts, never the checkout's
// installer harnesses: a regression that executed a harness would then only
// touch fixtures, and the case fails because a fixture marker appeared. The
// production harnesses are parsed without executing anything (a direct
// `bash -n` here, `make e2e-harness-syntax` inside `make ci`).
import { test } from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { chmodSync, cpSync, existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");
// The 3 harnesses the syntax target names, in the order its recipe checks them.
const harnesses = ["test/e2e-bootc-secure.sh", "test/e2e-bootc.sh", "test/e2e-tui.sh"];
const makefile = readFileSync(join(root, "Makefile"), "utf8");
const workflow = readFileSync(join(root, ".github/workflows/ci.yml"), "utf8");

const make = spawnSync("sh", ["-c", "command -v make"], { encoding: "utf8" }).stdout.trim();
assert.ok(make, "make must be on PATH");

function makefileTarget(name) {
  const lines = makefile.split("\n");
  const start = lines.findIndex((line) => line.startsWith(`${name}:`));
  assert.notEqual(start, -1, `the Makefile has no ${name} target`);
  const recipe = [];
  for (let i = start + 1; i < lines.length; i++) {
    if (!lines[i].startsWith("\t")) break;
    recipe.push(lines[i].slice(1));
  }
  return { line: lines[start], recipe };
}

// A fixture harness: if anything executes it, it can only leave a marker under
// $FIRN_CI_GATE_MARKERS (an absolute path the case passes in its environment)
// and print a line. It touches no disk device, no root, no VM.
function fixtureScript(index) {
  return [
    "#!/bin/sh",
    "# Test fixture for test/ci-gate.test.mjs: a stand-in for an E2E harness.",
    'printf "synthetic harness %s ran\\n" "$0"',
    `: > "$FIRN_CI_GATE_MARKERS/harness-${index + 1}"`,
    "",
  ].join("\n");
}

// A scratch copy of the real Makefile whose harness paths hold fixtures. A case
// can break 1 fixture without touching the checkout, and the checkout's
// installer harnesses are never present to be run by a regression.
function fixtures() {
  const dir = mkdtempSync(join(tmpdir(), "firn-ci-gate-"));
  cpSync(join(root, "Makefile"), join(dir, "Makefile"));
  const markers = join(dir, "markers");
  mkdirSync(markers);
  mkdirSync(join(dir, "test"));
  harnesses.forEach((file, index) => {
    writeFileSync(join(dir, file), fixtureScript(index));
    // Executable on purpose: a direct-execution regression must be able to run
    // the fixture, so the case proves the fixture ran instead of the harness.
    chmodSync(join(dir, file), 0o755);
  });
  return { dir, markers };
}

function fixtureMarkers(markers) {
  return existsSync(markers) ? readdirSync(markers).sort() : [];
}

test("the production harnesses parse with bash -n", () => {
  // Parsed directly, never through the Makefile target: a regression that made
  // that target execute a harness would otherwise start a real installer
  // script here, before the synthetic-fixture cases run. `bash -n` only
  // parses, so this proof cannot run anything; the target itself is exercised
  // in scratch by the fixture cases below, and `make ci` parses these files
  // when it runs the target for real.
  for (const file of harnesses) {
    const result = spawnSync("bash", ["-n", join(root, file)], { encoding: "utf8" });
    assert.equal(result.status, 0, `${file} does not parse:\n${result.stderr}`);
  }
});

test("the target makes 1 bash -n call per harness and starts no fixture", () => {
  const { dir, markers } = fixtures();
  const bashDir = mkdtempSync(join(tmpdir(), "firn-ci-gate-bash-"));
  const log = join(bashDir, "calls.log");
  try {
    // The fake bash records its arguments in $FAKE_BASH_LOG (an absolute path
    // from the environment, so the script needs no quoting of its own) and
    // exits 0 without parsing anything. A target that ran a fixture or batched
    // the files is visible in the recording.
    writeFileSync(
      join(bashDir, "bash"),
      [
        "#!/bin/sh",
        'printf "%s\\n" "$*" >> "$FAKE_BASH_LOG"',
        "exit 0",
        "",
      ].join("\n"),
    );
    chmodSync(join(bashDir, "bash"), 0o755);
    const result = spawnSync(make, ["--no-print-directory", "-C", dir, "e2e-harness-syntax"], {
      encoding: "utf8",
      env: {
        ...process.env,
        PATH: `${bashDir}:${process.env.PATH}`,
        FAKE_BASH_LOG: log,
        FIRN_CI_GATE_MARKERS: markers,
      },
    });
    assert.equal(result.status, 0, `make e2e-harness-syntax failed:\n${result.stdout}${result.stderr}`);
    const calls = existsSync(log) ? readFileSync(log, "utf8").trim().split("\n") : [];
    // Exactly 1 `bash -n` per harness: no fewer (a dropped file), no more (a
    // second pass), and nothing but `-n` (a harness actually run).
    assert.deepEqual(calls, harnesses.map((file) => `-n ${file}`));
    // No fixture executed: the target parses, it does not run.
    assert.deepEqual(fixtureMarkers(markers), []);
  } finally {
    rmSync(dir, { recursive: true, force: true });
    rmSync(bashDir, { recursive: true, force: true });
  }
});

test("the target checks exactly the 3 harnesses, 1 bash -n per recipe line", () => {
  const { recipe } = makefileTarget("e2e-harness-syntax");
  assert.deepEqual(recipe, harnesses.map((file) => `bash -n ${file}`));
  // No other target parses or runs a harness behind the guard's back (recipe
  // lines only: these tests and the comments explain `bash -n` by name).
  const commandLines = makefile.split("\n").filter((line) => /bash -n/.test(line) && !/^\s*#/.test(line));
  assert.equal(commandLines.length, 3, `bash -n appears outside e2e-harness-syntax:\n${commandLines.join("\n")}`);
});

test("invalid Bash in each harness position fails the target and runs no fixture", () => {
  for (const [index, failing] of harnesses.entries()) {
    const { dir, markers } = fixtures();
    try {
      // Valid lines first, then a fixture marker, then a parse error: `bash -n`
      // never reaches the marker, and the error names the file it parsed. Only
      // this fixture is malformed; the other 2 stay valid.
      writeFileSync(
        join(dir, failing),
        `${fixtureScript(index)}\nif [ -n x ]; then\n`,
      );
      const result = spawnSync(make, ["--no-print-directory", "-C", dir, "e2e-harness-syntax"], {
        encoding: "utf8",
        env: { ...process.env, FIRN_CI_GATE_MARKERS: markers },
      });
      assert.notEqual(result.status, 0, `${failing}: invalid Bash passed e2e-harness-syntax`);
      assert.match(
        `${result.stdout}${result.stderr}`,
        new RegExp(`${failing.replaceAll(".", "\\.")}: line \\d+: syntax error`),
        `${failing}: the failure does not name the file`,
      );
      // Nothing ran, not even a fixture: parsing only, and the failing file
      // did not stop the check from reaching an earlier one's parse.
      assert.deepEqual(fixtureMarkers(markers), [], `${failing}: the target ran a fixture instead of parsing it`);
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  }
});

test("make ci is a prerequisites-only aggregate of its 3 targets", () => {
  const { line, recipe } = makefileTarget("ci");
  assert.equal(line, "ci: ci-core gui-check e2e-harness-syntax");
  // A recipe command here would have to be a `run:` command of ci.yml too
  // (core ADR-0073); the aggregate stays prerequisites-only.
  assert.deepEqual(recipe, []);
  // ci-core keeps the root module's gate, and gui-check its own.
  assert.match(makefileTarget("ci-core").recipe.join("\n"), /--no-print-directory verify/);
  assert.match(makefileTarget("gui-check").recipe.join("\n"), /cd gui && \$\(GO\) test/);
});

test("a dry run of make ci reaches the root gate, the GUI gate and the syntax check", () => {
  const result = spawnSync(make, ["--no-print-directory", "-C", root, "-n", "ci"], {
    encoding: "utf8",
  });
  assert.equal(result.status, 0, `make -n ci failed:\n${result.stdout}${result.stderr}`);
  const planned = result.stdout;
  // The root module's gate: verify, which the corrections records check and
  // coverage follow (the recipe of ci-core, not a second copy of it).
  assert.match(planned, /make --no-print-directory verify/);
  assert.match(planned, /check-corrections\.mjs/);
  // The graphical installer's gate, which needs Pango and Cairo.
  assert.match(planned, /cd gui && golangci-lint run \.\/\.\.\./);
  assert.match(planned, /cd gui && .*test \.\/\.\.\./);
  // Each harness, parsed and not run.
  for (const file of harnesses) assert.match(planned, new RegExp(`bash -n ${file.replaceAll(".", "\\.")}`));
});

// Read the block form used by ci.yml, not arbitrary YAML. Only look at `run`
// and `if` on the step itself, not nested fields or a multiline shell script.
function workflowSteps(jobID) {
  const job = workflow.split(/^ {2}(?=[\w-]+:)/m).find((block) => block.startsWith(`${jobID}:`));
  const steps = job?.split(/^ {4}steps:[ \t]*$/m)[1] ?? "";
  return steps.split(/^ {6}- /m).slice(1).map((step) => {
    const fields = [...step.matchAll(/^(?: {8})?(run|if):[ \t]*(.+)$/gm)];
    return Object.fromEntries(fields.map(([, key, value]) => [key, value.trim()]));
  });
}

test("the workflow runs each prerequisite of make ci in its own job", () => {
  // Each prerequisite of `ci:` runs in its expected job (core ADR-0073).
  const targets = { gate: "ci-core", gui: "gui-check", "e2e-harness-syntax": "e2e-harness-syntax" };
  for (const [job, target] of Object.entries(targets)) {
    const command = new RegExp(`^make ${target}(\\s|$)`);
    const targetSteps = workflowSteps(job).filter((step) => command.test(step.run ?? ""));
    assert.ok(targetSteps.length > 0, `ci.yml job ${job} has no \`run: make ${target}\` step`);
    const enabled = targetSteps.filter((step) => !/^false(?:[ \t]+#.*)?$/.test(step.if ?? ""));
    assert.ok(enabled.length > 0, `ci.yml job ${job} disables \`make ${target}\` with \`if: false\``);
    // The root gate still gets the pull request's base commit for the
    // corrections records check.
    if (job === "gate") {
      assert.ok(enabled.some((step) => step.run === 'make ci-core BASE="$BASE"'), "Repository gate lost BASE");
    }
  }
  const runs = [...workflow.matchAll(/^\s+run: (.+)$/gm)].map((match) => match[1].trim());
  // The syntax job calls the shared target: no step parses a harness itself.
  for (const run of runs) assert.doesNotMatch(run, /bash -n/, `ci.yml still parses a harness inline: ${run}`);
  assert.equal(runs.includes("bash -n test/e2e-bootc-secure.sh test/e2e-bootc.sh test/e2e-tui.sh"), false);
});

test("the workflow name, triggers, job IDs and check names are preserved", () => {
  assert.match(workflow, /^name: Tests$/m);
  assert.match(workflow, /^on:\n(?: {2}.*\n)*? {2}push:\n {4}branches: \[main\]\n/m);
  // Pull requests into the mygo-1.0 port branch get the same checks; push
  // stays main-only (cmd/firn-cli/port_branch_workflow_contract_test.go).
  assert.match(workflow, /^ {2}pull_request:\n(?: {4}#.*\n)* {4}branches: \[main, mygo-1\.0\]\n/m);
  assert.match(workflow, /^ {2}merge_group:$/m);
  // The ruleset requires these job names (core ADR-0076); each keeps its ID.
  const jobs = { gate: "Repository gate", gui: "Graphical installer gate", security: "Security Scan", "unit-test": "Unit Tests", "e2e-harness-syntax": "E2E Harness Syntax" };
  for (const [id, name] of Object.entries(jobs)) {
    assert.match(workflow, new RegExp(`^ {2}${id}:\\n {4}name: ${name}$`, "m"), `job ${id} lost its name`);
  }
  // Merge queue and Codecov upload are part of the gate, not a courtesy.
  assert.match(workflow, /use_oidc: true/);
  assert.match(workflow, /fail_ci_if_error: true/);
});
