"""Selected inputs for the native Linux report startup qualification."""

import hashlib
import json
import os
from pathlib import Path
import re
import stat
import subprocess

from report_qualification_sandbox import CGO_OPTIONS, NATIVE_FILES, STARTUP_LIST, UNPRIVILEGED
UNIX = "golang.org/x/sys/unix"
UNIX_MODULE = "golang.org/x/sys"
UNIX_VERSION = "v0.50.0"
UNIX_SUM = "h1:dkKZEFTEKaLr1sjhs0WiKqoi8Jj5nHbS3Njmx1UoMJs="
UNIX_ASSEMBLY = {"asm_linux_amd64.s": "14c826e5d2db337e49c32e0b5a66317b58da198874a0eb950c33aac571e9573c"}
OPEN_RESULT = re.compile(r"= \d+<([^>]+)>\s*$")
OPEN_SUCCESS = re.compile(r"= \d+(?:<.*>)?\s*$")
TRACE_PID = r"(?:\[pid\s+)?(\d+)\]?\s+"
EXEC_EVENT = re.compile(r"^" + TRACE_PID + r"execve\((\"[^\"]+\").*\)\s+= 0\s*$")
OPEN_EVENT = re.compile(r"^" + TRACE_PID + r"(?:open(?:at2?)?\(|<\.\.\. open(?:at2?)? resumed>)")
INIT = re.compile(r"^init (\S+) @", re.MULTILINE)
JSON_SPACE = re.compile(r"\s*")
CGROUP_CPU_FILES = {"cpu.max", "cpu.cfs_quota_us", "cpu.cfs_period_us"}
PROC_RUNTIME_FILES = {
    "auxv": "auxiliary-vector", "cgroup": "control-group", "maps": "memory-map", "mountinfo": "mount-table",
}
RUNTIME_SYSTEM_ROOT = Path("/usr")
RUNTIME_LOADER_CACHE = Path("/etc/ld.so.cache")
RUNTIME_DEVICES = {Path("/dev/null"): "null-device", Path("/dev/urandom"): "random-device"}


def require(condition, message):
    if not condition:
        raise ValueError(message)


def sha256(path):
    with path.open("rb") as infile:
        return hashlib.file_digest(infile, "sha256").hexdigest()


def compiler_rows(output):
    decoder = json.JSONDecoder()
    offset = JSON_SPACE.match(output).end()
    rows = {}
    while offset < len(output):
        row, offset = decoder.raw_decode(output, offset)
        name = row["ImportPath"]
        require(name not in rows and name != "C" and not row.get("Error") and not row.get("Incomplete"),
                f"invalid compiler metadata for {name}")
        rows[name] = row
        offset = JSON_SPACE.match(output, offset).end()
    return rows


def linked_rows(rows, root):
    """Follow the test main's resolved package variants in go list order."""
    needed = set()
    pending = [root]
    while pending:
        name = pending.pop()
        if name in needed:
            continue
        require(name in rows, f"Go did not select the imported package {name}")
        row = rows[name]
        needed.add(name)
        import_map = row.get("ImportMap") or {}
        require("C" not in import_map and "C" not in import_map.values(), f"unexpected cgo import map in {name}")
        for dependency in row.get("Imports") or ():
            if dependency != "C":
                pending.append(dependency)
                continue
            require(row.get("Standard") and row.get("CgoFiles") and not row.get("Module"),
                    f"unexpected cgo pseudo-import in {name}")
    return {name: row for name, row in rows.items() if name in needed}


def package_directory(row, checkout, goroot, module_cache):
    path = Path(row["Dir"])
    directory = path.resolve(strict=True)
    package = row["ImportPath"].split(" [", 1)[0]
    module = row.get("Module") or {}
    if row.get("Standard"):
        require(directory == goroot / "src" / package and not module,
                f"invalid toolchain source directory for {package}")
    elif module.get("Main"):
        require(directory.is_relative_to(checkout) and not module.get("Replace"),
                f"invalid repository source directory for {package}")
    else:
        require(module.get("Dir") and directory.is_relative_to(module_cache) and not module.get("Replace"),
                f"invalid external module source directory for {package}")
    return directory, module


