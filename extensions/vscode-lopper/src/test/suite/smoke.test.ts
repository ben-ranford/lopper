import * as assert from "node:assert/strict";
import { realpathSync } from "node:fs";
import { readFile } from "node:fs/promises";
import * as path from "node:path";
import { mock } from "node:test";
import * as vscode from "vscode";

import { deactivate } from "../../extension";

suite("vscode-lopper smoke", () => {
  const workspaceFolders = vscode.workspace.workspaceFolders ?? [];

  teardown(() => {
    deactivate();
  });

  test("refreshes diagnostics, hover details, and quick fixes", async function () {
    this.timeout(240_000);
    assert.ok(workspaceFolders.length >= 2, "expected a multi-root workspace");
    const primaryFolder = workspaceFolders[0];
    const secondaryFolder = workspaceFolders[1];
    assert.ok(primaryFolder, "expected primary workspace folder");
    assert.ok(secondaryFolder, "expected secondary workspace folder");
    const primaryFixtureUri = vscode.Uri.file(path.join(primaryFolder.uri.fsPath, "src", "index.ts"));
    const secondaryFixtureUri = vscode.Uri.file(path.join(secondaryFolder.uri.fsPath, "src", "index.ts"));
    const extension = vscode.extensions.getExtension("BenRanford.vscode-lopper");
    assert.ok(extension, "expected vscode-lopper extension");
    const api = await extension.activate();
    assert.equal(vscode.workspace.getConfiguration("lopper").get("language"), "auto");
    assert.equal(vscode.workspace.getConfiguration("lopper").get("scopeMode"), "package");

    const document = await vscode.workspace.openTextDocument(primaryFixtureUri);
    await vscode.window.showTextDocument(document);

    const blockedUri = vscode.Uri.file(path.join(primaryFolder.uri.fsPath, "linked-outside", "escape.ts"));
    const activeBeforeBlockedOpen = vscode.window.activeTextEditor?.document.uri.toString();
    await vscode.commands.executeCommand("lopper.openLocation", blockedUri.fsPath, 1, 1);
    assert.equal(vscode.window.activeTextEditor?.document.uri.toString(), activeBeforeBlockedOpen);
    assert.equal(
      vscode.workspace.textDocuments.some((item) => item.uri.toString() === blockedUri.toString()),
      false,
      "expected symlink-escaped location to remain unopened",
    );

    await vscode.commands.executeCommand("lopper.refreshWorkspace");
    assert.match(api.getLatestSummary(), /package/);
    const commands = await vscode.commands.getCommands(true);
    assert.ok(commands.includes("lopper.refreshWorkspace.repo"), "expected repo-scope refresh command");
    assert.ok(commands.includes("lopper.saveBaseline"), "expected baseline save command");
    assert.ok(commands.includes("lopper.exportAnalysis.csv"), "expected CSV export command");
    assert.ok(commands.includes("lopper.exportAnalysis.cyclonedx"), "expected CycloneDX export command");
    assert.ok(commands.includes("lopper.refreshWorkspace.runtime"), "expected runtime refresh command");
    assert.ok(commands.includes("lopper.applyCodemod"), "expected codemod apply command");

    const cyclonedxPath = path.join(primaryFolder.uri.fsPath, ".artifacts", "lopper-analysis.cdx.json");
    const restoreSaveDialog = stubSaveDialog(cyclonedxPath);
    try {
      await vscode.commands.executeCommand("lopper.exportAnalysis.cyclonedx", primaryFolder.uri.fsPath);
    } finally {
      restoreSaveDialog();
    }
    const cyclonedx = JSON.parse(await readFile(cyclonedxPath, "utf8")) as {
      bomFormat?: string;
      specVersion?: string;
    };
    assert.equal(cyclonedx.bomFormat, "CycloneDX");
    assert.equal(cyclonedx.specVersion, "1.6");

    const primaryDiagnostics = await waitForDiagnostics(primaryFixtureUri, 2);
    const unusedImportDiagnostic = primaryDiagnostics.find((item) => item.message.includes("unused"));
    assert.ok(unusedImportDiagnostic, "expected unused import diagnostic");

    const secondDocument = await vscode.workspace.openTextDocument(secondaryFixtureUri);
    await vscode.window.showTextDocument(secondDocument);

    await vscode.commands.executeCommand("lopper.refreshWorkspace");
    const secondaryDiagnostics = await waitForDiagnostics(secondaryFixtureUri, 2);
    const codemodDiagnostic = secondaryDiagnostics.find((item) => item.message.includes("safe import remediation"));
    assert.ok(codemodDiagnostic, "expected codemod diagnostic");

    const hovers = await vscode.commands.executeCommand<vscode.Hover[]>(
      "vscode.executeHoverProvider",
      primaryFixtureUri,
      new vscode.Position(0, 10),
    );
    assert.ok(hovers && hovers.length > 0, "expected hover content");
    const hoverText = hovers
      .flatMap((hover) => hover.contents)
      .map((content) => (content instanceof vscode.MarkdownString ? content.value : String(content)))
      .join("\n");
    const normalizedHoverText = hoverText
      .replaceAll(String.raw`\-`, "-")
      .replaceAll("&nbsp;", " ");
    assert.match(normalizedHoverText, /scope-lib/);
    assert.match(normalizedHoverText, /Used exports:/);
    assert.match(normalizedHoverText, /License:/);
    assert.match(normalizedHoverText, /Provenance:/);
    assert.match(normalizedHoverText, /unknown/i);

    const pythonFixtureUri = vscode.Uri.file(path.join(secondaryFolder.uri.fsPath, "src", "runtime.py"));
    const pythonTracePath = path.join(secondaryFolder.uri.fsPath, ".artifacts", "python-runtime.ndjson");
    const pythonConfiguration = vscode.workspace.getConfiguration("lopper", secondaryFolder.uri);
    await pythonConfiguration.update("language", "python", vscode.ConfigurationTarget.WorkspaceFolder);
    await pythonConfiguration.update("runtimeTracePath", pythonTracePath, vscode.ConfigurationTarget.WorkspaceFolder);
    const pythonDocument = await vscode.workspace.openTextDocument(pythonFixtureUri);
    await vscode.window.showTextDocument(pythonDocument);
    await vscode.commands.executeCommand("lopper.refreshWorkspace.runtime", secondaryFolder.uri.fsPath);
    assert.match(api.getLatestSummary(), /package/);

    const quickFixes = await waitForCodeActions(primaryFixtureUri, new vscode.Range(0, 0, 0, 10));
    assert.ok(quickFixes && quickFixes.length > 0, "expected quick fixes");
    const codeAction = quickFixes.find(
      (item): item is vscode.CodeAction =>
        item instanceof vscode.CodeAction && item.title.includes("scope-lib/chunk"),
    );
    assert.ok(codeAction?.edit, "expected subpath import code action");

    const realpath = realpathSync.native;
    const mockedRealpath = mock.method(realpathSync, "native", (target: string) => {
      if (target === primaryFixtureUri.fsPath) {
        throw Object.assign(new Error("fixture file became unavailable"), { code: "EACCES" });
      }
      return realpath(target);
    });
    try {
      const staleActions = await vscode.commands.executeCommand<(vscode.CodeAction | vscode.Command)[]>(
        "vscode.executeCodeActionProvider",
        primaryFixtureUri,
        new vscode.Range(0, 0, 0, 10),
      );
      assert.equal(staleActions?.some((action) =>
        action.title.includes("scope-lib/chunk") || action.title.includes("Apply Lopper codemod")), false);

      await vscode.commands.executeCommand("lopper.refreshWorkspace.force", primaryFolder.uri.fsPath);
      assert.equal(vscode.languages.getDiagnostics(primaryFixtureUri).some((item) => item.source === "lopper"), false);
      assert.ok(vscode.languages.getDiagnostics(secondaryFixtureUri).some((item) => item.source === "lopper"));
    } finally {
      mockedRealpath.mock.restore();
    }

    await vscode.commands.executeCommand("lopper.refreshWorkspace.force", primaryFolder.uri.fsPath);
    const recoveredActions = await waitForCodeActions(primaryFixtureUri, new vscode.Range(0, 0, 0, 10));
    const recoveredFix = recoveredActions.find(
      (item): item is vscode.CodeAction =>
        item instanceof vscode.CodeAction && item.title.includes("scope-lib/chunk"),
    );
    assert.ok(recoveredFix?.edit, "expected quick fix after filesystem recovery");
    const editApplied = await vscode.workspace.applyEdit(recoveredFix.edit);
    assert.equal(editApplied, true, "expected code action edit to apply");

    const updatedText = document.getText();
    assert.match(updatedText, /import chunk from "scope-lib\/chunk";/);
  });
});

