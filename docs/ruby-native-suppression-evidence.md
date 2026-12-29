# Ruby native suppression evidence

Qualification candidate for #2131 and #2088 (following #2129/#2130). It uses Prism's parse-only WASM C library (not a Ruby interpreter), pinned to @ruby/prism version 1.8.2, Ruby 4.0 syntax. The upstream MIT license is [included](licenses/prism-1.8.2-LICENSE.md), together with the [WASI SDK 33 runtime notices](licenses/prism-wasi-sdk-33/README.md).

## Custody and bounds

The existing protected detector is materialised from an immutable repository revision; existing Git blob identity and size checks remain unchanged. To avoid a second trust path or runtime package-manager dependency, the verified 490,430-byte WASM artifact is stored as deterministic zlib level-9 compressed bytes (171,598 bytes), encoded as base64 within that same detector. The complete detector remains below both the existing 1 MiB authenticated loader and 512 KiB complete-patchless source bounds, with no change to either gate. Each native process validates the exact compressed length and SHA-256, inflates with a strict 490,430-byte output bound, then validates raw length and SHA-256 before instantiating WASM. No PR-supplied Ruby or Node modules are resolved or evaluated.

A fixed entry point in the same detector launches under the current authenticated Node executable. It receives complete source as UTF-8 bytes on stdin, never as a path, argument, or executable input. It has no WASI filesystem preopens or inherited environment/loader settings; its only ordinary output is a bounded JSON array of inline-comment byte spans. Input is capped at 1 MiB, serialized parser output at 32 MiB, subprocess output at 4 MiB, V8 old-space at 64 MiB, WASM linear memory at 128 MiB (2,048 64 KiB pages), and runtime at five seconds per parse, with a 4,096-call/180-second aggregate subprocess budget per detector instance. These capability reductions and bounds do not constitute a formally verified hostile-code sandbox. A missing/invalid provider, unsupported encoding/size, or malformed parse is unavailable, not a clean native scan. Complete-file suppression paths with suspect marker text fail closed in this situation; the legacy fragment matcher is not represented as native evidence. Marker-free files can bypass this parser and are not described as native-validated.

Classified spans are converted to original UTF-16 columns with checked UTF-8 offset conversion. Tracker, staged checker and queue consume the same comment locations. The queue preserves an independent explicit review hold for known executable interpolation. An older lexical observer may only escalate a native-confirmed finding to a review hold; it cannot suppress a native-confirmed finding. The protected missing-patch complete-blob gate independently retains its conservative legacy lexical coverage suffix review, even when the native parser has classified all comments. This does not relax missing-patch acceptance.

## Reproduce the exact embedded artifact

Obtain the pinned upstream archive (no lifecycle scripts or runtime installation):

    npm pack @ruby/prism@1.8.2 --ignore-scripts
    python3 scripts/embed_ruby_prism.py < ruby-prism-1.8.2.tgz

The generator accepts bounded archive bytes through stdin only, verifies the exact npm archive SHA-512 integrity, reads the single expected regular archive member from those same immutable bytes (no filesystem extraction), and verifies its length and SHA-256. It verifies the exact zlib output length and SHA-256 before regenerating base64. Pass --write only to regenerate the explicit payload region. The current archive integrity is:

    sha512-E9tbneFW3uLCYX7unyctcMOtRniAtAJdQdVVUf71jvZmYTTdF9dge7DBWo8o3P8r5mgy72fZfz6HbVkoAQbe5g==

Zlib compressed SHA-256 (171,598 bytes):

    be14a85169cc5bcd1f9c845735d04f882636876050f19948f407866d79cf408d

Raw WASM SHA-256 (490,430 bytes):

    91bca0368f95850975819921a8f1a74c7ec4891545e1e3061b25055d2fd30fd5

Authoritative upstream references: [Prism 1.8.2](https://github.com/ruby/prism/tree/v1.8.2), [serialization](https://github.com/ruby/prism/blob/v1.8.2/docs/serialization.md), [package](https://www.npmjs.com/package/@ruby/prism/v/1.8.2).

## Qualification and limitations

The exact corpus was reconstructed from archived qualification sources at 244f0cad1f738683c2be0717046d2418bc1592ff and cb50320e6869c4ac6290b39569580a691655ac98, and each of its 196 source SHA-256 identities checked against the [hosted comparison artifact](https://github.com/ben-ranford/lopper/actions/runs/47401944759/artifacts/15877912725). The corpus stores base64 source bytes, exact native comment byte spans, expected marker rows, and expected metadata owners. Twenty small JSON shards and their manifest preserve each original fixture and its order; the shared loader validates every shard SHA-256 and reconstructs the byte-identical original canonical JSON (SHA-256 a252823ba10c035d48ee9d8ddaf4eba328cd81ea03d3a351a756806ab6ba0832). This keeps each fixture patch within ordinary review limits without changing the protected missing-patch guard. No fixture is executed.

The official JavaScript bindings were separately compared against Ruby 4.0.10 Ripper and native Prism 1.8.2: 196 archived inputs, multibyte and CRLF controls, two malformed cases. Inline comment byte spans, selected pattern/local-target and literal node spans agreed on all valid cases. For the AST qualification, use childNodes().filter(Boolean), not the upstream 1.8.2 compactChildNodes() implementation, which drops certain child arrays. Ripper includes the newline in raw comment tokens; matching removes the final LF only (preserving a preceding CR). The Ubuntu qualification job independently reproduces this selected AST comparison with the pinned absolute hosted toolcache Ruby reference using scripts/qualify_ruby_prism_ast.mjs against the verified package. The direct production adapter reads only the bounded serialized comment header and requires zero parser errors; it does not need to deserialize or infer Ruby local bindings.

Local Mac qualification used Node 26 and Ruby 4.0.10. Actual staged shell reports and full-file, patch and queue outputs matched all 196 archived cases, including all thirteen measured gains on #2130 and the five previously excluded cases. The exact five prior 0.532–0.536 MB performance controls had expected marker counts 1/2/2/501/2; warm in-process direct header parsing took ~8–21 ms median and ~81–100 MiB peak RSS on this Mac, excluding process startup. Complete subprocess/caller controls on this Mac measured full-file 84–101 ms and queue 88–120 ms warm medians; parent high-water RSS ~65–81 MiB, with direct child parse ~81–100 MiB. These are separate process peaks, not an exact combined peak. The qualification workflow must measure aggregate wall time and per-process peak RSS on each hosted platform before approval.

Run the fixture and custody tests through the existing scripts suite, or use:

    node --test scripts/ruby_native_provider.test.js
    LOPPER_RUBY_NATIVE_ORACLE=1 LOPPER_RUBY_NATIVE_ALL_CONSUMERS=1 node --test scripts/ruby_native_provider.test.js

The second invocation requires the pinned native Ruby/Prism reference and checks the whole corpus through all four consumers. The dedicated read-only qualification workflow runs it on the three supported hosted OS families. Hosted qualification, exact-head normal CI, review, Sonar and reuse evidence remain mandatory before activation. A locally valid prototype is not a release decision.