def files_for_field(row, field, directory, overlays):
    files = {}
    for name in row.get(field) or ():
        logical = directory / name
        path = overlays.get(logical)
        if path is None:
            path = logical.resolve(strict=True)
            require(path.is_relative_to(directory), f"selected source escapes package directory in {row['ImportPath']}")
        require(name not in files, f"duplicate selected source in {row['ImportPath']}")
        require(path.is_file(), f"selected source is not a regular file in {row['ImportPath']}")
        files[name] = sha256(path)
    return files


def native_inputs(row, files, module, checkout):
    if not files or row.get("Standard"):
        return
    require(row["ImportPath"] == UNIX and module.get("Path") == UNIX_MODULE
            and module.get("Version") == UNIX_VERSION and module.get("Sum") in (None, UNIX_SUM)
            and Path(row["Dir"]).resolve() == Path(module["Dir"]).resolve() / "unix",
            f"unaudited native package {row['ImportPath']}")
    require(files == {"SFiles": UNIX_ASSEMBLY}, "x/sys/unix Linux assembly differs from the reviewed inputs")
    require(f"{UNIX_MODULE} {UNIX_VERSION} {UNIX_SUM}" in (checkout / "go.sum").read_text().splitlines(),
            "x/sys/unix is missing the reviewed module checksum")


def package_receipt(row, checkout, goroot, module_cache, overlays, test_main):
    item = {
        "name": row["Name"], "forTest": row.get("ForTest", ""),
        "imports": row.get("Imports") or [], "importMap": row.get("ImportMap") or {},
    }
    if row["ImportPath"] == test_main:
        item["generated"] = True
        item["defaultGODEBUG"] = row.get("DefaultGODEBUG", "")
        return item
    directory, module = package_directory(row, checkout, goroot, module_cache)
    item["module"] = {key: module[key] for key in ("Path", "Version", "Sum", "Main") if key in module}
    item["go"] = files_for_field(row, "GoFiles", directory, overlays)
    item["embed"] = files_for_field(row, "EmbedFiles", directory, overlays)
    files = {}
    for field in NATIVE_FILES:
        if row.get(field):
            files[field] = files_for_field(row, field, directory, overlays)
    native_inputs(row, files, module, checkout)
    item["native"] = files
    item["cgoOptions"] = {field: row[field] for field in CGO_OPTIONS if row.get(field)}
    return item


def startup_inventory(command, go, checkout, environment, report, flags, overlays):
    goroot = Path(command([go, "env", "GOROOT"], checkout, environment).strip()).resolve(strict=True)
    module_cache = Path(environment["GOMODCACHE"])
    test_main = report + ".test"
    raw = command([go, *STARTUP_LIST, *flags, report],
                  checkout, environment)
    rows = linked_rows(compiler_rows(raw), test_main)
    packages = {
        name: package_receipt(row, checkout, goroot, module_cache, overlays, test_main)
        for name, row in rows.items()
    }
    require(packages.get(test_main, {}).get("generated"), "missing generated report test main")
    require(packages.get(UNIX, {}).get("native", {}).get("SFiles") == UNIX_ASSEMBLY,
            "expected audited x/sys/unix assembly in the selected Linux graph")
    return {"packages": packages, "goListOrder": list(packages)}


def compare_overlay(plain, instrumented, allowed):
    original = plain["packages"]
    comparison = instrumented["packages"]
    require(original.keys() == comparison.keys(), "probe changed the selected package variants")
    for package, before in original.items():
        after = comparison[package]
        expected_files, expected_imports = allowed.get(package, ({}, set()))
        require({key: value for key, value in before.items() if key not in {"go", "imports"}}
                == {key: value for key, value in after.items() if key not in {"go", "imports"}},
                f"probe changed package metadata for {package}")
        require(before.get("go", {}) | expected_files == after.get("go", {}),
                f"probe changed selected Go files for {package}")
        imports = set(before["imports"])
        require(imports <= set(after["imports"]) <= imports | expected_imports,
                f"probe changed unreviewed dependency edges for {package}")


def same_native_inputs(before, after):
    def selected(inventory):
        return {name: (row["native"], row["cgoOptions"], row["module"])
                for name, row in inventory["packages"].items() if row.get("native") or row.get("cgoOptions")}

    require(selected(before) == selected(after), "selected native inputs or compiler flags changed")


