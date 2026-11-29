// Guards .github/dependabot.yml against frostyard/core ADR-0089, ADR-0075,
// and repository baseline row B13. Read-only: it writes nothing.
// The guard needs `package-ecosystem` as the first key of each entry.
import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync, readFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const config = readFileSync(join(root, ".github/dependabot.yml"), "utf8");

function scalar(value) {
  return value.trim().replace(/^(["'])(.*)\1$/, "$2");
}

// Read the block form used by this file, not arbitrary YAML.
function parseEntries(text) {
  const entries = [];
  const preamble = [];
  let lines = preamble;
  for (const raw of text.split(/\r?\n/)) {
    const line = raw.replace(/\s+#.*$/, "").trimEnd();
    if (!line || /^\s*#/.test(line)) continue;
    const start = /^  - package-ecosystem:(.*)$/.exec(line);
    if (start) {
      lines = [];
      entries.push({ ecosystem: scalar(start[1]), lines });
    } else {
      lines.push(line);
    }
  }
  return { entries, preamble };
}

function blockBodies(lines, key) {
  const header = new RegExp(`^    ${key}:[ ]*$`);
  const bodies = [];
  for (let i = 0; i < lines.length; i++) {
    if (!header.test(lines[i])) continue;
    const body = [];
    for (let j = i + 1; j < lines.length && /^ {6}/.test(lines[j]); j++) {
      body.push(lines[j]);
    }
    bodies.push(body);
  }
  return bodies;
}

function directoryValue(entry) {
  return /^    directory:(.*)$/m.exec(entry.lines.join("\n"));
}

function entryDirectories(entry) {
  const single = directoryValue(entry);
  if (single) return [scalar(single[1])];
  const [body = []] = blockBodies(entry.lines, "directories");
  return body.map((line) => /^      - (.*)$/.exec(line)).filter(Boolean)
    .map((item) => scalar(item[1]));
}

function dependabotGaps(text) {
  const { entries, preamble } = parseEntries(text);
  const gaps = [];
  if (!entries.length) gaps.push("no package-ecosystem entries");
  const items = text.split(/\r?\n/).filter((line) => /^  - /.test(line)).length;
  if (items !== entries.length) {
    gaps.push(`Dependabot: every updates entry must start with package-ecosystem (found ${items} items, ${entries.length} entries)`);
  }

  function checkForbiddenKeys(lines, prefix) {
    for (const line of lines) {
      const key = /^\s*(?:-\s+)?(["']?)(group-by|applies-to)\1\s*:/.exec(line);
      if (key) gaps.push(`${prefix}${key[2]} is not allowed`);
    }
  }

  checkForbiddenKeys(preamble, "");
  const seen = new Set();
  for (const { ecosystem, lines } of entries) {
    if (seen.has(ecosystem)) gaps.push(`${ecosystem}: duplicate package-ecosystem entry`);
    seen.add(ecosystem);
    checkForbiddenKeys(lines, `${ecosystem}: `);

    const schedules = blockBodies(lines, "schedule");
    const [schedule] = schedules;
    if (!schedule) {
      gaps.push(`${ecosystem}: missing schedule`);
    } else {
      const interval = /^ {6,}interval:(.*)$/.exec(schedule[0]);
      if (schedules.length !== 1 || schedule.length !== 1 || !interval || scalar(interval[1]) !== "monthly") {
        const found = schedules.flat().map((line) => line.trim()).join(", ");
        gaps.push(`${ecosystem}: schedule must contain only interval: monthly (found ${found || "no keys"})`);
      }
    }

    const groups = blockBodies(lines, "groups");
    const [group = []] = groups;
    if (groups.length !== 1 || group.length !== 2 ||
        !/^ {6}\S[^:]*:$/.test(group[0]) ||
        !/^ {7,}patterns:\s*\[\s*(["'])\*\1\s*\]$/.test(group[1])) {
      gaps.push(`${ecosystem}: groups must contain exactly one group with only patterns: ["*"]`);
    }
  }
  return gaps;
}

test("Dependabot uses monthly schedules and one catch-all group per ecosystem", () => {
  assert.deepStrictEqual(dependabotGaps(config), []);
});

test("the gomod entry covers both Firn Go modules in directories", () => {
  const { entries } = parseEntries(config);
  const [gomod] = entries.filter((entry) => entry.ecosystem === "gomod");
  assert.ok(gomod, "missing gomod entry");
  assert.equal(directoryValue(gomod), null, "gomod must use directories, not directory");
  assert.deepStrictEqual(entryDirectories(gomod), ["/", "/gui"]);
  for (const manifest of ["go.mod", "gui/go.mod"]) {
    assert.ok(existsSync(join(root, manifest)), `${manifest} does not exist`);
  }
});

const valid = `version: 2
updates:
  - package-ecosystem: "github-actions" # actions in this repository
    directory: "/"
    schedule:
      interval: monthly
    groups:
      actions:
        patterns: ["*"]

  # group-by: a comment, not a key
  - package-ecosystem: 'gomod'
    directories:
      - '/'
      - '/x' # second module
    schedule:
      interval: 'monthly'
    groups:
      gomod:
        patterns: ['*'] # catch all
`;

test("accepts a valid config with two ecosystems and multiple Go directories", () => {
  assert.deepStrictEqual(dependabotGaps(valid), []);
  assert.deepStrictEqual(parseEntries(valid).entries.map(entryDirectories), [["/"], ["/", "/x"]]);
});

test("rejects an updates entry that starts with directory", () => {
  const fixture = valid + `  - directory: "/y"
    package-ecosystem: npm
    schedule:
      interval: monthly
    groups:
      npm:
        patterns: ["*"]
`;
  assert.match(dependabotGaps(fixture).join("\n"), /must start with package-ecosystem/);
});

test("rejects a quoted group-by key", () => {
  const fixture = valid.replace('patterns: ["*"]', 'patterns: ["*"]\n        "group-by": dependency-name');
  assert.ok(dependabotGaps(fixture).includes("github-actions: group-by is not allowed"));
});

const invalid = [
  ["unquoted weekly interval", valid.replace("interval: monthly", "interval: weekly")],
  ["quoted weekly interval", valid.replace("interval: monthly", 'interval: "weekly"')],
  ["an extra schedule key", valid.replace("interval: monthly", 'interval: monthly\n      day: "monday"')],
  ["duplicate gomod entries", valid.replace("      - '/x' # second module\n", "") + `  - package-ecosystem: "gomod"
    directories:
      - '/gui'
    schedule:
      interval: monthly
    groups:
      gomod:
        patterns: ["*"]
`],
  ["no entries", valid.slice(0, valid.indexOf("  - package-ecosystem:"))],
  ["group-by", valid.replace('patterns: ["*"]', 'patterns: ["*"]\n        group-by: dependency-name')],
  ["applies-to", valid.replace('patterns: ["*"]', 'patterns: ["*"]\n        applies-to: security-updates')],
  ["two groups", valid.replace('patterns: ["*"]', 'patterns: ["*"]\n      other:\n        patterns: ["*"]')],
  ["no schedule", valid.replace("    schedule:\n      interval: monthly\n", "")],
];

for (const [name, fixture] of invalid) {
  test(`rejects ${name}`, () => {
    assert.ok(dependabotGaps(fixture).length > 0, `expected a gap for ${name}`);
  });
}
