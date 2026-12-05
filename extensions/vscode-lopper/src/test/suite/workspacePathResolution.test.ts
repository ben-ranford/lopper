import * as assert from "node:assert/strict";
import { realpathSync } from "node:fs";
import { mkdir, mkdtemp, rm, symlink, writeFile } from "node:fs/promises";
import * as os from "node:os";
import * as path from "node:path";
import { mock } from "node:test";
import * as vscode from "vscode";

import { __testing } from "../../extension";

suite("workspace path resolution", () => {
  test("preserves the remote workspace URI for available paths", async () => {
    const workspacePath = await mkdtemp(path.join(os.tmpdir(), "lopper-remote-paths-"));
    const uri = vscode.Uri.file(workspacePath).with({ scheme: "vscode-remote", authority: "ssh-remote+test" });
    const folder: vscode.WorkspaceFolder = { uri, name: "Remote workspace", index: 0 };
    const relativePath = "src/new file.ts";
    const realpath = realpathSync.native;

    try {
      await mkdir(path.join(workspacePath, "src"));
      const expected = vscode.Uri.joinPath(folder.uri, relativePath);
      const missing = __testing.resolveWorkspaceFileUri(folder, relativePath);
      assert.equal(missing?.toString(), expected.toString());
      await writeFile(path.join(workspacePath, relativePath), "", "utf8");
      assert.equal(__testing.resolveWorkspaceFileUri(folder, relativePath)?.toString(), expected.toString());
      assert.equal(__testing.resolveWorkspaceFileUri(folder, "../outside.ts"), undefined);

      const mockedRealpath = mock.method(realpathSync, "native", (target: string) => {
        if (target === expected.fsPath) {
          throw Object.assign(new Error("fixture path unavailable"), { code: "EACCES" });
        }
        return realpath(target);
      });
      try {
        assert.equal(__testing.resolveWorkspaceFileUri(folder, relativePath), undefined);
      } finally {
        mockedRealpath.mock.restore();
      }
    } finally {
      await rm(workspacePath, { recursive: true, force: true });
    }
  });

  test("rejects symlinked files that resolve outside the workspace root", async () => {
    const tempRoot = await mkdtemp(path.join(os.tmpdir(), "lopper-workspace-paths-"));
    const workspaceRoot = path.join(tempRoot, "workspace");
    const outsideRoot = path.join(tempRoot, "outside");
    const escapedFilePath = path.join(workspaceRoot, "linked-outside", "escape.ts");

    try {
      await mkdir(workspaceRoot, { recursive: true });
      await mkdir(outsideRoot, { recursive: true });
      await writeFile(path.join(outsideRoot, "escape.ts"), "export const escaped = true;\n", "utf8");
      await symlink(outsideRoot, path.join(workspaceRoot, "linked-outside"));

      assert.equal(__testing.isPathInsideWorkspace(escapedFilePath, workspaceRoot), false);
      assert.equal(__testing.resolveWorkspaceFilePath(workspaceRoot, "linked-outside/escape.ts"), undefined);
    } finally {
      await rm(tempRoot, { recursive: true, force: true });
    }
  });

  test("rejects dangling workspace links and their missing descendants", async () => {
    const workspaceRoot = await mkdtemp(path.join(os.tmpdir(), "lopper-workspace-paths-"));
    const folder: vscode.WorkspaceFolder = { uri: vscode.Uri.file(workspaceRoot), name: "Workspace", index: 0 };

    try {
      await symlink(
        path.join(workspaceRoot, "missing-target"),
        path.join(workspaceRoot, "broken-link"),
        process.platform === "win32" ? "junction" : "dir",
      );
      assert.equal(__testing.resolveWorkspaceFileUri(folder, "broken-link"), undefined);
      assert.equal(__testing.resolveWorkspaceFileUri(folder, "broken-link/missing/file.ts"), undefined);
    } finally {
      await rm(workspaceRoot, { recursive: true, force: true });
    }
  });

  test("allows symlinked workspace roots when resolved files stay inside the workspace", async () => {
    const tempRoot = await mkdtemp(path.join(os.tmpdir(), "lopper-workspace-paths-"));
    const realWorkspaceRoot = path.join(tempRoot, "real-workspace");
    const workspaceRoot = path.join(tempRoot, "workspace-link");
    const lexicalFilePath = path.join(workspaceRoot, "src", "index.ts");

    try {
      await mkdir(path.join(realWorkspaceRoot, "src"), { recursive: true });
      await writeFile(path.join(realWorkspaceRoot, "src", "index.ts"), "export const inside = true;\n", "utf8");
      await symlink(realWorkspaceRoot, workspaceRoot);

      assert.equal(__testing.isPathInsideWorkspace(lexicalFilePath, workspaceRoot), true);
      assert.equal(__testing.resolveWorkspaceFilePath(workspaceRoot, "src/index.ts"), lexicalFilePath);
    } finally {
      await rm(tempRoot, { recursive: true, force: true });
    }
  });

  test("allows non-existent leaf paths when their canonical parent stays inside the workspace", async () => {
    const tempRoot = await mkdtemp(path.join(os.tmpdir(), "lopper-workspace-paths-"));
    const realWorkspaceRoot = path.join(tempRoot, "real-workspace");
    const workspaceRoot = path.join(tempRoot, "workspace-link");
    const missingLeafPath = path.join(workspaceRoot, "src", "missing.ts");

    try {
      await mkdir(path.join(realWorkspaceRoot, "src"), { recursive: true });
      await symlink(realWorkspaceRoot, workspaceRoot);

      assert.equal(__testing.isPathInsideWorkspace(missingLeafPath, workspaceRoot), true);
      assert.equal(__testing.resolveWorkspaceFilePath(workspaceRoot, "src/missing.ts"), missingLeafPath);
    } finally {
      await rm(tempRoot, { recursive: true, force: true });
    }
  });
});