function stubSaveDialog(filePath: string): () => void {
  const original = vscode.window.showSaveDialog;
  const originalInformation = vscode.window.showInformationMessage;
  (vscode.window as typeof vscode.window & { showSaveDialog: typeof vscode.window.showSaveDialog }).showSaveDialog =
    (async () => vscode.Uri.file(filePath)) as typeof vscode.window.showSaveDialog;
  (vscode.window as typeof vscode.window & { showInformationMessage: typeof vscode.window.showInformationMessage }).showInformationMessage =
    (async () => undefined) as typeof vscode.window.showInformationMessage;
  return () => {
    (vscode.window as typeof vscode.window & { showSaveDialog: typeof vscode.window.showSaveDialog }).showSaveDialog = original;
    (vscode.window as typeof vscode.window & { showInformationMessage: typeof vscode.window.showInformationMessage }).showInformationMessage = originalInformation;
  };
}

async function waitForDiagnostics(uri: vscode.Uri, minimumCount: number): Promise<readonly vscode.Diagnostic[]> {
  const timeoutAt = Date.now() + 20_000;
  while (Date.now() < timeoutAt) {
    const diagnostics = vscode.languages.getDiagnostics(uri);
    if (diagnostics.length >= minimumCount) {
      return diagnostics;
    }
    await new Promise((resolve) => setTimeout(resolve, 250));
  }
  return vscode.languages.getDiagnostics(uri);
}

async function waitForCodeActions(
  uri: vscode.Uri,
  range: vscode.Range,
): Promise<(vscode.CodeAction | vscode.Command)[]> {
  const timeoutAt = Date.now() + 20_000;
  let lastError: unknown;
  while (Date.now() < timeoutAt) {
    try {
      const actions = await vscode.commands.executeCommand<(vscode.CodeAction | vscode.Command)[]>(
        "vscode.executeCodeActionProvider",
        uri,
        range,
      );
      if ((actions?.length ?? 0) > 0) {
        return actions;
      }
    } catch (error) {
      lastError = error;
      if (!isCanceledError(error)) {
        throw error;
      }
    }
    await new Promise((resolve) => setTimeout(resolve, 250));
  }
  if (lastError) {
    throw lastError;
  }
  return [];
}

function isCanceledError(error: unknown): boolean {
  const message = error instanceof Error ? error.message : String(error);
  return message.includes("Canceled");
}
