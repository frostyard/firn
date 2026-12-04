// Guards the local gate (#183): `make ci` is the 1 local gate (core ADR-0083),
// so it must reach every check that `.github/workflows/ci.yml` runs on a pull
// request, and CI must run every part of it (core ADR-0073). `ci` is an
// aggregate of `ci-core` (the root module), `gui-check` and
// `e2e-harness-syntax`; the workflow runs each of the 3 targets as its own
// job, so a failure names the target that failed.
//
// The E2E harnesses need root, KVM and a VM, so hosted CI may only parse them.
// These cases hold that parsing to `bash -n`, 1 file per recipe line, with the
// failure of each position propagated: a target that ran a harness, dropped a
// file, batched the 3 into 1 command or lost an exit status would otherwise
// pass the required `E2E Harness Syntax` check. All cases are offline and
// write only under a temporary directory (and the fake `bash` of the first
// case, which records calls instead of parsing).
import { test } from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { chmodSync, cpSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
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

// A scratch copy of the Makefile and the harnesses, so a case can break 1 file
// without touching the checkout.
function scratch() {
  const dir = mkdtempSync(join(tmpdir(), "firn-ci-gate-"));
  cpSync(join(root, "Makefile"), join(dir, "Makefile"));
  mkdirSync(join(dir, "test"));
  for (const file of harnesses) cpSync(join(root, file), join(dir, file));
  return dir;
}

test("make e2e-harness-syntax parses each harness once, with bash -n only", () => {
  const dir = mkdtempSync(join(tmpdir(), "firn-ci-gate-bash-"));
  const log = join(dir, "calls.log");
  try {
    // The fake bash records its arguments and fails on a parse request, so a
    // target that ran a harness or batched the files is visible.
    writeFileSync(
      join(dir, "bash"),
      ["#!/bin/sh", `printf '%s\\n' "$*" >> '${log}'`, "exit 0", ""].join("\n"),
    );
    chmodSync(join(dir, "bash"), 0o755);
    const result = spawnSync(make, ["--no-print-directory", "-C", root, "e2e-harness-syntax"], {
      encoding: "utf8",
      env: { ...process.env, PATH: `${dir}:${process.env.PATH}` },
    });
    assert.equal(result.status, 0, `make e2e-harness-syntax failed:\n${result.stdout}${result.stderr}`);
    const calls = existsSync(log) ? readFileSync(log, "utf8").trim().split("\n") : [];
    // Exactly 1 `bash -n` per harness: no fewer (a dropped file), no more (a
    // second pass), and nothing but `-n` (a harness actually run).
    assert.deepEqual(calls, harnesses.map((file) => `-n ${file}`));
  } finally {
    rmSync(dir, { recursive: true, force: true });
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

test("invalid Bash in each harness position fails the target and runs nothing", () => {
  for (const failing of harnesses) {
    const dir = scratch();
    const marker = join(dir, "ran");
    try {
      // Valid lines first, then the marker, then a parse error: `bash -n` never
      // reaches the marker, and the error names the file it was parsing.
      writeFileSync(
        join(dir, failing),
        `${readFileSync(join(dir, failing), "utf8")}\n: > '${marker}'\nif [ -n x ]; then\n`,
      );
      const result = spawnSync(make, ["--no-print-directory", "-C", dir, "e2e-harness-syntax"], {
        encoding: "utf8",
      });
      assert.notEqual(result.status, 0, `${failing}: invalid Bash passed e2e-harness-syntax`);
      assert.match(
        `${result.stdout}${result.stderr}`,
        new RegExp(`${failing.replaceAll(".", "\\.")}: line \\d+: syntax error`),
        `${failing}: the failure does not name the file`,
      );
      assert.equal(existsSync(marker), false, `${failing}: the target ran the harness instead of parsing it`);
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

test("the workflow runs each prerequisite of make ci and no other shell check", () => {
  // ci.yml may spread `make ci` over its jobs (core ADR-0073): every
  // prerequisite of `ci:` is a `run:` command `make <target>`, and the `ci`
  // recipe is empty, so nothing else has to appear.
  const runs = [...workflow.matchAll(/^\s+run: (.+)$/gm)].map((match) => match[1].trim());
  for (const target of ["ci-core", "gui-check", "e2e-harness-syntax"]) {
    assert.ok(
      runs.some((run) => new RegExp(`^make ${target}(\\s|$)`).test(run)),
      `ci.yml has no \`run: make ${target}\` step`,
    );
  }
  // The syntax job calls the shared target: no step parses a harness itself.
  for (const run of runs) assert.doesNotMatch(run, /bash -n/, `ci.yml still parses a harness inline: ${run}`);
  assert.equal(runs.includes("bash -n test/e2e-bootc-secure.sh test/e2e-bootc.sh test/e2e-tui.sh"), false);
  // The root gate still gets the pull request's base commit for the
  // corrections records check.
  assert.ok(runs.some((run) => run === 'make ci-core BASE="$BASE"'), "Repository gate lost BASE");
});

test("the workflow name, triggers, job IDs and check names are preserved", () => {
  assert.match(workflow, /^name: Tests$/m);
  assert.match(workflow, /^on:\n(?: {2}.*\n)*? {2}push:\n {4}branches: \[main\]\n/m);
  assert.match(workflow, /^ {2}pull_request:\n {4}branches: \[main\]\n/m);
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
