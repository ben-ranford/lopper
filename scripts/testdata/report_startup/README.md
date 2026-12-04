# Startup qualification for the report package move

Use the protected revision of `scripts/report_startup_qualification.py` and
these probe sources with two fresh, separate Git checkouts. The qualification
runner needs Linux amd64, Go 1.27.4, Python 3.11 or later, GCC, and access to the
public Go module proxy. Supply the exact reviewed commit for each checkout. Run
without repository write credentials.

```bash
python3 "$protected/scripts/report_startup_qualification.py" \
  --go "$provisioned_go" --channel stable \
  --base "$base_checkout" --base-revision "$base_sha" \
  --head "$head_checkout" --head-revision "$head_sha" > startup-stable.json
```

Repeat with `--channel rolling`. Stable uses the repository Makefile's default
`dev` channel. Each side compiles one report test binary with a temporary Go
overlay. One test observes the report and its dependencies in the same
initialized process. The script uses separate module and build caches for each
compilation. It compares committed `go.mod`, `go.sum`, and benchmark source and
fixture identities, as well as the generated test main's default GODEBUG
settings, build profile and selected compiler executable digests. It verifies
that the overlay preserves the generated test main's default GODEBUG.

The JSON receipt records both revisions and the content hashes of the overlay
sources. It contains the values or exercised behavior of all 23 mapped
initializers, the messages of six distinct sentinel objects, the exact four
SnapshotStore callback symbols in each binary, and a digest of the formatted
large-table benchmark fixture. The head probes verify that each facade sentinel
is the same object as its package sentinel. Both binaries verify that snapshot
storage uses its expected already-exists sentinel.

Review the selected uninstrumented Go initialization graph, including retained
importers, `init` functions, generated registration, and `TestMain`. Review
ordinary runtime file reads, selected native sources and archives, and the
complete runner image separately. The observations describe the instrumented
process after startup. An equivalent observation does not establish identical
initialization order or qualify an unreviewed source pair. The protected
transition policy must bind the complete measured source identities and runner
profile. Run allocation measurement on binaries built without these overlays.
