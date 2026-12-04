# Startup qualification for the report package move

Run the **Protected report benchmark qualification** workflow from protected
`main` after a version 1 certificate has been reviewed and merged. Supply the
full commit SHA of the matching report candidate. The workflow verifies both
snapshots before starting a workload.

The two Linux jobs use the protected Go toolchain and selector, prefetch
dependencies from the base, then measure inside network-isolated containers.
Each startup probe, stock self-comparison, and stock refusal has its own
container and Git checkout. Both base runs finish before the candidate runs.
The report code runs under a separate unprivileged account. The final
comparison receives read-only phase reports in a separate container.
Each channel uploads its startup observations, stock fingerprints and raw
allocation samples. A fresh job authenticates those archives and reruns the
evaluator from the base. Review both channels before proposing a version 2
certificate.

The stable job uses the Makefile's default `dev` build channel. Each side compiles one report test binary with a temporary Go
overlay. One test observes the report and its dependencies in the same
initialized process. The script uses separate module and build caches for each
compilation. It compares committed `go.mod`, `go.sum`, and benchmark source and
fixture identities, as well as the generated test main's default GODEBUG
settings, build profile and selected compiler executable digests. It verifies
that the overlay preserves the generated test main's default GODEBUG and adds
only the probe source and its explicit imports. The compiled test main's
reachable variants record their ordered dependencies and selected Go, embedded
and native source hashes. Linux native admission covers the selected Go
distribution sources and the reviewed `golang.org/x/sys/unix` assembly. Any
other third-party native input requires a new review.

The JSON receipt records both revisions and the content hashes of the overlay
sources. It contains the values or exercised behavior of all 23 mapped
initializers, the messages of six distinct sentinel objects, the exact four
SnapshotStore callback symbols in each binary, and a digest of the formatted
large-table benchmark fixture. The head probes verify that each facade sentinel
is the same object as its package sentinel. Both binaries verify that snapshot
storage uses its expected already-exists sentinel.

For each endpoint, the uninstrumented test binary runs the benchmark fixture
once to collect runtime evidence. Both binaries report Go's `inittrace`
package sequence with the same `GODEBUG=inittrace=1` setting. The receipt
includes the uninstrumented binary's ELF interpreter and dynamic entries and
successful file opens observed through `strace`. Regular file hashes are
observed after execution. The trace ties each allowed procfs descriptor to the
PID that executed the report test binary. The receipt records that PID and
normalizes the paths of its auxiliary vector, control group, memory map, and
mount table for comparison. Procfs entries record which file the executable
opened. Their process-specific contents are outside the comparison. Cgroup
CPU limits and huge-page size are recorded by content hash, and device inputs
by type. The receipt describes the tested invocation and runner, including
the trace setting. It provides no allocation measurements.

Review the uninstrumented package sequences, retained importers, `init`
functions, generated registration, and `TestMain` for the selected pair.
The runtime observations cover this benchmark execution. Compiler system
headers transitively included by native source, the complete runner image,
and unobserved runtime paths require independent review. The protected
transition policy must bind the complete measured source identities and runner
profile. Use uninstrumented binaries for allocation measurement.
