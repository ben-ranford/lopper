import * as assert from "node:assert/strict";
import * as path from "node:path";
import * as vscode from "vscode";

import { analysisOptionPolicy } from "../../analysisArgs";
import { LopperRunner, type WorkspaceAnalysisRequest } from "../../lopperRunner";
import type { LopperReport } from "../../types";

const optionCases = [
  { options: { runtimeTracePath: "  trace data.ndjson  " }, args: ["--runtime-trace", "trace data.ndjson"] },
  { options: { runtimeTestCommand: "  inert fixture value  " }, args: ["--runtime-test-command", "inert fixture value"], oneShot: true },
  { options: { baselinePath: "  report baseline.json " }, args: ["--baseline", "report baseline.json"] },
  { options: { baselineStorePath: "  reports/store " }, args: ["--baseline-store", "reports/store"] },
  { options: { baselineKey: "  commit:abcd " }, args: ["--baseline-key", "commit:abcd"] },
  { options: { baselineLabel: "  release candidate " }, args: ["--baseline-label", "release candidate"] },
  { options: { saveBaseline: true }, args: ["--save-baseline"], oneShot: true },
] satisfies Array<{ options: WorkspaceAnalysisRequest; args: string[]; oneShot?: boolean }>;

suite("analysis option policy", () => {
  for (const option of optionCases) {
    test(`propagates ${option.args[0]} according to invocation purpose`, async () => {
      await checkInvocations(option.options, option.args, option.oneShot === true);
    });
  }

  test("preserves ordered option arguments for a one-shot request", async () => {
    const allOptions = Object.assign({}, ...optionCases.map((item) => item.options)) as WorkspaceAnalysisRequest;
    await checkInvocations(allOptions, optionCases.flatMap((item) => item.args), true);
  });

  test("the focused policy drops one-shot options but keeps trace and baseline arguments", () => {
    const options = {
      runtimeTracePath: " trace.ndjson ",
      runtimeTestCommand: " inert fixture value ",
      baselinePath: " baseline.json ",
      saveBaseline: true,
    };
    assert.deepEqual(analysisOptionPolicy(options, "focused", "python"), {
      args: ["--runtime-trace", "trace.ndjson", "--baseline", "baseline.json"],
      operations: ["python-runtime"],
      sideEffecting: false,
    });
  });

  test("runtime option capabilities follow the emitted arguments and language", () => {
    const options = { runtimeTestCommand: " inert fixture value " };
    assert.deepEqual(analysisOptionPolicy(options, "primary", "python").operations, ["python-runtime", "runtime-test"]);
    assert.deepEqual(analysisOptionPolicy(options, "export", "js-ts").operations, ["runtime-test"]);
    assert.deepEqual(analysisOptionPolicy(options, "focused", "python").operations, []);
    assert.deepEqual(analysisOptionPolicy({ runtimeTestCommand: "   " }, "apply", "python").operations, []);
  });

  test("omits blank options and permits focused analysis", async () => {
    await checkInvocations({
      runtimeTracePath: "  ",
      runtimeTestCommand: "\t  ",
      baselinePath: "  ",
      baselineStorePath: "\t",
      baselineKey: "  \t ",
      baselineLabel: " \t",
      saveBaseline: false,
    }, [], false);
  });
});

async function checkInvocations(
  options: WorkspaceAnalysisRequest,
  expectedArgs: string[],
  oneShot: boolean,
): Promise<void> {
  const folder = vscode.workspace.workspaceFolders?.[0];
  assert.ok(folder);
  const reports: string[][] = [];
  const exports: string[][] = [];
  const report: LopperReport = {
    dependencies: ["fixture-one", "fixture-two"].map((name) => ({
      name,
      language: "js-ts",
      usedExportsCount: 1,
      totalExportsCount: 2,
      usedPercent: 50,
    })),
  };
  const runner = new LopperRunner(
    { appendLine: () => undefined },
    { globalStorageUri: folder.uri } as vscode.ExtensionContext,
    {
      binaryLifecycle: {
        resolveBinaryPath: async () => path.join(folder.uri.fsPath, "inert-test-binary"),
      },
      binarySignature: async () => "inert-test-signature",
      featureSettings: () => ({ enable: [], disable: [] }),
      reportExecutor: {
        runReport: async (_binary, args) => {
          reports.push(args);
          return report;
        },
        runCommand: async (_binary, args) => {
          exports.push(args);
          return "inert fixture output";
        },
      },
    },
  );

  await runner.analyseWorkspace(folder, options);
  assert.equal(reports.length, oneShot ? 1 : 3);
  assert.equal(reports[0]?.includes("--suggest-only"), false);
  assert.deepEqual(featureArgs(reports[0]), expectedArgs);
  for (const args of reports.slice(1)) {
    assert.ok(args.includes("--suggest-only"));
    assert.deepEqual(featureArgs(args), expectedArgs);
  }

  assert.equal(await runner.exportWorkspace(folder, "json", options), "inert fixture output");
  assert.equal(exports.length, 1);
  assert.deepEqual(featureArgs(exports[0]), expectedArgs);

  await runner.applyCodemod(folder, "fixture-one", options);
  assert.equal(reports.length, oneShot ? 2 : 4);
  const applyArgs = reports.at(-1);
  assert.ok(applyArgs);
  assert.ok(applyArgs.includes("--apply-codemod") && applyArgs.includes("--apply-codemod-confirm"));
  assert.deepEqual(featureArgs(applyArgs), expectedArgs);
}

const featureFlagWidths = new Map(optionCases.map(({ args }) => [args[0], args.length]));

function featureArgs(args: string[]): string[] {
  return args.flatMap((arg, index) => args.slice(index, index + (featureFlagWidths.get(arg) ?? 0)));
}
