# Statically linked WASI runtime notices

The upstream Prism v1.8.2 [JavaScript WASM build](https://github.com/ruby/prism/blob/v1.8.2/.github/workflows/javascript-bindings.yml) uses WASI-SDK 33.0. These notices are included conservatively for the runtime components bundled in the official npm WASM artifact, without asserting that every archived component is linked into its final binary.

- WASI-SDK [wasi-sdk-33](https://github.com/WebAssembly/wasi-sdk/tree/wasi-sdk-33): SDK license (Apache 2.0 with LLVM exceptions).
- WASI-libc [161b3195fc2558d2b1ba3eb9ffae3b2b47407623](https://github.com/WebAssembly/wasi-libc/tree/161b3195fc2558d2b1ba3eb9ffae3b2b47407623): umbrella and alternative license texts, musl copyright, cloudlibc and fts licensing, allocator notice headers.
- LLVM compiler-rt [4434dabb69916856b824f68a64b029c67175e532](https://github.com/llvm/llvm-project/tree/4434dabb69916856b824f68a64b029c67175e532/compiler-rt): compiler-rt license.

The corresponding SDK submodule identities were checked against the tagged SDK source tree. The included notices were copied from those exact upstream Git revisions (two identical Apache-LLVM notices have only their trailing blank lines removed for repository whitespace checks; upstream blob f9d81955f4bcb8f96a025e2ecc46f39ec536d465); original full allocator source remains at the identified WASI-libc revision. Prism's own license is preserved separately.