def elf_loader(binary, directory, environment):
    headers = subprocess.run(
        ["/usr/bin/readelf", "--wide", "--program-headers", "--dynamic", "--", str(binary)],
        cwd=directory, env=environment, text=True, check=True, stdout=subprocess.PIPE, timeout=180,
    ).stdout
    interpreter = re.search(r"Requesting program interpreter: ([^\]]+)", headers)
    entries = {}
    for tag in ("NEEDED", "RPATH", "RUNPATH"):
        entries[tag] = re.findall(rf"\({tag}\)[^\n]*\[([^\]]*)\]", headers)
    require(interpreter or not entries["NEEDED"], "dynamic report binary has no recorded interpreter")
    if interpreter:
        path = Path(interpreter[1]).resolve(strict=True)
        entries["interpreter"] = {"path": str(path), "sha256": sha256(path)}
    return entries


def opened_files(raw, binary):
    lines = raw.splitlines()
    executable = json.dumps(str(binary))
    starts = [(index, match[1]) for index, line in enumerate(lines)
              if (match := EXEC_EVENT.match(line)) and match[2] == executable]
    require(len(starts) == 1, "file trace did not identify the report executable process")
    offset, process_id = starts[0]
    paths = {}
    for line in lines[offset + 1:]:
        if not OPEN_EVENT.match(line):
            continue
        require(not re.search(r"\b(O_WRONLY|O_RDWR|O_CREAT|O_TRUNC|O_TMPFILE)\b", line),
                "qualification executable attempted to open a file for writing")
        if not OPEN_SUCCESS.search(line):
            continue
        match = OPEN_RESULT.search(line)
        require(match, f"successful file open lacks a resolved descriptor: {line[:320]}")
        path, receipt = runtime_input(Path(match[1]), process_id)
        paths[path] = receipt
    return paths, int(process_id)


def system_runtime_path(path):
    return path.is_relative_to(RUNTIME_SYSTEM_ROOT) or path == RUNTIME_LOADER_CACHE


def runtime_input(opened, process_id):
    require(opened.is_absolute() and ".." not in opened.parts, "unexpected non-file descriptor in file trace")
    if opened.is_relative_to("/proc"):
        require(opened.parent == Path("/proc") / process_id and opened.name in PROC_RUNTIME_FILES,
                f"unexpected process input {opened}")
        return f"/proc/self/{opened.name}", {
            "kind": "procfs", "process": "traced-report-executable", "input": PROC_RUNTIME_FILES[opened.name],
        }
    if opened.is_relative_to("/sys"):
        huge_page = Path("/sys/kernel/mm/transparent_hugepage/hpage_pmd_size")
        require(opened == huge_page
                or (opened.is_relative_to("/sys/fs/cgroup") and opened.name in CGROUP_CPU_FILES),
                f"unexpected kernel input {opened}")
        return str(opened), {"kind": "sysfs", "sha256": sha256(opened)}
    if device := RUNTIME_DEVICES.get(opened):
        require(stat.S_ISCHR(opened.stat().st_mode), f"unexpected runtime device type: {opened}")
        return str(opened), {"kind": device}
    # The launcher mounts system files read-only. The reviewed report only
    # reads ordinary files from system userspace and the loader cache.
    require(system_runtime_path(opened), f"unexpected runtime input path: {opened}")
    path = opened.resolve(strict=True)
    require(system_runtime_path(path), f"runtime input resolves outside system mounts: {path}")
    require(os.statvfs(path).f_flag & os.ST_RDONLY, f"runtime input is on a writable mount: {path}")
    mode = path.stat().st_mode
    if stat.S_ISREG(mode):
        return str(path), {"kind": "regular", "sha256": sha256(path)}
    if stat.S_ISDIR(mode):
        return str(path), {"kind": "directory"}
    raise ValueError(f"unexpected runtime input type: {path}")


def run_with_startup_trace(binary, directory, environment, test_args, *, file_trace=None):
    args = [*UNPRIVILEGED, str(binary), *test_args]
    if file_trace is not None:
        args = ["/usr/bin/strace", "-f", "-qq", "-y", "-s", "4096", "-e", "trace=execve,open,openat,openat2",
                "-o", str(file_trace), *args]
    result = subprocess.run(args, cwd=directory, env=environment | {"GODEBUG": "inittrace=1"},
                            text=True, capture_output=True, timeout=180)
    require(result.returncode == 0, f"report startup execution failed:\n{result.stdout}\n{result.stderr}")
    sequence = INIT.findall(result.stderr)
    require(sequence, "missing Go runtime initialization trace")
    return result.stdout, sequence
