const assert = require("node:assert/strict");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");

const workspacePaths = require(path.resolve("../extensions/vscode-lopper/src/workspacePaths.ts"));
const root = fs.mkdtempSync(path.join(os.tmpdir(), "lopper-workspace-path-proof-"));
const nativeRealpath = fs.realpathSync.native;

try {
  const missing = path.join("not-created", "file.ts");
  assert.equal(workspacePaths.resolveWorkspaceFilePath(root, missing), path.join(root, missing));

  const workspace = path.join(root, "workspace");
  const child = path.join(workspace, missing);
  fs.mkdirSync(workspace);
  assert.equal(workspacePaths.isSameWorkspacePath(workspace, workspace), true);
  assert.equal(workspacePaths.resolveWorkspaceFilePath(workspace, missing), child);
  fs.rmdirSync(workspace);
  for (const state of ["missing", "regular file"]) {
    if (state === "regular file") {
      fs.writeFileSync(workspace, "fixture");
    }
    assert.equal(workspacePaths.isSameWorkspacePath(workspace, workspace), false, state);
    assert.equal(workspacePaths.isPathInsideWorkspace(child, workspace), false, state);
    assert.equal(workspacePaths.resolveWorkspaceFilePath(workspace, missing), undefined, state);
  }

  const rootLink = path.join(root, "workspace-link");
  fs.mkdirSync(path.join(root, "available"));
  fs.symlinkSync(path.join(root, "available"), rootLink, process.platform === "win32" ? "junction" : "dir");
  assert.equal(workspacePaths.isSameWorkspacePath(rootLink, path.join(root, "available")), true);
  assert.equal(workspacePaths.resolveWorkspaceFilePath(rootLink, missing), path.join(rootLink, missing));

  const brokenLink = path.join(root, "broken-link");
  fs.symlinkSync(path.join(root, "missing-target"), brokenLink, process.platform === "win32" ? "junction" : "dir");
  for (const relativePath of ["broken-link", path.join("broken-link", "missing", "file.ts")]) {
    const unavailable = path.join(root, relativePath);
    assert.equal(workspacePaths.canonicalizeExistingPath(unavailable), undefined, relativePath);
    assert.equal(workspacePaths.resolveWorkspaceFilePath(root, relativePath), undefined, relativePath);
    assert.equal(workspacePaths.isSameWorkspacePath(unavailable, unavailable), false, relativePath);
  }

  for (const code of ["EACCES", "ENOTDIR", "EIO", "ELOOP"]) {
    const unavailable = path.join(root, code);
    fs.realpathSync.native = (target) => {
      if (target === unavailable) {
        throw Object.assign(new Error(code), { code });
      }
      return nativeRealpath(target);
    };
    assert.equal(workspacePaths.canonicalizeExistingPath(unavailable), undefined, code);
    assert.equal(workspacePaths.resolveWorkspaceFilePath(root, code), undefined, code);
    assert.equal(workspacePaths.isSameWorkspacePath(unavailable, unavailable), false, code);
  }
  console.log("Missing paths resolve and unavailable paths are rejected.");
} catch (err) {
  if (!(err instanceof assert.AssertionError)) {
    throw err;
  }
  console.error("LOPPER_WORKSPACE_PATH_ASSERTION", err.message);
  process.exitCode = 1;
} finally {
  fs.realpathSync.native = nativeRealpath;
  fs.rmSync(root, { recursive: true });
}
