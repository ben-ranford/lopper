# Changelog

Unreleased feature-flag migration guidance is maintained in the [v2 stable alias migration](docs/feature-flags.md#v2-stable-alias-migration) documentation so generated release entries remain chronological.

## [1.9.0](https://github.com/ben-ranford/lopper/compare/v1.8.13...v1.9.0) (2027-01-02)

* Source builds require Go `1.27.5` or newer (previously `1.27.4`).


### Features

* **ci:** read report artifact IDs from stable validation jobs ([cfbf47e](https://github.com/ben-ranford/lopper/commit/cfbf47e68c5130dfdeed408a7cd7359aab5b2f8b))
* **ci:** verify explicit Windows fixture directory identities ([1d92f55](https://github.com/ben-ranford/lopper/commit/1d92f5593bd072a187e081cfbcab1eeaced9aad0))


### Preview Features

* **dashboard:** align repository analysis policy ([#2084](https://github.com/ben-ranford/lopper/issues/2084)) ([eea41e6](https://github.com/ben-ranford/lopper/commit/eea41e66eabd413bd1280fa95a560cc625a314f6))


### Bug Fixes

* **advisory:** require one complete YAML document ([#2020](https://github.com/ben-ranford/lopper/issues/2020)) ([f78cc83](https://github.com/ben-ranford/lopper/commit/f78cc83fc5384a6a1c4b7d1c311f5e381f6877da))
* **ci:** admit the disabled Go configuration and clean private benchmark modules ([#2142](https://github.com/ben-ranford/lopper/issues/2142)) ([64817e0](https://github.com/ben-ranford/lopper/commit/64817e0ded9390c4d460e1d79e7b588a1b300a84))
* **ci:** check the Windows Python cache before setup ([#2057](https://github.com/ben-ranford/lopper/issues/2057)) ([eedbfa5](https://github.com/ben-ranford/lopper/commit/eedbfa529aaf8685b72e5d9735399f3ca16725f2))
* **ci:** classify shell array assignment closers by dialect ([#2054](https://github.com/ben-ranford/lopper/issues/2054)) ([c9e49f6](https://github.com/ben-ranford/lopper/commit/c9e49f6803ae2721ce44ef78ebcd6fbe9e73b502))
* **ci:** classify timed shell case commands ([#2052](https://github.com/ben-ranford/lopper/issues/2052)) ([d2cb701](https://github.com/ben-ranford/lopper/commit/d2cb70121165d142999bac8b704f9478dcb93452))
* **ci:** correct bounded suppression comment classification ([#2109](https://github.com/ben-ranford/lopper/issues/2109)) ([721a920](https://github.com/ben-ranford/lopper/commit/721a9207cdcbc774cec1d2fbcf5279eeeee3302c))
* **ci:** distinguish here-document data on the bounded scanner ([#2111](https://github.com/ben-ranford/lopper/issues/2111)) ([2512274](https://github.com/ben-ranford/lopper/commit/2512274d2d54225e234ab8f25b630a8f1debf33e))
* **ci:** distinguish provenance Git process failures ([#2173](https://github.com/ben-ranford/lopper/issues/2173)) ([4ad8165](https://github.com/ben-ranford/lopper/commit/4ad8165275197bd4cfd386924ebd8c969d33367c))
* **ci:** distinguish shell dialect expansion boundaries ([#2053](https://github.com/ben-ranford/lopper/issues/2053)) ([b134de7](https://github.com/ben-ranford/lopper/commit/b134de7f8e730bdeb1db595855980a24dec32d02))
* **ci:** distinguish SMB user count failures ([#2158](https://github.com/ben-ranford/lopper/issues/2158)) ([a741e76](https://github.com/ben-ranford/lopper/commit/a741e76853ebba694e8c8a7c4374b882c4c5e74b))
* **ci:** identify direct shell function body comments ([#2086](https://github.com/ben-ranford/lopper/issues/2086)) ([ee102bf](https://github.com/ben-ranford/lopper/commit/ee102bffcea95fa0b076e3118058f473e68ce40f))
* **ci:** identify Windows proof preparation failures ([#2039](https://github.com/ben-ranford/lopper/issues/2039)) ([419ddaa](https://github.com/ben-ranford/lopper/commit/419ddaaea38af0ea50fed8a9da5ee629fa173dd0))
* **ci:** keep the report artifact check name stable across cancellation ([#2045](https://github.com/ben-ranford/lopper/issues/2045)) ([59a24bd](https://github.com/ben-ranford/lopper/commit/59a24bdcdba28d4998de511901a04b9ce2846c50))
* **ci:** measure an independently reviewed report benchmark transition ([#2114](https://github.com/ben-ranford/lopper/issues/2114)) ([3acc971](https://github.com/ben-ranford/lopper/commit/3acc97118e0c85c9ecdab444f357db9ffbbf014e))
* **ci:** preserve ordinary file permissions in act tests ([#2032](https://github.com/ben-ranford/lopper/issues/2032)) ([0966a19](https://github.com/ben-ranford/lopper/commit/0966a192f9993e053598b373f77e2fc65a67512a))
* **ci:** release cancelled verification summaries ([#2051](https://github.com/ben-ranford/lopper/issues/2051)) ([bb23cf8](https://github.com/ben-ranford/lopper/commit/bb23cf81284bc58c892711995de45c569ce7892e))
* **ci:** report post-subject Windows helper failures ([#2059](https://github.com/ben-ranford/lopper/issues/2059)) ([1452ceb](https://github.com/ben-ranford/lopper/commit/1452cebec2ce5246bc22266203f3016375a516cb))
* **ci:** retain enclosing shell case clauses ([#2087](https://github.com/ben-ranford/lopper/issues/2087)) ([fb2b46f](https://github.com/ben-ranford/lopper/commit/fb2b46f208e4a5dd212ac6ddc75381b3bf337c6d))
* **ci:** retain read-only evidence for unresolved CI wakeups ([#2163](https://github.com/ben-ranford/lopper/issues/2163)) ([3a6c917](https://github.com/ben-ranford/lopper/commit/3a6c917e2a5423407557de258bfd3d22df299aeb))
* **ci:** select the native Docker platform for local act ([#2038](https://github.com/ben-ranford/lopper/issues/2038)) ([b3aa6d4](https://github.com/ben-ranford/lopper/commit/b3aa6d4d1ead79569cd449c2e122bf73bb5e692a))
* **ci:** use the selected Go for benchmark receipt tests ([#2172](https://github.com/ben-ranford/lopper/issues/2172)) ([c6d4cf2](https://github.com/ben-ranford/lopper/commit/c6d4cf2f0d140ae9703cd02b9478086007c6c73e))
* **ci:** verify carried suppression artifacts on partial reruns ([#2043](https://github.com/ben-ranford/lopper/issues/2043)) ([8c33be5](https://github.com/ben-ranford/lopper/commit/8c33be556c3b3faac0fc9e13d4dc690c6fc28962))
* **ci:** verify marker-free files when suppression patches are missing ([#2096](https://github.com/ben-ranford/lopper/issues/2096)) ([737d3f7](https://github.com/ben-ranford/lopper/commit/737d3f7a7acb5e9169a2a3230c93d0139f0cbacb))
* **ci:** wait for owned SMB share quiescence ([#2201](https://github.com/ben-ranford/lopper/issues/2201)) ([a9954ad](https://github.com/ben-ranford/lopper/commit/a9954ad4783be6e77d84e34f91dd7b266c90f597))
* **dart:** parse directive string literals consistently ([#2040](https://github.com/ben-ranford/lopper/issues/2040)) ([b330794](https://github.com/ben-ranford/lopper/commit/b330794d26f56bca3058ae2ab1e6ac79ca1ff0e3))
* **deps:** clear VS Code development audit findings ([#2064](https://github.com/ben-ranford/lopper/issues/2064)) ([36fb61a](https://github.com/ben-ranford/lopper/commit/36fb61a8b7b2254e52cb815d24fa25aa8d5b05a3))
* **deps:** update dependency tar to v8 ([#2018](https://github.com/ben-ranford/lopper/issues/2018)) ([445fe5f](https://github.com/ben-ranford/lopper/commit/445fe5f3fe8d879aa74cadbceaef50a693982b4a))
* **deps:** update dependency tar to v8.1.1 ([#2100](https://github.com/ben-ranford/lopper/issues/2100)) ([5d3f8ba](https://github.com/ben-ranford/lopper/commit/5d3f8ba9f4428bfdd836787aee9d1aee6db29669))
* **deps:** update dependency tar to v8.1.2 ([#2104](https://github.com/ben-ranford/lopper/issues/2104)) ([72cc88b](https://github.com/ben-ranford/lopper/commit/72cc88b1a3bf8c44250d603cafbc310cb3f42a4e))
* **deps:** update dependency tar to v8.1.3 ([#2135](https://github.com/ben-ranford/lopper/issues/2135)) ([88808c1](https://github.com/ben-ranford/lopper/commit/88808c176a08e9d79db8e01e85d45213cba699dd))
* **deps:** update dependency tar to v8.1.4 ([#2167](https://github.com/ben-ranford/lopper/issues/2167)) ([2df7bdf](https://github.com/ben-ranford/lopper/commit/2df7bdf561c2512540ee161c256c8990bfea7ad8))
* **deps:** update dependency tar to v8.1.5 ([#2175](https://github.com/ben-ranford/lopper/issues/2175)) ([7c3a9d6](https://github.com/ben-ranford/lopper/commit/7c3a9d6549c728cba0e81f7995a7f5c5330df100))
* **deps:** update dependency tar to v8.2.3 ([#2185](https://github.com/ben-ranford/lopper/issues/2185)) ([0a8c77f](https://github.com/ben-ranford/lopper/commit/0a8c77f0f9e677aeef91478f650282a3002fbebf))
* **deps:** update github.com/charmbracelet/ultraviolet digest to 39a2990 ([#2132](https://github.com/ben-ranford/lopper/issues/2132)) ([e072e99](https://github.com/ben-ranford/lopper/commit/e072e99284a0848c91490bbb868c05f48a7bc391))
* **deps:** update github.com/charmbracelet/ultraviolet digest to 8ed4998 ([#1832](https://github.com/ben-ranford/lopper/issues/1832)) ([60c7d1e](https://github.com/ben-ranford/lopper/commit/60c7d1e583343315ef5fcf99b0c4421d7c426d69))
* **deps:** update github.com/charmbracelet/ultraviolet digest to 9eea7fd ([#2093](https://github.com/ben-ranford/lopper/issues/2093)) ([636d174](https://github.com/ben-ranford/lopper/commit/636d174f167dd87bf2302455a3303c25c41dd7a2))
* **deps:** update module charm.land/bubbletea/v2 to v2.2.0 ([#1896](https://github.com/ben-ranford/lopper/issues/1896)) ([82ae745](https://github.com/ben-ranford/lopper/commit/82ae7454d06bcc94b87a03d5f6a00d786cb6c521))
* **deps:** update module charm.land/bubbletea/v2 to v2.4.1 ([#2182](https://github.com/ben-ranford/lopper/issues/2182)) ([2a49218](https://github.com/ben-ranford/lopper/commit/2a4921835d23f78927e3a96242201f638c18ee8b))
* **deps:** update module golang.org/x/mod to v0.43.0 ([#1852](https://github.com/ben-ranford/lopper/issues/1852)) ([010d20c](https://github.com/ben-ranford/lopper/commit/010d20c2c48cae6ac86a47ea83bf36550294f18e))
* **deps:** update module golang.org/x/mod to v0.44.0 ([#2186](https://github.com/ben-ranford/lopper/issues/2186)) ([016d967](https://github.com/ben-ranford/lopper/commit/016d967cf15ee3dc373c25fe966053e0fbca7408))
* **deps:** update module golang.org/x/sys to v0.50.0 ([#2016](https://github.com/ben-ranford/lopper/issues/2016)) ([55a9502](https://github.com/ben-ranford/lopper/commit/55a9502068c05de1d8ff6f785af29c277438479b))
* **hooks:** activate a complete generation when refreshing a managed hook ([#2099](https://github.com/ben-ranford/lopper/issues/2099)) ([8f18a01](https://github.com/ben-ranford/lopper/commit/8f18a013e91158dbbb8c620a7113c91ab0699418))
* **hooks:** ignore follow-up signals during rollback ([#2160](https://github.com/ben-ranford/lopper/issues/2160)) ([49b2814](https://github.com/ben-ranford/lopper/commit/49b28148ea3dca9c742f403cf9d3571e0d93e7f7))
* **hooks:** retain ownership during preflight cancellation ([#2075](https://github.com/ben-ranford/lopper/issues/2075)) ([4d27031](https://github.com/ben-ranford/lopper/commit/4d27031a5be707c5289804d8d6f5ac512878e279))
* **js:** bound workspace catalog discovery ([#2055](https://github.com/ben-ranford/lopper/issues/2055)) ([f74b090](https://github.com/ben-ranford/lopper/commit/f74b090b1f5790c53d309524dc43acc94cd48158))
* **js:** resolve usage against lexical import bindings ([#2074](https://github.com/ben-ranford/lopper/issues/2074)) ([9d77883](https://github.com/ben-ranford/lopper/commit/9d77883d2d72cd69209f3074b1a1ea0f0f9809fe))
* **jvm:** map logical Java imports to physical positions ([#2082](https://github.com/ben-ranford/lopper/issues/2082)) ([20f8a77](https://github.com/ben-ranford/lopper/commit/20f8a77e0ffbd666af6290af083f0f6adc1be526))
* **proof-python:** select the completed CPython 3.15.2 cache ([#2014](https://github.com/ben-ranford/lopper/issues/2014)) ([51afd4c](https://github.com/ben-ranford/lopper/commit/51afd4c7f96a3b07ea865517cb2fd63a94c71eaf))
* **queue:** require protected status journal custody after activation ([#2208](https://github.com/ben-ranford/lopper/issues/2208)) ([134a513](https://github.com/ben-ranford/lopper/commit/134a5131e89a7d50f0f5dcb787010101d974c541))
* **release:** encode the historical Sonar UTC bound ([#2019](https://github.com/ben-ranford/lopper/issues/2019)) ([82b0cd8](https://github.com/ben-ranford/lopper/commit/82b0cd8eba1ef9bdbdc8ff5ae9cd42413d50efbe))
* **safeioreadcheck:** resolve limits across build variants ([#2037](https://github.com/ben-ranford/lopper/issues/2037)) ([1927cc3](https://github.com/ben-ranford/lopper/commit/1927cc376063dcdc22247bca89acf97fa904bafd))
* **swift:** make bounded Carthage source detection deterministic ([#2066](https://github.com/ben-ranford/lopper/issues/2066)) ([bdffd1e](https://github.com/ben-ranford/lopper/commit/bdffd1ed57563d73c4c6487e9b8e78a4f23109bd))
* **swift:** retain division after a force unwrap ([#2027](https://github.com/ben-ranford/lopper/issues/2027)) ([2f73445](https://github.com/ben-ranford/lopper/commit/2f73445684d8fd1ccb080c40f5cf3b2602520ccc))
* **swift:** skip comments before bare regex literals ([#2021](https://github.com/ben-ranford/lopper/issues/2021)) ([ed7fe03](https://github.com/ben-ranford/lopper/commit/ed7fe03715117d2097633085e7afd0b1a24aa8a4))
* **vscode:** reject unavailable workspace paths ([#2022](https://github.com/ben-ranford/lopper/issues/2022)) ([dd18f2e](https://github.com/ben-ranford/lopper/commit/dd18f2e6d556da677413eac6bfea87879822dd72))


### Performance Improvements

* **analysis:** defer adapter summaries until report finalization ([#2046](https://github.com/ben-ranford/lopper/issues/2046)) ([ed77087](https://github.com/ben-ranford/lopper/commit/ed77087e2149c200fe2e87a02df69a337d978a0f))


### Documentation

* **ci:** explain recovery from stale Sonar suite timestamps ([#2063](https://github.com/ben-ranford/lopper/issues/2063)) ([2b1de74](https://github.com/ben-ranford/lopper/commit/2b1de7415f848a4439dff038a29975a43daa248f))
* **contributing:** clarify local validation requirements ([#1982](https://github.com/ben-ranford/lopper/issues/1982)) ([e841852](https://github.com/ben-ranford/lopper/commit/e841852dae09f4e511d5a70ac6e0749bed0590cc))


### Code Refactoring

* **action:** share shell input and output helpers ([#2036](https://github.com/ben-ranford/lopper/issues/2036)) ([bc4b944](https://github.com/ben-ranford/lopper/commit/bc4b9442a7f580c1dceab22a6146e7e61a7c4d08))
* **ci:** add shared marked comment action ([#2033](https://github.com/ben-ranford/lopper/issues/2033)) ([faf4332](https://github.com/ben-ranford/lopper/commit/faf433277e6a360cdf3cedb240e7b18f4acfa114))
* **ci:** read report artifact IDs from stable validation jobs ([#2044](https://github.com/ben-ranford/lopper/issues/2044)) ([cfbf47e](https://github.com/ben-ranford/lopper/commit/cfbf47e68c5130dfdeed408a7cd7359aab5b2f8b))
* **ci:** stage protected reuse status writer ([#2102](https://github.com/ben-ranford/lopper/issues/2102)) ([114d9c1](https://github.com/ben-ranford/lopper/commit/114d9c15ed01f38816a9b2d20a7d4f17e0fc9870))
* **ci:** use the shared action for marked PR comments ([#2147](https://github.com/ben-ranford/lopper/issues/2147)) ([41854bd](https://github.com/ben-ranford/lopper/commit/41854bd0083f10088d09551300d3cfc4b7be8f7c))
* **lang:** share adapter path containment checks ([#2071](https://github.com/ben-ranford/lopper/issues/2071)) ([a133d30](https://github.com/ben-ranford/lopper/commit/a133d301588d15d0003f17cbcf3fdc41dfda11ec))
* **report:** split report implementation boundaries ([#2083](https://github.com/ben-ranford/lopper/issues/2083)) ([f39e036](https://github.com/ben-ranford/lopper/commit/f39e036ce7155d65ce26e637fbad31a246d5d898))
* **safeio:** share lexical path containment ([#2047](https://github.com/ben-ranford/lopper/issues/2047)) ([5b26b88](https://github.com/ben-ranford/lopper/commit/5b26b88d570c0ae1e228d116d09d2c3449432ec0))
* **thresholds:** share CLI and MCP policy provenance ([#2049](https://github.com/ben-ranford/lopper/issues/2049)) ([5eba37b](https://github.com/ben-ranford/lopper/commit/5eba37b5bb9ae67819241168cbffce6762370568))
* **vscode:** centralize analysis option policy ([#2061](https://github.com/ben-ranford/lopper/issues/2061)) ([3f016f4](https://github.com/ben-ranford/lopper/commit/3f016f4ca95e4845956b9d6deaa0de16d853beb4))

## [1.8.13](https://github.com/ben-ranford/lopper/compare/v1.8.12...v1.8.13) (2026-12-02)


### Code Refactoring

* **quality:** clear Sonar findings blocking stable publication ([#1999](https://github.com/ben-ranford/lopper/issues/1999)) ([dc0f849](https://github.com/ben-ranford/lopper/commit/dc0f849262d65dfdb2023f3f011d49753399f135))

## [1.8.12](https://github.com/ben-ranford/lopper/compare/v1.8.11...v1.8.12) (2026-12-02)


### Bug Fixes

* **advisory:** reject trailing JSON after local advisory data ([#1942](https://github.com/ben-ranford/lopper/issues/1942)) ([1ebc484](https://github.com/ben-ranford/lopper/commit/1ebc484cc2ec3129dbc51dea9c556027a501c649))
* **ci:** give native Windows cleanup time to scan open SMB files ([#1936](https://github.com/ben-ranford/lopper/issues/1936)) ([0ac7746](https://github.com/ben-ranford/lopper/commit/0ac77461ce1ac367d8cc4f65c6edaec7dd326cd2))
* **ci:** preserve native Windows fixture setup errors ([#1992](https://github.com/ben-ranford/lopper/issues/1992)) ([df17816](https://github.com/ben-ranford/lopper/commit/df178161841bec17f2acb0589adff7c1b397821e))
* **ci:** recognize fork runs without PR associations ([#1971](https://github.com/ben-ranford/lopper/issues/1971)) ([78b49fd](https://github.com/ben-ranford/lopper/commit/78b49fd2ae2f48e35eff10e305902fc182c33e38))
* **ci:** select an NTFS working directory for the Windows fixture ([#1995](https://github.com/ben-ranford/lopper/issues/1995)) ([c45acab](https://github.com/ben-ranford/lopper/commit/c45acab67dd2c425b8422c81f9fa3e7b805b8728))
* **ci:** verify late SonarQube suites for public forks ([#1975](https://github.com/ben-ranford/lopper/issues/1975)) ([5af5c40](https://github.com/ben-ranford/lopper/commit/5af5c40bddcbfe88bed92abd60c483db86cbb98d))
* **cpp:** preserve quoted compile command paths ([#1953](https://github.com/ben-ranford/lopper/issues/1953)) ([4ffc6ad](https://github.com/ben-ranford/lopper/commit/4ffc6ad51270eb7ed508b8e180c27dcfb9563faa))
* **dart:** accept conditional import and export clauses ([#1932](https://github.com/ben-ranford/lopper/issues/1932)) ([6c8d319](https://github.com/ben-ranford/lopper/commit/6c8d3190a24fd42475e0918f63f06cac9cad5d5e))
* **deps:** update dependency tar to v7.5.24 ([#1984](https://github.com/ben-ranford/lopper/issues/1984)) ([6cc6cb6](https://github.com/ben-ranford/lopper/commit/6cc6cb60427b0bb7370eca3d4cd0311006fefa23))
* **imports:** preserve block markers inside quoted literals ([#1946](https://github.com/ben-ranford/lopper/issues/1946)) ([e715d42](https://github.com/ben-ranford/lopper/commit/e715d4265ca6036d08748054ed8a72a4af181d7b))
* **js:** bound dynamic-import callee text ([#1933](https://github.com/ben-ranford/lopper/issues/1933)) ([404878d](https://github.com/ben-ranford/lopper/commit/404878d48e566edd15488e49fc01956e12f387d0))
* **js:** bound license discovery and reads ([#1944](https://github.com/ben-ranford/lopper/issues/1944)) ([3986272](https://github.com/ben-ranford/lopper/commit/3986272ea5f7b22e8267bf53cb79d9e18a89551b))
* **js:** bound re-export attribution work ([#1934](https://github.com/ben-ranford/lopper/issues/1934)) ([366b30b](https://github.com/ben-ranford/lopper/commit/366b30b9d96257269f8bcf848d22b107e35a2ff6))
* **js:** confine workspace package discovery to repository roots ([#1939](https://github.com/ben-ranford/lopper/issues/1939)) ([9360329](https://github.com/ben-ranford/lopper/commit/93603291ebc666fa890fb9d897dcd5e68bbc916f))
* **js:** count named imports accessed as objects ([#1947](https://github.com/ben-ranford/lopper/issues/1947)) ([935c9e0](https://github.com/ben-ranford/lopper/commit/935c9e034d94a5d7101db963d24ce9b655100787))
* **js:** count static destructuring of named imports ([#1949](https://github.com/ben-ranford/lopper/issues/1949)) ([f9882a9](https://github.com/ben-ranford/lopper/commit/f9882a9694077649351b67c26de0ccddcc2af3a3))
* **js:** dedupe re-export cycle warnings across dependencies ([#1935](https://github.com/ben-ranford/lopper/issues/1935)) ([b44eaad](https://github.com/ben-ranford/lopper/commit/b44eaad066b841fdb8512c4aeb4a8dde4bf3e24f))
* **js:** keep unresolved imports alongside resolved copies ([#1943](https://github.com/ben-ranford/lopper/issues/1943)) ([7499fb3](https://github.com/ben-ranford/lopper/commit/7499fb32f31cf07edaa023eae7ac9f309c3e71a5))
* **js:** match exact Node builtin specifiers ([#1950](https://github.com/ben-ranford/lopper/issues/1950)) ([7517357](https://github.com/ben-ranford/lopper/commit/7517357764e0245e92d3be35a9fbe1061212c840))
* **rust:** bound Cargo workspace member discovery ([#1938](https://github.com/ben-ranford/lopper/issues/1938)) ([4d68336](https://github.com/ben-ranford/lopper/commit/4d68336787bae67c34c998c106ed1e33865b692a))
* **rust:** bound nested use declaration expansion ([#1952](https://github.com/ben-ranford/lopper/issues/1952)) ([838de74](https://github.com/ben-ranford/lopper/commit/838de74bab7fbb25b726486b2d48c97af3c3efc0))
* **rust:** bound use statement scanning ([#1948](https://github.com/ben-ranford/lopper/issues/1948)) ([bf1854c](https://github.com/ben-ranford/lopper/commit/bf1854ca0330b1f04cc5a962ea6a64217596653f))
* **rust:** cap source scan roots before collapse ([#1940](https://github.com/ben-ranford/lopper/issues/1940)) ([941a1d2](https://github.com/ben-ranford/lopper/commit/941a1d2a2c005f0624522ea6bc43b421a1ffca55))
* **rust:** withhold removal advice when usage is incomplete ([#1969](https://github.com/ben-ranford/lopper/issues/1969)) ([e39ae79](https://github.com/ben-ranford/lopper/commit/e39ae790335e94bfd02d1b5e6242df391de35431))
* **sarif:** preserve UNC server and share in file URIs ([#1951](https://github.com/ben-ranford/lopper/issues/1951)) ([9523528](https://github.com/ben-ranford/lopper/commit/952352891fa20f0ed58c89ad3a8c5cada47a0fd7))
* **swift:** bound CocoaPods catalog reads ([#1941](https://github.com/ben-ranford/lopper/issues/1941)) ([80d340a](https://github.com/ben-ranford/lopper/commit/80d340aedca343c879aae591625e049a7e2df482))
* **swift:** bound SwiftPM catalog inputs ([#1945](https://github.com/ben-ranford/lopper/issues/1945)) ([bfee686](https://github.com/ben-ranford/lopper/commit/bfee686250bfadc7a2bea6a37034a8310dffc5ac))
* **swift:** recognize access-level imports ([#1937](https://github.com/ben-ranford/lopper/issues/1937)) ([1a72213](https://github.com/ben-ranford/lopper/commit/1a72213201a08acf456e8ce92263b272173752b3))


### Code Refactoring

* **identity:** centralize package URL construction ([#1956](https://github.com/ben-ranford/lopper/issues/1956)) ([d2308f7](https://github.com/ben-ranford/lopper/commit/d2308f7bf84ad9342e50297b462513c1585b257a))
* **report:** centralize derived report finalization ([#1954](https://github.com/ben-ranford/lopper/issues/1954)) ([d123b10](https://github.com/ben-ranford/lopper/commit/d123b10510cd3ad9ef0e067fcf58be52b9884719))
* **safeio:** require explicit parser read limits ([#1957](https://github.com/ben-ranford/lopper/issues/1957)) ([885aec3](https://github.com/ben-ranford/lopper/commit/885aec381ded7744a8b33a4a16c1d0a2d7cfb559))
* **vscode:** centralize workspace path handling ([#1955](https://github.com/ben-ranford/lopper/issues/1955)) ([e11b5df](https://github.com/ben-ranford/lopper/commit/e11b5df937f00be70731f6e4532eac2678199542))

## [1.8.11](https://github.com/ben-ranford/lopper/compare/v1.8.10...v1.8.11) (2026-11-20)


### Bug Fixes

* **ci:** remove redundant URLError handling and duplicate fixture literals ([#1931](https://github.com/ben-ranford/lopper/issues/1931)) ([223c7fd](https://github.com/ben-ranford/lopper/commit/223c7fdfd2806825c06e30864996f044197fe7ba))
* **ci:** verify the official Go archive when the toolcache tree differs ([#1928](https://github.com/ben-ranford/lopper/issues/1928)) ([1c392df](https://github.com/ben-ranford/lopper/commit/1c392df290e92d6e8f04caa0d3819c76e80c9f24))


### Code Refactoring

* group same-type parameters and merge a nested shell if ([#1929](https://github.com/ben-ranford/lopper/issues/1929)) ([04d1aa3](https://github.com/ben-ranford/lopper/commit/04d1aa3359323efdf1147adc2753264d6c505d71))

## [1.8.10](https://github.com/ben-ranford/lopper/compare/v1.8.9...v1.8.10) (2026-11-20)

* Source builds require Go `1.27.4` or newer (previously `1.27.1`).


### Bug Fixes

* **action:** stream floating release responses ([#1854](https://github.com/ben-ranford/lopper/issues/1854)) ([5ec93c6](https://github.com/ben-ranford/lopper/commit/5ec93c68411f38067594c0be3ba2fb89ab2fe223))
* **action:** support Windows runners in the first-party GitHub Action ([#1880](https://github.com/ben-ranford/lopper/issues/1880)) ([c43feb1](https://github.com/ben-ranford/lopper/commit/c43feb1f88bbe600995338674619874338260ebf))
* **advisory:** bound cumulative snapshot metadata retention ([#1828](https://github.com/ben-ranford/lopper/issues/1828)) ([796eb3f](https://github.com/ben-ranford/lopper/commit/796eb3fab765356e434a21ecab197d2187710f00))
* **analysis:** reuse captured Maven manifest evidence ([#1864](https://github.com/ben-ranford/lopper/issues/1864)) ([110df86](https://github.com/ben-ranford/lopper/commit/110df8610ccf4ff6d2e4150727245cefc71e8b02))
* **ci:** accept strace 6.19 split dup2 lines ([#1910](https://github.com/ben-ranford/lopper/issues/1910)) ([0a0e12f](https://github.com/ben-ranford/lopper/commit/0a0e12f5d13825d401a5340e38f95419e7a13202))
* **ci:** authenticate Windows floating release lookup ([#1918](https://github.com/ben-ranford/lopper/issues/1918)) ([b719cf1](https://github.com/ben-ranford/lopper/commit/b719cf1933ebe3f0abf1ee621e512fbd29f6e89c))
* **ci:** bound a force-pushed synchronize predecessor ([#1911](https://github.com/ben-ranford/lopper/issues/1911)) ([c01c781](https://github.com/ben-ranford/lopper/commit/c01c7815132a0343237899d625f794556b1edf33))
* **ci:** compare benchmark initialization edges accurately ([#1837](https://github.com/ben-ranford/lopper/issues/1837)) ([9e59ac3](https://github.com/ben-ranford/lopper/commit/9e59ac375f5f38f72184bdcc0d130e6ed5c4c1d5))
* **ci:** give native Windows teardown time to finish its scans ([#1907](https://github.com/ben-ranford/lopper/issues/1907)) ([2ac39e7](https://github.com/ben-ranford/lopper/commit/2ac39e7e5a4a3b8f1e8f1ceeee17a3b02a56fc02))
* **ci:** materialize trusted provider scripts from git blobs ([#1913](https://github.com/ben-ranford/lopper/issues/1913)) ([f73e4c3](https://github.com/ben-ranford/lopper/commit/f73e4c383601fe09b725411f9cf8baa02244dca8))
* **ci:** pause instead of failing on queue CI audit refusals ([#1886](https://github.com/ben-ranford/lopper/issues/1886)) ([0de553b](https://github.com/ben-ranford/lopper/commit/0de553b1b022e76e744640fc39e0dbed15ea3e7c))
* **ci:** prove regression tests on matching platforms ([#1851](https://github.com/ben-ranford/lopper/issues/1851)) ([fae1832](https://github.com/ben-ranford/lopper/commit/fae1832c103181595e2f5163bae1f3f6a5516ffb))
* **ci:** reap failed downloads and parallelise isolated fixtures ([#1893](https://github.com/ben-ranford/lopper/issues/1893)) ([b9f409a](https://github.com/ben-ranford/lopper/commit/b9f409ac9dd52ff2e4ea6572e78ed638ead01ab8))
* **ci:** seal the hook trace compiler before execution ([#1927](https://github.com/ben-ranford/lopper/issues/1927)) ([3e04b70](https://github.com/ben-ranford/lopper/commit/3e04b70bb50b701b0348051d9e7ac379d8858513))
* **ci:** separate stacked gate subjects from trusted policy ([#1840](https://github.com/ben-ranford/lopper/issues/1840)) ([8cc2635](https://github.com/ben-ranford/lopper/commit/8cc2635a65e5ea12d343f7ea3e544b0c8694d2ff))
* **cli:** preserve explicit flag terminators ([#1829](https://github.com/ben-ranford/lopper/issues/1829)) ([055ceb5](https://github.com/ben-ranford/lopper/commit/055ceb55555fd3a340bd3bbb668accd0d9d5e612))
* **codemod:** quote patch paths to prevent header injection ([#1827](https://github.com/ben-ranford/lopper/issues/1827)) ([ac3ab58](https://github.com/ben-ranford/lopper/commit/ac3ab58ac67a924f4022a440c0299f3a1b148aae))
* **deps:** keep VSCE test expectations aligned with Renovate ([#1846](https://github.com/ben-ranford/lopper/issues/1846)) ([a7e3a3c](https://github.com/ben-ranford/lopper/commit/a7e3a3c85ee4eb105812848e9bf14b4814ecc2cf))
* **deps:** update Go toolchain to 1.27.4 for GO-2026-6859 ([#1906](https://github.com/ben-ranford/lopper/issues/1906)) ([8a3a014](https://github.com/ben-ranford/lopper/commit/8a3a014408a5b8ad1c8587924447a23e5125d730))
* **dotnet:** parse F# open type targets correctly ([#1843](https://github.com/ben-ranford/lopper/issues/1843)) ([5c8d0c5](https://github.com/ben-ranford/lopper/commit/5c8d0c536db845ed89bc8a9fc45227441a15cfdf))
* **featureflags:** validate duplicate catalog fallback entries ([#1849](https://github.com/ben-ranford/lopper/issues/1849)) ([8ef5c3b](https://github.com/ben-ranford/lopper/commit/8ef5c3bdddbb33014043f04a3649f852068da6ca))
* **gradle:** bound discovery reads and traversal ([#1873](https://github.com/ben-ranford/lopper/issues/1873)) ([5caeab3](https://github.com/ben-ranford/lopper/commit/5caeab34ab90e278ad371cfb1e76f26fb11a257e))
* **hooks:** stop a blocked preflight reader when the watchdog expires ([#1917](https://github.com/ben-ranford/lopper/issues/1917)) ([024ffe4](https://github.com/ben-ranford/lopper/commit/024ffe404aa4a46716bc4580d27b5802d0a3e501))
* **mcp:** reject trailing data in JSON-RPC frames ([#1826](https://github.com/ben-ranford/lopper/issues/1826)) ([e3e67e4](https://github.com/ben-ranford/lopper/commit/e3e67e4116103384587324a3a8ef270f8d286270))
* **renovate:** restore explicit reviewed preset policy ([#1874](https://github.com/ben-ranford/lopper/issues/1874)) ([19f4992](https://github.com/ben-ranford/lopper/commit/19f49922da1891648bd0079f51273c2217e045c3))
* **report:** preserve filename semantics in SARIF locations ([#1836](https://github.com/ben-ranford/lopper/issues/1836)) ([35ae16d](https://github.com/ben-ranford/lopper/commit/35ae16d8c9d326c42950df43c572f927b157e2a9))
* **report:** stabilize duplicate dependency ordering in CSV and SPDX ([#1842](https://github.com/ben-ranford/lopper/issues/1842)) ([27eee41](https://github.com/ben-ranford/lopper/commit/27eee41dd7f4102829ea5d7b5c2de03b5fe628de))
* **scripts:** diagnose empty action-pinning fixture output ([#1853](https://github.com/ben-ranford/lopper/issues/1853)) ([dea91af](https://github.com/ben-ranford/lopper/commit/dea91af8349b233647e109e9015f87e297b4aa09))
* **ui:** preserve command feedback during summary refresh ([#1856](https://github.com/ben-ranford/lopper/issues/1856)) ([f5e79db](https://github.com/ben-ranford/lopper/commit/f5e79db7a33d053a868ba1fe211268c125d6f132))
* **ui:** prevent dependency option injection in codemod hints ([#1841](https://github.com/ben-ranford/lopper/issues/1841)) ([a4e0821](https://github.com/ben-ranford/lopper/commit/a4e08216b11aaf660079f49ea762d56efcf5d6db))
* **ui:** prevent overflow in summary pagination ([#1848](https://github.com/ben-ranford/lopper/issues/1848)) ([c07e78e](https://github.com/ben-ranford/lopper/commit/c07e78e1172f4437b9c5fc16f732025dd7c921fd))
* **ui:** reject uncancellable terminal input before raw mode ([#1877](https://github.com/ben-ranford/lopper/issues/1877)) ([a0713fc](https://github.com/ben-ranford/lopper/commit/a0713fcb5685497151a7d1b22f19afde17255c9c))
* **vscode:** bound Gradle reads during Android inference ([#1839](https://github.com/ben-ranford/lopper/issues/1839)) ([9d5628e](https://github.com/ben-ranford/lopper/commit/9d5628e0a5e13fc0a6a3cc93681434c416aa9545))


### Performance Improvements

* **ci:** parallelise isolated fixtures and wait for lint lock ([#1845](https://github.com/ben-ranford/lopper/issues/1845)) ([a2fc9d3](https://github.com/ben-ranford/lopper/commit/a2fc9d3ed8536c3fd91389f6ecfe1c810b5c598f))
* **ci:** reuse coverage and parallelise benchmark fixtures ([#1892](https://github.com/ben-ranford/lopper/issues/1892)) ([7cea7ab](https://github.com/ben-ranford/lopper/commit/7cea7ab565d63950ef0660d7e1b112882bc83471))


### Documentation

* **readme:** state what Lopper scans and what follows v1.8.10 ([#1919](https://github.com/ben-ranford/lopper/issues/1919)) ([e303394](https://github.com/ben-ranford/lopper/commit/e303394bf8ce232123ac02c2ee6d1b9271d64ac8))


### Code Refactoring

* **app:** centralise Git changed-file collection and NUL parsing ([#1862](https://github.com/ben-ranford/lopper/issues/1862)) ([6172d80](https://github.com/ben-ranford/lopper/commit/6172d8080e486944e20835de19d32c4672c6887d))
* **jvm:** adopt shared pinned repository traversal ([#1875](https://github.com/ben-ranford/lopper/issues/1875)) ([d122ac5](https://github.com/ben-ranford/lopper/commit/d122ac511c04f62e212045e56dd9456771f5a44b))
* **jvm:** share bounded Maven POM parsing ([#1850](https://github.com/ben-ranford/lopper/issues/1850)) ([cbc13c2](https://github.com/ben-ranford/lopper/commit/cbc13c2409750c691df9fb0ee902b3634ce01a8e))

## [1.8.9](https://github.com/ben-ranford/lopper/compare/v1.8.8...v1.8.9) (2026-10-05)


### Bug Fixes

* **automation:** parse workflow YAML safely ([#1677](https://github.com/ben-ranford/lopper/issues/1677)) ([2c02203](https://github.com/ben-ranford/lopper/commit/2c0220327c07fb1eb594570fbb2de0e4d06a3bd6))
* **ci:** bind suppression evidence to trusted snapshots ([#1770](https://github.com/ben-ranford/lopper/issues/1770)) ([036a41a](https://github.com/ben-ranford/lopper/commit/036a41aa9e5c5f56a4033dd3250997f8dc972c98))
* **ci:** defer pending CI without blocking queue recovery ([#1817](https://github.com/ben-ranford/lopper/issues/1817)) ([68513d4](https://github.com/ben-ranford/lopper/commit/68513d402a8439c9853bbd6fab1072fb7ffb494a))
* **ci:** fail closed on incomplete duplication analysis ([#1726](https://github.com/ben-ranford/lopper/issues/1726)) ([cecdfa5](https://github.com/ben-ranford/lopper/commit/cecdfa5664c3aa74ec64dcdfbba5bb03acdaf7ad))
* **ci:** fold suppression verification into CI and harden Stave shutdown ([#1760](https://github.com/ben-ranford/lopper/issues/1760)) ([4bbdbbf](https://github.com/ben-ranford/lopper/commit/4bbdbbf6dcb0ed5c0b942b6fc400dc20f956eca9))
* **ci:** preserve suppression check executable mode ([036a41a](https://github.com/ben-ranford/lopper/commit/036a41aa9e5c5f56a4033dd3250997f8dc972c98))
* **ci:** recover queue checks across failed attempts ([#1819](https://github.com/ben-ranford/lopper/issues/1819)) ([dc54678](https://github.com/ben-ranford/lopper/commit/dc546787f42904a400ae017752d92d1a321c298a))
* **ci:** resolve main SonarCloud findings ([#1728](https://github.com/ben-ranford/lopper/issues/1728)) ([cc64e61](https://github.com/ben-ranford/lopper/commit/cc64e610b973faaafbb0b2ce19e71167326019d7))
* **ci:** validate queue evidence and remove subprocess exclusions ([#1814](https://github.com/ben-ranford/lopper/issues/1814)) ([493ec73](https://github.com/ben-ranford/lopper/commit/493ec732de7924d6f2645a8c5fdf666ff0382457))
* **deps:** update github.com/charmbracelet/ultraviolet digest to 4e49372 ([#1714](https://github.com/ben-ranford/lopper/issues/1714)) ([752335a](https://github.com/ben-ranford/lopper/commit/752335abe682b8403780fedf53f8da71aff3be5d))
* **deps:** update github.com/charmbracelet/ultraviolet digest to 666ce5e ([#1761](https://github.com/ben-ranford/lopper/issues/1761)) ([fa6af33](https://github.com/ben-ranford/lopper/commit/fa6af33f25a169241da845809928290b1efad5ac))
* **deps:** update module charm.land/bubbletea/v2 to v2.0.10 ([#1729](https://github.com/ben-ranford/lopper/issues/1729)) ([a51e8ff](https://github.com/ben-ranford/lopper/commit/a51e8ffd5fd8316af0511f06a39a1014fcd75546))
* **features:** honor layered configuration in CLI and TUI ([#1723](https://github.com/ben-ranford/lopper/issues/1723)) ([a5b85c5](https://github.com/ben-ranford/lopper/commit/a5b85c5b2a11d7043eebe305dcdd529b5bbccc5e))
* **hooks:** clean interrupted preflight allocation ([#1822](https://github.com/ben-ranford/lopper/issues/1822)) ([325096d](https://github.com/ben-ranford/lopper/commit/325096d7b408ccfa2af640ded24f2c8342d247eb))
* **hooks:** constrain tool trust across worktrees ([#1686](https://github.com/ben-ranford/lopper/issues/1686)) ([da43e5a](https://github.com/ben-ranford/lopper/commit/da43e5a593ab340186d71177a360ccd194928903))
* **hooks:** isolate anchor cleanup from Git diagnostics ([#1824](https://github.com/ben-ranford/lopper/issues/1824)) ([c33c79b](https://github.com/ben-ranford/lopper/commit/c33c79b5add8107f0a575ae3fb4647b3dc39d0b3))
* **hooks:** retain cleanup watchdog and improve Windows diagnostics ([#1815](https://github.com/ben-ranford/lopper/issues/1815)) ([c20d8a3](https://github.com/ben-ranford/lopper/commit/c20d8a3b6852bd54f1a8c9a2299fd959451350f6))
* **php:** make class context complexity guard deterministic ([#1722](https://github.com/ben-ranford/lopper/issues/1722)) ([c046bb9](https://github.com/ben-ranford/lopper/commit/c046bb905f60098a0420c15457603379e7e69ab9))
* **php:** replace timing guard with deterministic context progress check ([c046bb9](https://github.com/ben-ranford/lopper/commit/c046bb905f60098a0420c15457603379e7e69ab9))
* **python:** retain bounded deferred identity evidence ([#1812](https://github.com/ben-ranford/lopper/issues/1812)) ([37665ff](https://github.com/ben-ranford/lopper/commit/37665ffb5457991abd31be88ac00b914bc451d12))
* **queue:** update stale branches before identity audit ([#1735](https://github.com/ben-ranford/lopper/issues/1735)) ([dfe361e](https://github.com/ben-ranford/lopper/commit/dfe361e6465d672b53e6b4d631993a5e3c1c8329))
* **release:** gate stable publication on exact source ([#1679](https://github.com/ben-ranford/lopper/issues/1679)) ([948be77](https://github.com/ben-ranford/lopper/commit/948be772aa0564c53c00d64baaa72ac979daf5e8))
* **release:** integrate v1.8.9 scanner, hook, and UI fixes ([#1807](https://github.com/ben-ranford/lopper/issues/1807)) ([1aa762a](https://github.com/ben-ranford/lopper/commit/1aa762aad810d451fc2d99b3d71940b876a0acd8))
* **runtime:** synchronize Windows cleanup with native regression proof ([#1782](https://github.com/ben-ranford/lopper/issues/1782)) ([a98f58d](https://github.com/ben-ranford/lopper/commit/a98f58df6a92594340cf4cc348bf2b8cb138e90b))
* **shell:** remove inherited ShellCheck suppressions ([#1778](https://github.com/ben-ranford/lopper/issues/1778)) ([b59ec90](https://github.com/ben-ranford/lopper/commit/b59ec907a98ef0d903133f92fa1ee4a880aab4dc))
* **tests:** prevent ETXTBSY in automation fixtures ([#1739](https://github.com/ben-ranford/lopper/issues/1739)) ([c74fd1a](https://github.com/ben-ranford/lopper/commit/c74fd1a0f9d12e11af4d063a6c261435a83b50a2))
* **ui:** join terminal input relay during shutdown ([#1691](https://github.com/ben-ranford/lopper/issues/1691)) ([62ef873](https://github.com/ben-ranford/lopper/commit/62ef8732270c11bf8c9f3c322e1fff27603ae4ec))
* **ui:** synchronize PTY resize observation ([#1738](https://github.com/ben-ranford/lopper/issues/1738)) ([ad4a59a](https://github.com/ben-ranford/lopper/commit/ad4a59ae0329c3d81acddd479a9a9447b1096d6f))


### Documentation

* **ci:** explain reuse-check status triage ([#1816](https://github.com/ben-ranford/lopper/issues/1816)) ([c4ad853](https://github.com/ben-ranford/lopper/commit/c4ad85325696320b449431afbbaa70694454bd7d))
* **ci:** record protected reuse activation and recovery ([#1818](https://github.com/ben-ranford/lopper/issues/1818)) ([39a0937](https://github.com/ben-ranford/lopper/commit/39a0937b5714d4e1be37d98fc8a9645dc87b920f))


### Code Refactoring

* **async:** resolve main Sonar control-flow findings ([#1767](https://github.com/ben-ranford/lopper/issues/1767)) ([25a7b75](https://github.com/ben-ranford/lopper/commit/25a7b75e22427727f6061f74588477cf2a8b9a88))
* consolidate production clone and shared helper cleanup ([#1804](https://github.com/ben-ranford/lopper/issues/1804)) ([3b08dd0](https://github.com/ben-ranford/lopper/commit/3b08dd0b24ea46ad0732870308a9e065b44b067f))
* **php:** remove dynamic pattern lint suppression ([#1776](https://github.com/ben-ranford/lopper/issues/1776)) ([81f96df](https://github.com/ben-ranford/lopper/commit/81f96dfe0d8e7bebdb41f412838ced4cb47daf4a))
* **php:** split dynamic pattern alternatives ([81f96df](https://github.com/ben-ranford/lopper/commit/81f96dfe0d8e7bebdb41f412838ced4cb47daf4a))
* **report:** reuse shared stats builder ([#1756](https://github.com/ben-ranford/lopper/issues/1756)) ([deabd8a](https://github.com/ben-ranford/lopper/commit/deabd8aa1f83e385ce10818cb58f399a839163a9))

## [1.8.8](https://github.com/ben-ranford/lopper/compare/v1.8.7...v1.8.8) (2026-09-22)


### Preview Features

* **tui:** add feature-flagged Stave UI ([#1500](https://github.com/ben-ranford/lopper/issues/1500)) ([fa9a7ea](https://github.com/ben-ranford/lopper/commit/fa9a7eaaa3e169771e7db103a92e5de2b9e00ba9))


### Bug Fixes

* **analysis:** warn when bounded file scans are truncated ([#1602](https://github.com/ben-ranford/lopper/issues/1602)) ([648a7c2](https://github.com/ben-ranford/lopper/commit/648a7c25dbca7b086a49ca761d7bdd6bb83a0a30))
* **ci:** allow verified Renovate pull requests in the queue ([#1664](https://github.com/ben-ranford/lopper/issues/1664)) ([314e1ab](https://github.com/ben-ranford/lopper/commit/314e1abdf87b8dac721812e9c9674d12dfc99a2f))
* **ci:** detect Go suppression comments after labels ([#1645](https://github.com/ben-ranford/lopper/issues/1645)) ([4221707](https://github.com/ben-ranford/lopper/commit/4221707717010f268f084671a7ca93ecb5f3acee))
* **ci:** detect shell operator suppression comments ([#1650](https://github.com/ben-ranford/lopper/issues/1650)) ([60136a9](https://github.com/ben-ranford/lopper/commit/60136a938db75e20dc7360ead5b4ea9c72844c98))
* **ci:** require review for Renovate updates ([#1591](https://github.com/ben-ranford/lopper/issues/1591)) ([eb4a781](https://github.com/ben-ranford/lopper/commit/eb4a781a018d6472b51eb69c68e9389cd4ae6d00))
* **ci:** trust custom Homebrew remotes before tapping ([#1620](https://github.com/ben-ranford/lopper/issues/1620)) ([329c0c5](https://github.com/ben-ranford/lopper/commit/329c0c5fcfebce76e0322697573cfb9f6eedae24))
* **deps:** update module charm.land/bubbletea/v2 to v2.0.9 ([#1627](https://github.com/ben-ranford/lopper/issues/1627)) ([e0407b9](https://github.com/ben-ranford/lopper/commit/e0407b9d24414e0902ab355a8d451cc6b02d0a87))
* **deps:** update module github.com/charmbracelet/x/ansi to v0.11.8 ([#1671](https://github.com/ben-ranford/lopper/issues/1671)) ([b6a8365](https://github.com/ben-ranford/lopper/commit/b6a8365f7f695dc5398abcd02ff924b1688ae439))
* **docs:** enforce deterministic manpage generation ([#1600](https://github.com/ben-ranford/lopper/issues/1600)) ([d46628d](https://github.com/ben-ranford/lopper/commit/d46628d193138087c8f3a96ab563d0e0d2d700a5))
* **flags:** preserve immutable feature code history ([#1601](https://github.com/ben-ranford/lopper/issues/1601)) ([5cf4ffa](https://github.com/ben-ranford/lopper/commit/5cf4ffab74c102b8c3266dbb3e3659a2bb6c0384))
* **flags:** retain stamped preview candidates ([#1592](https://github.com/ben-ranford/lopper/issues/1592)) ([7202b05](https://github.com/ben-ranford/lopper/commit/7202b05a6e8eea47c0fa0a3f5ab1dc3fcbd1c4af))
* **go:** bound vendored module metadata reads ([#1595](https://github.com/ben-ranford/lopper/issues/1595)) ([064e08d](https://github.com/ben-ranford/lopper/commit/064e08da4d538e211be963f4899b45fadb54bb09))
* **hooks:** isolate installed pre-commit checks ([#1632](https://github.com/ben-ranford/lopper/issues/1632)) ([e002b80](https://github.com/ben-ranford/lopper/commit/e002b8048b4301dae6585e3d4a8611aa0ef49062))
* **policy:** enforce denied licenses with baselines ([#1599](https://github.com/ben-ranford/lopper/issues/1599)) ([d691708](https://github.com/ben-ranford/lopper/commit/d6917081cd1c5abc2ccc4305baaa9a9328d11dd7))
* **policy:** enforce the local policy pack contract ([#1593](https://github.com/ben-ranford/lopper/issues/1593)) ([ff07368](https://github.com/ben-ranford/lopper/commit/ff073681acbc41cee00ed8603231847a7f34606e))
* **report:** retain security risks below confidence threshold ([#1597](https://github.com/ben-ranford/lopper/issues/1597)) ([b9bf749](https://github.com/ben-ranford/lopper/commit/b9bf749f256b61cf4deab932d13929e3a3e0c884))
* **review:** ignore SemVer prefix-only version changes ([#1594](https://github.com/ben-ranford/lopper/issues/1594)) ([9c386a2](https://github.com/ben-ranford/lopper/commit/9c386a2294614268558e892a4c3e4d6130c0e862))
* **swift:** ignore Carthage-only auto detection signals ([#1588](https://github.com/ben-ranford/lopper/issues/1588)) ([fb2cdf7](https://github.com/ben-ranford/lopper/commit/fb2cdf773dd1a830be1e33043f0b6cc50407ee83))

## [1.8.7](https://github.com/ben-ranford/lopper/compare/v1.8.6...v1.8.7) (2026-09-10)

* Source builds require Go `1.27.1` or newer (previously `1.27.0`).


### Bug Fixes

* **ci:** move suppression verification to trusted pull_request_target workflow ([#1549](https://github.com/ben-ranford/lopper/issues/1549)) ([317ff4c](https://github.com/ben-ranford/lopper/commit/317ff4cbf1c3eabb1ff0ae1b05bb75beca9ce475))
* **dart:** bound multiline directive parsing ([#1558](https://github.com/ben-ranford/lopper/issues/1558)) ([943d12d](https://github.com/ben-ranford/lopper/commit/943d12d9d710910133256de1a02cdc2f80dbcba3))
* **dart:** bound pubspec parsing ([#1560](https://github.com/ben-ranford/lopper/issues/1560)) ([c5c1e7a](https://github.com/ben-ranford/lopper/commit/c5c1e7a5991311ada4926cd44410bb18bff84a07))
* **dart:** exclude multiline alias declarations ([#1565](https://github.com/ben-ranford/lopper/issues/1565)) ([a09fac3](https://github.com/ben-ranford/lopper/commit/a09fac3d82adeee4f10dfab8929e71ac903f1896))
* **dashboard:** allow config-only defaults ([#1567](https://github.com/ben-ranford/lopper/issues/1567)) ([cbd0379](https://github.com/ben-ranford/lopper/commit/cbd037911efdfba4d32d254ffce84e35fa223841))
* **dashboard:** bound repoUrl git materialization with a deadline ([#1554](https://github.com/ben-ranford/lopper/issues/1554)) ([8d4d42a](https://github.com/ben-ranford/lopper/commit/8d4d42acf8c35aaefbcacbe662a081f269b011fb))
* **dashboard:** keep SBOM path identities portable ([#1564](https://github.com/ben-ranford/lopper/issues/1564)) ([5c745f6](https://github.com/ben-ranford/lopper/commit/5c745f6bebe7c6046ad3b399205378785acd4ebb))
* **dashboard:** route codeowners paths with spaces ([#1566](https://github.com/ben-ranford/lopper/issues/1566)) ([44716dc](https://github.com/ben-ranford/lopper/commit/44716dcbdac5fb4be83046184adc24777d3957c9))
* **deps:** update module golang.org/x/mod to v0.41.0 ([1c2a1a0](https://github.com/ben-ranford/lopper/commit/1c2a1a0384eab6a4be634b3d6c2d08f389a83cac))
* **deps:** update module golang.org/x/sys to v0.48.0 ([c0eddc2](https://github.com/ben-ranford/lopper/commit/c0eddc2326432827c993352c3f3720a1ace61511))
* **dotnet:** bound distributed lockfile scans ([#1561](https://github.com/ben-ranford/lopper/issues/1561)) ([36c35eb](https://github.com/ben-ranford/lopper/commit/36c35eb8f9a6d68d2fc2ccf97aa0cbc9661ea40d))
* **dotnet:** parse form-feed after directives ([#1563](https://github.com/ben-ranford/lopper/issues/1563)) ([e1212d1](https://github.com/ben-ranford/lopper/commit/e1212d1fe6ac005f5ed16fa3008784b48a2c7398))
* **dotnet:** stream source discovery ([#1562](https://github.com/ben-ranford/lopper/issues/1562)) ([8ea0d96](https://github.com/ben-ranford/lopper/commit/8ea0d968f58667882f73c3647e83a55a1ec0ce3c))
* **manifests:** skip malformed parser inputs ([#1557](https://github.com/ben-ranford/lopper/issues/1557)) ([86f08a1](https://github.com/ben-ranford/lopper/commit/86f08a14d2487cebe629443b45ecbf1738779224))
* **powershell:** bound module array nesting ([#1559](https://github.com/ben-ranford/lopper/issues/1559)) ([9383417](https://github.com/ben-ranford/lopper/commit/9383417c962e70ed72b00ab9e7594b4667c4492e))
* **release:** document Go 1.27.1 build and VS Code requirements ([#1582](https://github.com/ben-ranford/lopper/issues/1582)) ([2efc873](https://github.com/ben-ranford/lopper/commit/2efc873c8c22ed35657972e8a6d2f5cf6b0fbcd3))
* **release:** generate Go build requirement notes automatically ([#1584](https://github.com/ben-ranford/lopper/issues/1584)) ([557bb3d](https://github.com/ben-ranford/lopper/commit/557bb3d9b03e42519c407d883736ef87861d9199))
* **release:** validate generated Homebrew formulas ([#1580](https://github.com/ben-ranford/lopper/issues/1580)) ([fe3c877](https://github.com/ben-ranford/lopper/commit/fe3c877e195657e505173f4cd1afd266e7b625ba))


### Performance Improvements

* **ci:** parallelize PR verification without dropping gates ([#1570](https://github.com/ben-ranford/lopper/issues/1570)) ([c3d861c](https://github.com/ben-ranford/lopper/commit/c3d861cd66cf94d9e006e10821a43fb679c99af4))


### Code Refactoring

* **sbom:** share component ref allocation ([#1568](https://github.com/ben-ranford/lopper/issues/1568)) ([e7e40bd](https://github.com/ben-ranford/lopper/commit/e7e40bd678df9c74e4336db12f05f28baffc2c74))

## [1.8.6](https://github.com/ben-ranford/lopper/compare/v1.8.5...v1.8.6) (2026-09-01)


### Bug Fixes

* **build:** require Go 1.27 toolchain ([42d38d1](https://github.com/ben-ranford/lopper/commit/42d38d10cf6af1c51557232622ee8118311ffa31))
* **cache:** capability-bound writable cache roots ([#1521](https://github.com/ben-ranford/lopper/issues/1521)) ([369779a](https://github.com/ben-ranford/lopper/commit/369779a7eab1460ca5aa6532b251bd6e16063c3b))
* **cache:** detect writable root replacement ([#1527](https://github.com/ben-ranford/lopper/issues/1527)) ([6cd106a](https://github.com/ben-ranford/lopper/commit/6cd106a0e9657d405ddbb25c40f59d407e55d765))
* **ci:** align Go toolchain Renovate updates ([#1506](https://github.com/ben-ranford/lopper/issues/1506)) ([cf2f413](https://github.com/ben-ranford/lopper/commit/cf2f413e1dd326027f5a070f2cb691c151fef0d9))
* **ci:** disable SonarQube PR comments ([#1538](https://github.com/ben-ranford/lopper/issues/1538)) ([a8ae9f2](https://github.com/ben-ranford/lopper/commit/a8ae9f226799396bce90d3398a28e33544dd3285))
* **cpp:** bound manifest parsing inputs ([#1518](https://github.com/ben-ranford/lopper/issues/1518)) ([553e868](https://github.com/ben-ranford/lopper/commit/553e868bb09c8dde496ff681dd4d05668265d511))
* **cpp:** bound source and compile database inputs ([#1517](https://github.com/ben-ranford/lopper/issues/1517)) ([1d020ed](https://github.com/ben-ranford/lopper/commit/1d020ed342f184786ba7525d456939f701193cfb))
* **cpp:** resolve nested third-party standard headers ([#1516](https://github.com/ben-ranford/lopper/issues/1516)) ([a2d047d](https://github.com/ben-ranford/lopper/commit/a2d047dadff443b259ad8fa6140af7731754cb2e))
* **deps:** update module golang.org/x/mod to v0.40.0 ([#1501](https://github.com/ben-ranford/lopper/issues/1501)) ([a437c13](https://github.com/ben-ranford/lopper/commit/a437c131a17174574a861a21ea5cd6755aa1851e))
* **golang:** bound malformed go.mod fallback parsing ([#1543](https://github.com/ben-ranford/lopper/issues/1543)) ([7cc87f9](https://github.com/ben-ranford/lopper/commit/7cc87f9bb6d66b32416713f19da3b39efa1b25a9))
* **jvm:** normalize escaped package segments ([#1515](https://github.com/ben-ranford/lopper/issues/1515)) ([1ab2b7c](https://github.com/ben-ranford/lopper/commit/1ab2b7c37792139e5ee4c1a1ef3209e651c49c3e))
* **php:** bound namespace scan work ([#1510](https://github.com/ben-ranford/lopper/issues/1510)) ([3d4ad4e](https://github.com/ben-ranford/lopper/commit/3d4ad4efcdc2eb2ca7da4110191fe691c88c9f4d))
* **php:** bound untrusted adapter inputs ([#1509](https://github.com/ben-ranford/lopper/issues/1509)) ([a80a6c2](https://github.com/ben-ranford/lopper/commit/a80a6c2fbbfef4831f2093a7a624bd635c199889))
* **profile:** confine Unix profile output writes ([#1526](https://github.com/ben-ranford/lopper/issues/1526)) ([d2c7f0b](https://github.com/ben-ranford/lopper/commit/d2c7f0bc5b2f2057df8363a49c32324a48e118d4))
* **python:** bound lockfile parsing ([#1529](https://github.com/ben-ranford/lopper/issues/1529)) ([183f986](https://github.com/ben-ranford/lopper/commit/183f986a6c4d6f3946fc86c39421c45218546782))
* **python:** bound requirements parsing ([#1528](https://github.com/ben-ranford/lopper/issues/1528)) ([57fbc47](https://github.com/ben-ranford/lopper/commit/57fbc474201e54a8b57f29f699eead282d5700cc))
* **python:** honor PEP 621 optional exact pins ([#1511](https://github.com/ben-ranford/lopper/issues/1511)) ([c9000a6](https://github.com/ben-ranford/lopper/commit/c9000a60c99a2a2e6bc4548065658d7fe565540b))
* **python:** preserve import-like string lines ([#1531](https://github.com/ben-ranford/lopper/issues/1531)) ([bd29352](https://github.com/ben-ranford/lopper/commit/bd29352c32b3af8a02a5e47b26795ce41e2a2287))
* **queue-me:** advance after rebase conflicts ([#1539](https://github.com/ben-ranford/lopper/issues/1539)) ([b95f180](https://github.com/ben-ranford/lopper/commit/b95f1803ab1272950177d3b9c5f7c847a6ce37f2))
* **ruby:** bound gemspec parsing ([#1530](https://github.com/ben-ranford/lopper/issues/1530)) ([198cb2a](https://github.com/ben-ranford/lopper/commit/198cb2a14480ef63a04bd065811982ec28b850af))
* **safeio:** add Windows no-replace fallback ([#1522](https://github.com/ben-ranford/lopper/issues/1522)) ([c6c75dc](https://github.com/ben-ranford/lopper/commit/c6c75dcd3b11674d8b53266de5ddfae4d6187c6f))
* **safeio:** validate generic atomic write sources ([#1514](https://github.com/ben-ranford/lopper/issues/1514)) ([841e133](https://github.com/ben-ranford/lopper/commit/841e1333f7fae6fafd24f7ab805f6e542891c02d))
* **vscode:** normalize managed binary release tags ([#1525](https://github.com/ben-ranford/lopper/issues/1525)) ([792e630](https://github.com/ben-ranford/lopper/commit/792e6306ff45d23d5deda0898dd89f272f544315))
* **workspace:** isolate SHA-256 git index ([#1520](https://github.com/ben-ranford/lopper/issues/1520)) ([d3c89b7](https://github.com/ben-ranford/lopper/commit/d3c89b785e5988926980bfcf620e5000cb6c2554))


### Documentation

* **readme:** streamline project overview ([#1532](https://github.com/ben-ranford/lopper/issues/1532)) ([3187de4](https://github.com/ben-ranford/lopper/commit/3187de4a1e0c933a374a87c5b0b58c1bc8e5abfe))


### Code Refactoring

* **kotlin:** decompose scanner normalization helpers ([#1512](https://github.com/ben-ranford/lopper/issues/1512)) ([08c9be9](https://github.com/ben-ranford/lopper/commit/08c9be9c111ea375fc3b184dbb2d4269ba307430))

## [1.8.5](https://github.com/ben-ranford/lopper/compare/v1.8.4...v1.8.5) (2026-08-12)


### Bug Fixes

* **advisory:** confine repo-config advisory sources ([#1456](https://github.com/ben-ranford/lopper/issues/1456)) ([0a0fcee](https://github.com/ben-ranford/lopper/commit/0a0fceef61e3e9fec30c57243303f594c407ba25))
* **analysis:** bound scoped workspace copies ([#1464](https://github.com/ben-ranford/lopper/issues/1464)) ([7f81899](https://github.com/ben-ranford/lopper/commit/7f818991174b933334d0e78ba0cdd31a16775fbd))
* **analysis:** confine Kotlin Android candidate roots ([#1463](https://github.com/ben-ranford/lopper/issues/1463)) ([d784bbd](https://github.com/ben-ranford/lopper/commit/d784bbdd0f1bcc33be8a1641ec5448cc656a1905))
* **analysis:** preserve duplicate import provenance ([#1473](https://github.com/ben-ranford/lopper/issues/1473)) ([580df3a](https://github.com/ben-ranford/lopper/commit/580df3ac68d38b3a03cda017b891c8124019f62b))
* **analysis:** reject replaced existing cache roots ([#1481](https://github.com/ben-ranford/lopper/issues/1481)) ([52a5a1b](https://github.com/ben-ranford/lopper/commit/52a5a1bc87551a11080a9da6f0c860b494b2db67))
* **baseline:** reject malformed typed snapshot discriminators ([#1471](https://github.com/ben-ranford/lopper/issues/1471)) ([ccbea11](https://github.com/ben-ranford/lopper/commit/ccbea11862e48aeda640169410c52e7ae2b619a2))
* **cache:** preserve scoped CLI cache roots ([#1483](https://github.com/ben-ranford/lopper/issues/1483)) ([76bf4e8](https://github.com/ben-ranford/lopper/commit/76bf4e86454e761cba4fa12f7d32ec4fe79eff04))
* **deps:** update module golang.org/x/mod to v0.39.0 ([#1488](https://github.com/ben-ranford/lopper/issues/1488)) ([53332b1](https://github.com/ben-ranford/lopper/commit/53332b1e2af9f3cab431e897e57f830739a25388))
* **elixir:** ignore quote spoofing inside comments ([#1460](https://github.com/ben-ranford/lopper/issues/1460)) ([5eae2f2](https://github.com/ben-ranford/lopper/commit/5eae2f2527793d300d94cf7cdecbd7b556cd0808))
* **jvm:** confine detected module roots ([#1484](https://github.com/ben-ranford/lopper/issues/1484)) ([8459ad7](https://github.com/ben-ranford/lopper/commit/8459ad756969221495564c638135cdd16dc16e4c))
* **kotlin:** parse backtick import aliases ([#1478](https://github.com/ben-ranford/lopper/issues/1478)) ([8772bcc](https://github.com/ben-ranford/lopper/commit/8772bcc70d051a0fe54de0840f849aadf6ba3ac3))
* **mcp:** confine baseline store paths to repo ([#1458](https://github.com/ben-ranford/lopper/issues/1458)) ([137eb90](https://github.com/ben-ranford/lopper/commit/137eb90e5d1469d88cf11bf86bafa4179c972b68))
* **mcp:** reuse trusted read-only cache aliases ([#1485](https://github.com/ben-ranford/lopper/issues/1485)) ([80c2c55](https://github.com/ben-ranford/lopper/commit/80c2c551e7275cff84ee1c2d5283bceff822104a))
* **portability:** define Windows test compilation boundary ([#1475](https://github.com/ben-ranford/lopper/issues/1475)) ([e1e97fb](https://github.com/ben-ranford/lopper/commit/e1e97fbeacc7ae4b139ec54a1b26fb61ad076f36))
* **pr-review:** gate PEP 440 downgrades ([#1479](https://github.com/ben-ranford/lopper/issues/1479)) ([9303d0a](https://github.com/ben-ranford/lopper/commit/9303d0a3d2f6fc6b2e55b3a1cb14abe8f0bc819d))
* **profile:** block symlink-followed output writes ([#1459](https://github.com/ben-ranford/lopper/issues/1459)) ([6b88668](https://github.com/ben-ranford/lopper/commit/6b8866862fb500b3bff93165a4b6b15eec26b5c6))
* **python:** reject symlinked src roots ([#1465](https://github.com/ben-ranford/lopper/issues/1465)) ([3e6bdf6](https://github.com/ben-ranford/lopper/commit/3e6bdf69e4eb0b7d15011331b88ef9729e3d48ba))
* **release:** generate VS Code extension release notes ([#1482](https://github.com/ben-ranford/lopper/issues/1482)) ([1148bf8](https://github.com/ben-ranford/lopper/commit/1148bf872253b9d9e100d6e184960a4873ab2b5c))
* **release:** harden VS Code release notes ([1148bf8](https://github.com/ben-ranford/lopper/commit/1148bf872253b9d9e100d6e184960a4873ab2b5c))
* **release:** scope release notes push credentials ([#1499](https://github.com/ben-ranford/lopper/issues/1499)) ([abbc768](https://github.com/ben-ranford/lopper/commit/abbc768983bf2c545e2364dee501a534cabae2a8))
* **vscode:** short-circuit untrusted local binary checks ([#1466](https://github.com/ben-ranford/lopper/issues/1466)) ([9490979](https://github.com/ben-ranford/lopper/commit/9490979f1bbd1eaefa437aef50443d8460c22f37))
* **workspace:** support SHA-256 baseline keys ([#1480](https://github.com/ben-ranford/lopper/issues/1480)) ([b7f7211](https://github.com/ben-ranford/lopper/commit/b7f721116635e7539fc6877f2d3ea1c25e32c013))


### Code Refactoring

* **dashboard:** share path containment guards ([#1467](https://github.com/ben-ranford/lopper/issues/1467)) ([b395b8a](https://github.com/ben-ranford/lopper/commit/b395b8a5b2a913b14297ca8a838365fc02e829ca))
* extract bench gate script ([#1476](https://github.com/ben-ranford/lopper/issues/1476)) ([6b1378c](https://github.com/ben-ranford/lopper/commit/6b1378c88a34fc44f9d6961a17d26a030f4cc79c))

## [1.8.4](https://github.com/ben-ranford/lopper/compare/v1.8.3...v1.8.4) (2026-07-31)


### Bug Fixes

* **app:** bound lockfile-drift manifest reads ([#1412](https://github.com/ben-ranford/lopper/issues/1412)) ([2b003e6](https://github.com/ben-ranford/lopper/commit/2b003e63b1fcd40553075c9a2adc86ddc8e4b557))
* **cache:** distrust default repo-local hits ([#1440](https://github.com/ben-ranford/lopper/issues/1440)) ([7e89b56](https://github.com/ben-ranford/lopper/commit/7e89b56c2bd06e2369768520e56c2395152a3d29))
* **ci:** fail closed without memory baseline ([#1432](https://github.com/ben-ranford/lopper/issues/1432)) ([322b90b](https://github.com/ben-ranford/lopper/commit/322b90be13abb3fa907fa1eb140c3f65a8d461fe))
* **ci:** pin benchmark definitions across revisions ([#1442](https://github.com/ben-ranford/lopper/issues/1442)) ([9f4f019](https://github.com/ben-ranford/lopper/commit/9f4f0190d5fd097c684c8ccdb6d9844b652b2208))
* **ci:** pin memory benchmark Go toolchain ([#1443](https://github.com/ben-ranford/lopper/issues/1443)) ([2140b01](https://github.com/ben-ranford/lopper/commit/2140b01a59b4acb0e7600c19cd91313baa98647c))
* **ci:** reject incomplete benchmark comparisons ([#1419](https://github.com/ben-ranford/lopper/issues/1419)) ([9a237bd](https://github.com/ben-ranford/lopper/commit/9a237bd1f7524572a4e3b7ee3ff72a11cb53af50))
* **ci:** reject invalid benchmark thresholds ([#1448](https://github.com/ben-ranford/lopper/issues/1448)) ([6939fa3](https://github.com/ben-ranford/lopper/commit/6939fa3de42db738d5653a3ae4c7ada22e2535f2))
* **js:** bound untrusted source reads ([#1436](https://github.com/ben-ranford/lopper/issues/1436)) ([5130d7e](https://github.com/ben-ranford/lopper/commit/5130d7e0ff219c7d9fb261e4816e5bd9ce34c978))
* **js:** suppress removals for incomplete coverage ([#1446](https://github.com/ben-ranford/lopper/issues/1446)) ([5382ce1](https://github.com/ben-ranford/lopper/commit/5382ce100140939c8038f955397acbeea537502a))
* **jvm:** bound symlinked Gradle and source reads ([#1420](https://github.com/ben-ranford/lopper/issues/1420)) ([4ee1d08](https://github.com/ben-ranford/lopper/commit/4ee1d08dfbe1ba7f0b7f8820cdd1836c9dc0cca6))
* **mcp:** force analysis cache read-only ([#1431](https://github.com/ben-ranford/lopper/issues/1431)) ([f7f2d68](https://github.com/ben-ranford/lopper/commit/f7f2d68bbf6bb1b90d938902c5320d1526e5c92d))
* **report:** keep unevaluable OSV matches actionable ([#1417](https://github.com/ben-ranford/lopper/issues/1417)) ([bb9b6b5](https://github.com/ben-ranford/lopper/commit/bb9b6b57446e89be3498fd4e8030775ce33139e0))
* **runtime:** bound runtime trace loading ([#1413](https://github.com/ben-ranford/lopper/issues/1413)) ([ad1b792](https://github.com/ben-ranford/lopper/commit/ad1b792d4fdf9dea7384bc434db1fca876511b4a))
* **runtime:** bound trace loading work ([#1441](https://github.com/ben-ranford/lopper/issues/1441)) ([54bbfaa](https://github.com/ben-ranford/lopper/commit/54bbfaa72553901e7467333de50bb65c52a541df))
* **runtime:** redact absolute runtime context paths ([#1433](https://github.com/ben-ranford/lopper/issues/1433)) ([6bbcf71](https://github.com/ben-ranford/lopper/commit/6bbcf715f66c03599180c96d5e46444b24bd458a))
* **runtime:** refresh traces on cache hits ([#1439](https://github.com/ben-ranford/lopper/issues/1439)) ([1657e48](https://github.com/ben-ranford/lopper/commit/1657e4832c5a3174905197c34da4092298c0646f))
* **test:** keep advisory RLIMIT test off Windows ([#1450](https://github.com/ben-ranford/lopper/issues/1450)) ([7366d81](https://github.com/ben-ranford/lopper/commit/7366d8128ebab0406228a6ae090b240755caf7f5))


### Code Refactoring

* **analysis:** centralize cache atomic writes ([#1418](https://github.com/ben-ranford/lopper/issues/1418)) ([54f70eb](https://github.com/ben-ranford/lopper/commit/54f70eb219fbd6c71f7d34039af96d398e07e021))
* **baseline:** share typed snapshot envelope and validation ([#1414](https://github.com/ben-ranford/lopper/issues/1414)) ([62088ba](https://github.com/ben-ranford/lopper/commit/62088ba088a5ffdcb4e665bfe6dad904d1e67554))

## [1.8.3](https://github.com/ben-ranford/lopper/compare/v1.8.2...v1.8.3) (2026-07-23)


### Preview Features

* **v1.9:** add dependency review workflows ([#1192](https://github.com/ben-ranford/lopper/issues/1192)) ([ab99688](https://github.com/ben-ranford/lopper/commit/ab996882a72f32f7bc6b23013839a833a6d684fd))


### Bug Fixes

* **ci:** bind regression proof to exact package ([#1400](https://github.com/ben-ranford/lopper/issues/1400)) ([50608eb](https://github.com/ben-ranford/lopper/commit/50608eb75ba37e53c3791c4a09af00bd3e5c5683))
* **ci:** isolate feature-flag workflow tokens ([#1302](https://github.com/ben-ranford/lopper/issues/1302)) ([3e6075b](https://github.com/ben-ranford/lopper/commit/3e6075b521fb8a942c5a6b302d9fce994de59066))
* **ci:** isolate PR report publication credentials ([#1308](https://github.com/ben-ranford/lopper/issues/1308)) ([1883dd5](https://github.com/ben-ranford/lopper/commit/1883dd5b1bda1e5fb74134b1be60989aa09560a0))
* **ci:** pin privileged PR workflow actions ([#1306](https://github.com/ben-ranford/lopper/issues/1306)) ([a738c19](https://github.com/ben-ranford/lopper/commit/a738c199f836f9314a0e57f6e6c5602c77e41e8a))
* **ci:** pin Sonar review action ([#1305](https://github.com/ben-ranford/lopper/issues/1305)) ([6b8c0b7](https://github.com/ben-ranford/lopper/commit/6b8c0b7faf05eec81da4fcae0a4707cf17cd299d))
* **ci:** refresh stale queue follower status ([#1330](https://github.com/ben-ranford/lopper/issues/1330)) ([3608889](https://github.com/ben-ranford/lopper/commit/3608889b917b58cd9678b8e337fc828efae91af5))
* **ci:** render sanitized feature flag markdown ([#1407](https://github.com/ben-ranford/lopper/issues/1407)) ([4971b2f](https://github.com/ben-ranford/lopper/commit/4971b2f2796a4ca16dda91d3b08293a7f9e93dce))
* **ci:** revalidate queue base before merge ([#1300](https://github.com/ben-ranford/lopper/issues/1300)) ([c99b196](https://github.com/ben-ranford/lopper/commit/c99b1961ba677428893cd0723a7a278edce8f6ca))
* **pr-metadata:** require trusted release-please identity ([#1301](https://github.com/ben-ranford/lopper/issues/1301)) ([b966b02](https://github.com/ben-ranford/lopper/commit/b966b021201adf2a983e5e9372d5344c212aea48))
* **release:** gate rolling ghcr publication ([#1303](https://github.com/ben-ranford/lopper/issues/1303)) ([3a958f8](https://github.com/ben-ranford/lopper/commit/3a958f8d44a7bf676f719aa6b061b65a99940a13))
* **release:** run source CI before publish ([#1304](https://github.com/ben-ranford/lopper/issues/1304)) ([9475263](https://github.com/ben-ranford/lopper/commit/947526370f1b360768f5339279766d3a612153c1))
* **report:** preserve highest OSV duplicate severity ([#1353](https://github.com/ben-ranford/lopper/issues/1353)) ([42919c7](https://github.com/ben-ranford/lopper/commit/42919c72226f65c3f80aef866b9b486a2304d8f1))
* **report:** sanitize PR comment markdown ([#1307](https://github.com/ben-ranford/lopper/issues/1307)) ([9064e31](https://github.com/ben-ranford/lopper/commit/9064e31fd3b8093c5ea36288b360cecc7ea42072))

## [1.8.2](https://github.com/ben-ranford/lopper/compare/v1.8.1...v1.8.2) (2026-07-20)


### Bug Fixes

* **ci:** avoid persisting release credentials ([#1197](https://github.com/ben-ranford/lopper/issues/1197)) ([a17f032](https://github.com/ben-ranford/lopper/commit/a17f032d5a9cbaad1bdda63fa6b70fc08e8c420f))
* **ci:** scope release publish secrets ([#1205](https://github.com/ben-ranford/lopper/issues/1205)) ([def3348](https://github.com/ben-ranford/lopper/commit/def334843111544012502555019719e7869b8098))
* **dashboard:** secure output writes ([#1200](https://github.com/ben-ranford/lopper/issues/1200)) ([52de59c](https://github.com/ben-ranford/lopper/commit/52de59c070504c17da29f80554484dfe364fe917))
* **git:** harden lockfile drift invocations ([#1199](https://github.com/ben-ranford/lopper/issues/1199)) ([64214f4](https://github.com/ben-ranford/lopper/commit/64214f4c9e780371ac90af2b587f943c4811f9d3))
* **release:** close late publication review findings ([#1209](https://github.com/ben-ranford/lopper/issues/1209)) ([ee800cb](https://github.com/ben-ranford/lopper/commit/ee800cb1126f770e157f0e0b20f860e5fee7cd17))
* **release:** inline trusted GHCR tag sanitization ([#1204](https://github.com/ben-ranford/lopper/issues/1204)) ([03422ad](https://github.com/ben-ranford/lopper/commit/03422add573be9d9c64da0cbb93fca65cbbd1c14))
* **release:** isolate publication artifact trust boundaries ([#1211](https://github.com/ben-ranford/lopper/issues/1211)) ([7649be5](https://github.com/ben-ranford/lopper/commit/7649be5cb5c135df6c5721e06d8c84e81f413723))
* **release:** keep prior feature catalogs workspace-relative ([#1212](https://github.com/ben-ranford/lopper/issues/1212)) ([8135de6](https://github.com/ben-ranford/lopper/commit/8135de65e2948f1f0571dc0f769505cf2af0d690))
* **release:** prevent Homebrew tap token leakage ([#1198](https://github.com/ben-ranford/lopper/issues/1198)) ([3fb86d2](https://github.com/ben-ranford/lopper/commit/3fb86d2d476ad65d0c439b235a3db5d48fffe5f5))
* **release:** prevent workflow PAT exposure ([#1201](https://github.com/ben-ranford/lopper/issues/1201)) ([16e3a2b](https://github.com/ben-ranford/lopper/commit/16e3a2b128cfacf9a67b8e71100db365dcd9208f))
* **report:** handle empty baseline snapshot summaries ([#1195](https://github.com/ben-ranford/lopper/issues/1195)) ([f6bd435](https://github.com/ben-ranford/lopper/commit/f6bd43565f3a44839e7ed096d7ab2f7508989b9c))
* **rust:** precompute use declaration token hits ([#1196](https://github.com/ben-ranford/lopper/issues/1196)) ([b2a7fef](https://github.com/ben-ranford/lopper/commit/b2a7fefe53bef4b5b3cb381ba4f53f3b422bc0f2))
* **swift:** bound unqualified usage generic scan ([#1194](https://github.com/ben-ranford/lopper/issues/1194)) ([75449c1](https://github.com/ben-ranford/lopper/commit/75449c1fca0280061b52b00ed5bd075ec813dbf7))
* validate manual release source ([#1203](https://github.com/ben-ranford/lopper/issues/1203)) ([03a4915](https://github.com/ben-ranford/lopper/commit/03a49151e1a12148a929f7b54e85a339f882bba0))
* **vscode:** reject untrusted workspace symlink binaries ([#1202](https://github.com/ben-ranford/lopper/issues/1202)) ([4b33ccd](https://github.com/ben-ranford/lopper/commit/4b33ccd5d1dcffeaa0e4bc31049821796d18d732))


### Code Refactoring

* **rust:** remove unreachable decoder branches ([#1210](https://github.com/ben-ranford/lopper/issues/1210)) ([8cc89bb](https://github.com/ben-ranford/lopper/commit/8cc89bb8c67f5c11f70c29b55a35f862bd5c2d13))

## [1.8.1](https://github.com/ben-ranford/lopper/compare/v1.8.0...v1.8.1) (2026-07-14)


### Features

* **baseline:** add safe snapshot discovery ([#1170](https://github.com/ben-ranford/lopper/issues/1170)) ([98ad74e](https://github.com/ben-ranford/lopper/commit/98ad74e3e5338ae763e3a63be9f02733caf55b16))
* **flags:** graduate targeted v1.8.1 features ([#1191](https://github.com/ben-ranford/lopper/issues/1191)) ([4405146](https://github.com/ben-ranford/lopper/commit/4405146efdb944fa43a6cdd4d66b46153c751b48))
* **runtime:** support safe Python runner profiles ([#1167](https://github.com/ben-ranford/lopper/issues/1167)) ([2d61350](https://github.com/ben-ranford/lopper/commit/2d613501ccb83f020c921bfc2d19e8102076b66c))
* **vscode:** add preview capability parity ([#1180](https://github.com/ben-ranford/lopper/issues/1180)) ([93a0954](https://github.com/ben-ranford/lopper/commit/93a0954085917acc7e9283ce2383b0b00c0d306a))


### Bug Fixes

* **cli:** align feature defaults and help ([#1169](https://github.com/ben-ranford/lopper/issues/1169)) ([b39102d](https://github.com/ben-ranford/lopper/commit/b39102d6a2d0544d53dc4d6a69efb48c89fa35b5))
* **report:** validate and stabilize CycloneDX exports ([#1166](https://github.com/ben-ranford/lopper/issues/1166)) ([69c4525](https://github.com/ben-ranford/lopper/commit/69c4525f78848497a4574a8875dde3f426ba53dd))
* **rust:** ignore multiline alias declaration hits ([#1171](https://github.com/ben-ranford/lopper/issues/1171)) ([8b98f76](https://github.com/ben-ranford/lopper/commit/8b98f76a49ea5b8c2a12be956d6c42c7278ef0fd))
* **shared:** count Unicode import aliases as used ([#1165](https://github.com/ben-ranford/lopper/issues/1165)) ([bcf01d1](https://github.com/ben-ranford/lopper/commit/bcf01d1b6141e7c719c2b5b45c9789a73ded0886))
* **sonar:** exclude intentional dependency fixtures ([#1182](https://github.com/ben-ranford/lopper/issues/1182)) ([22b85eb](https://github.com/ben-ranford/lopper/commit/22b85eb225f5c86854d8859b2e9fee77a3bb8414))
* **swift:** exclude cross-file local types from usage ([#1168](https://github.com/ben-ranford/lopper/issues/1168)) ([1f84518](https://github.com/ben-ranford/lopper/commit/1f845182ca6a6062ce461c9d232d7a5f94dbeb17))
* **vscode:** preserve diagnostics when refresh is cancelled ([#1164](https://github.com/ben-ranford/lopper/issues/1164)) ([589eeb3](https://github.com/ben-ranford/lopper/commit/589eeb350d4bc6c1df2d39dbbedaf77e2d4fdcc2))


### Code Refactoring

* **report:** make PR-comment formatter lint-clean ([#1152](https://github.com/ben-ranford/lopper/issues/1152)) ([f8051d1](https://github.com/ben-ranford/lopper/commit/f8051d1c0cadeb1908758a75698c343d661d6356))

## [1.8.0](https://github.com/ben-ranford/lopper/compare/v1.7.0...v1.8.0) (2026-07-11)


### Features

* add preview reachability-weighted vulnerability prioritization ([11bdb30](https://github.com/ben-ranford/lopper/commit/11bdb30669767aac967a6324a82921cf2ad61e8d))
* **dashboard:** add preview remediation queue for [#1096](https://github.com/ben-ranford/lopper/issues/1096) ([e151054](https://github.com/ben-ranford/lopper/commit/e15105466f026ded20651f9583cdf936ec068ffa))
* **featureflags:** add v2 stable aliases ([84b4a33](https://github.com/ben-ranford/lopper/commit/84b4a33801c967d14e2534bfad344891e7f56154))
* **remediation:** support python safe codemod suggestions ([e6392af](https://github.com/ben-ranford/lopper/commit/e6392af2969fcc7cd5448e4589351d07b9fc20a8))
* **report:** add preview CycloneDX SBOM export ([#1106](https://github.com/ben-ranford/lopper/issues/1106)) ([5ea7cc0](https://github.com/ben-ranford/lopper/commit/5ea7cc02199ff17230110ef14ed450ded5b7d0b0))
* **report:** add runtime trace baseline diffs ([570de95](https://github.com/ben-ranford/lopper/commit/570de95b2f778dd99f86e394669d1964bc7e2d8a))
* **runtime:** capture Python imports during tests ([#1108](https://github.com/ben-ranford/lopper/issues/1108)) ([a2a9744](https://github.com/ben-ranford/lopper/commit/a2a974417d6d148133352eeebcfb4c6e0bdcda77))


### Bug Fixes

* **deps:** update dependency adm-zip to ^0.6.0 ([#1128](https://github.com/ben-ranford/lopper/issues/1128)) ([33eaa7c](https://github.com/ben-ranford/lopper/commit/33eaa7c5d2af6123f5763bbe1bce81a8e69fbd13))
* **deps:** update module github.com/pelletier/go-toml/v2 to v2.4.3 ([#1124](https://github.com/ben-ranford/lopper/issues/1124)) ([31ea825](https://github.com/ben-ranford/lopper/commit/31ea8252ef84913d0f60dfc6dc7107c7f1473af1))
* **deps:** update module golang.org/x/mod to v0.38.0 ([#1126](https://github.com/ben-ranford/lopper/issues/1126)) ([51759c1](https://github.com/ben-ranford/lopper/commit/51759c1def17c6358666abba8554d2caf2a30fba))

## [1.7.0](https://github.com/ben-ranford/lopper/compare/v1.6.1...v1.7.0) (2026-06-25)


### Features

* **dashboard:** support repoUrl config entries ([#1076](https://github.com/ben-ranford/lopper/issues/1076)) ([79d2750](https://github.com/ben-ranford/lopper/commit/79d2750620fad07ae269186cbe228e6b450148f3))
* **flags:** graduate LOP-FEAT-0009 to stable ([#1079](https://github.com/ben-ranford/lopper/issues/1079)) ([784ce5c](https://github.com/ben-ranford/lopper/commit/784ce5c832de8b4221cb3c735f37ad92089a4a8d))
* **flags:** graduate LOP-FEAT-0010 to stable ([#1084](https://github.com/ben-ranford/lopper/issues/1084)) ([e4b08eb](https://github.com/ben-ranford/lopper/commit/e4b08eb94c38d9c0c0a654e554bd6453899c9d0b))
* **flags:** graduate LOP-FEAT-0011 to stable ([#1085](https://github.com/ben-ranford/lopper/issues/1085)) ([d308263](https://github.com/ben-ranford/lopper/commit/d30826311f0debfc96556a51be44adc03c761f7e))
* **flags:** graduate LOP-FEAT-0012 to stable ([#1083](https://github.com/ben-ranford/lopper/issues/1083)) ([6026dfb](https://github.com/ben-ranford/lopper/commit/6026dfb034adb75946718cdf1ac406b065ab16cc))
* **mcp:** add explicit mutation tools ([#1078](https://github.com/ben-ranford/lopper/issues/1078)) ([e2cae53](https://github.com/ben-ranford/lopper/commit/e2cae53dc3e7aa68f997173576468599c8f8094a))
* **runtime:** add Python runtime trace annotations ([#1077](https://github.com/ben-ranford/lopper/issues/1077)) ([7f7105e](https://github.com/ben-ranford/lopper/commit/7f7105ebda5b85df5e24a8c710fdaa3ac9651876))
* **thresholds:** add built-in profile scaffolding ([#1075](https://github.com/ben-ranford/lopper/issues/1075)) ([af8322a](https://github.com/ben-ranford/lopper/commit/af8322a035e0726777687ab9346dd75b97faca2b))


### Bug Fixes

* **cli:** name snapshot path label ([ab832b9](https://github.com/ben-ranford/lopper/commit/ab832b9b5af7b879abe506480c2d3271f0ac4143))
* **dart:** simplify import scanning ([31565e5](https://github.com/ben-ranford/lopper/commit/31565e507d9a92014d89d964231d6993b5c11832))
* **deps:** update module github.com/pelletier/go-toml/v2 to v2.4.0 ([#1046](https://github.com/ben-ranford/lopper/issues/1046)) ([4262f6e](https://github.com/ben-ranford/lopper/commit/4262f6e7a58ed48964b4fb5d4ed7f7d553cd69c9))
* **dotnet:** simplify project reference parsing ([0f37123](https://github.com/ben-ranford/lopper/commit/0f37123593d5965600aa38149be57abf5f7066d8))
* **flags:** allow graduation PR metadata ([#1080](https://github.com/ben-ranford/lopper/issues/1080)) ([216b746](https://github.com/ben-ranford/lopper/commit/216b746637f4dbdf794b4cda084933debcb2e0c2))
* **flags:** derive graduation target series labels ([#1081](https://github.com/ben-ranford/lopper/issues/1081)) ([a180eb3](https://github.com/ben-ranford/lopper/commit/a180eb369e6d0631d96f5653c23ffa65d0416c15))
* **go:** inline adapter test condition ([2758ba3](https://github.com/ben-ranford/lopper/commit/2758ba3699a35b00ddf0f728f1f7750a6e10ec37))
* **go:** simplify helper path tests ([f1a3314](https://github.com/ben-ranford/lopper/commit/f1a3314f137f14063ce4f54088d731ea910dc5a3))
* **jvm:** simplify gradle build test ([5187005](https://github.com/ben-ranford/lopper/commit/518700584f3dfb83c958546e4ba650968da6793c))
* **jvm:** simplify gradle catalog test ([ab55645](https://github.com/ben-ranford/lopper/commit/ab55645f5eedda8cfdc9b7dc692e8d6838760852))
* **mcp:** make timeout cancellation test deterministic ([e94d2d9](https://github.com/ben-ranford/lopper/commit/e94d2d95befe39bc5dedffd2d015f06a28ba06a3))
* **release:** sanitize GHCR image tags ([#1073](https://github.com/ben-ranford/lopper/issues/1073)) ([6cb9a00](https://github.com/ben-ranford/lopper/commit/6cb9a00a0db88d32d92bf0ada104888fbb65d947))
* **release:** validate package version path ([9a2a7a0](https://github.com/ben-ranford/lopper/commit/9a2a7a07890d5d90816c0f5501fbc97c7e88fcbe))
* **report:** correct zero deltas and denied license summary ([#1072](https://github.com/ben-ranford/lopper/issues/1072)) ([e2e68b3](https://github.com/ben-ranford/lopper/commit/e2e68b3c3a1cebb55203997038d68d5771e7a818))
* **rust:** name manifest dependency sections ([77b63e3](https://github.com/ben-ranford/lopper/commit/77b63e3b78568603654f21374cf58a58a218700c))
* **rust:** simplify manifest scan path test ([4ef34f2](https://github.com/ben-ranford/lopper/commit/4ef34f204ee36341fa427f820384918da7e60d61))
* **rust:** simplify structured manifest tests ([2956b97](https://github.com/ben-ranford/lopper/commit/2956b97c6f07f9fe7199b2bd7d440e01992fc987))
* **sonar:** clear remaining main issues ([7f26f43](https://github.com/ben-ranford/lopper/commit/7f26f437ea72226dd22d7bc7484b5b56660fff2b))
* **testdata:** lock js esm fixture dependency ([59076a6](https://github.com/ben-ranford/lopper/commit/59076a69230772e5c2b888c4763085b0650bc6a2))
* **ui:** group detail row parameters ([5314da8](https://github.com/ben-ranford/lopper/commit/5314da84479c6c9027074e10a19f54a3bdc2efc6))
* **vscode:** avoid mutating reverse in path helper ([b11c4b9](https://github.com/ben-ranford/lopper/commit/b11c4b9232deefab044228ccbd3141aaa5082513))
* **vscode:** group codemod fetch parameters ([de4ce82](https://github.com/ben-ranford/lopper/commit/de4ce82eb85c7b0048940a15e9939bc6de3880fc))
* **vscode:** prefer at in runner tests ([256a817](https://github.com/ben-ranford/lopper/commit/256a817135385ed6140656a46b556042e3be5230))
* **vscode:** simplify managed binary cache assignment ([2fcf200](https://github.com/ben-ranford/lopper/commit/2fcf2004bb65c55d55ea9510d226a9f514df0dc9))
* **workspace:** simplify changed files tests ([eac8191](https://github.com/ben-ranford/lopper/commit/eac8191bdec3f007097eec05ad0a183ad150971c))


### Performance Improvements

* **analysis:** index changed package roots ([#1071](https://github.com/ben-ranford/lopper/issues/1071)) ([75275ab](https://github.com/ben-ranford/lopper/commit/75275ab2d2151cc6a8b216aec2d10bae0b92f523))

## [1.6.1](https://github.com/ben-ranford/lopper/compare/v1.6.0...v1.6.1) (2026-06-15)


### Bug Fixes

* **cli:** normalize flag parsing and version handling ([#1032](https://github.com/ben-ranford/lopper/issues/1032)) ([7de7fb8](https://github.com/ben-ranford/lopper/commit/7de7fb81372f88e14bf280e0cd09baa8951ab7ff))
* **lang:** handle inline go.mod require blocks ([#1033](https://github.com/ben-ranford/lopper/issues/1033)) ([ec3f466](https://github.com/ben-ranford/lopper/commit/ec3f466870dd35234eef021ece65a51bf010fcfd))
* **release:** gate skip-release on manual tag dispatches ([#1035](https://github.com/ben-ranford/lopper/issues/1035)) ([874d176](https://github.com/ben-ranford/lopper/commit/874d176e7b6c36eb38f69417a431feceeb7b6c4f))
* **release:** show only new stable defaults in published notes ([#1030](https://github.com/ben-ranford/lopper/issues/1030)) ([01184ae](https://github.com/ben-ranford/lopper/commit/01184ae60621c8efb64c282237bdf41ed9b65670))
* **ui:** make summary help rendering one-shot ([#1034](https://github.com/ben-ranford/lopper/issues/1034)) ([cf3927c](https://github.com/ben-ranford/lopper/commit/cf3927cc4a865873b989bd5af9f6b50eaefde9ca))
* **vscode:** harden workspace path and tar extraction ([#1037](https://github.com/ben-ranford/lopper/issues/1037)) ([3cefb67](https://github.com/ben-ranford/lopper/commit/3cefb678d1fb412376f690a84a6b06a726b1641b))
* **workspace:** preserve arrow substrings in changed files ([#1036](https://github.com/ben-ranford/lopper/issues/1036)) ([6e278a3](https://github.com/ben-ranford/lopper/commit/6e278a37365c66d4bf11ba5c89baad474aa16452))

## [1.6.0](https://github.com/ben-ranford/lopper/compare/v1.5.4...v1.6.0) (2026-06-12)


### Features

* **mcp:** add stdio server tools ([01d38ae](https://github.com/ben-ranford/lopper/commit/01d38aeacbf97c293c380bdbc669930cce94b79c))
* **report:** add baseline, provenance, and runtime context ([#977](https://github.com/ben-ranford/lopper/issues/977)) ([0faf079](https://github.com/ben-ranford/lopper/commit/0faf0792fee5e210c9a64f4d45b70682a53e728d))
* **report:** use non-relative impact signal ([2acb8b0](https://github.com/ben-ranford/lopper/commit/2acb8b0a84bc76d6d25f4a1f747589ef7d2c6a2d))
* **vscode:** add multi-root analysis workflows ([#978](https://github.com/ben-ranford/lopper/issues/978)) ([f72c0b5](https://github.com/ben-ranford/lopper/commit/f72c0b519f6d11f58009b9d8396a1b8622018f24))


### Bug Fixes

* **cli:** support output files outside dashboard ([d277fa3](https://github.com/ben-ranford/lopper/commit/d277fa3f80b0ccf0e6d61f754f756ec6498358aa))
* **codemod:** preserve mixed newlines when applying suggestions ([b65b276](https://github.com/ben-ranford/lopper/commit/b65b2760a02964f8f62721a51c8f5dbf4d8763e5))
* **core:** harden config, path, and output trust boundaries ([#976](https://github.com/ben-ranford/lopper/issues/976)) ([169988a](https://github.com/ben-ranford/lopper/commit/169988ac623c1367e39699fbd7dfce50a4736e7d))
* **dart:** harden Dart import parser comments ([f9b743d](https://github.com/ben-ranford/lopper/commit/f9b743dd04ba0d2ce22890b314c35ddbff5eb558))
* **dart:** honor raw string and block comment imports ([#968](https://github.com/ben-ranford/lopper/issues/968)) ([af1c2bc](https://github.com/ben-ranford/lopper/commit/af1c2bc160e80da966c2bdb81f58318f5b02bd60))
* **dashboard:** preserve repo identity for duplicates ([62a4fe3](https://github.com/ben-ranford/lopper/commit/62a4fe3559f59bd3f39afa531982ef4555f6aa17))
* **deps:** update module golang.org/x/mod to v0.37.0 ([#981](https://github.com/ben-ranford/lopper/issues/981)) ([54beddf](https://github.com/ben-ranford/lopper/commit/54beddfe53aa6aaf1dbff8e6288dfce0b10c8b06))
* **dotnet:** ignore commented imports and package refs ([9d76b72](https://github.com/ben-ranford/lopper/commit/9d76b72dad387c477ac2a15d93afec20063c9019))
* **dotnet:** ignore commented imports and package refs ([#970](https://github.com/ben-ranford/lopper/issues/970)) ([02a4123](https://github.com/ben-ranford/lopper/commit/02a41237901e1b801c8c98f45d9f5b28f3035c0f))
* **jvm:** harden JVM and Kotlin scan paths ([a8f2a6f](https://github.com/ben-ranford/lopper/commit/a8f2a6f28b5274805dc366ca8a22442296ce1f27))
* **jvm:** harden JVM and Kotlin scan paths ([#973](https://github.com/ben-ranford/lopper/issues/973)) ([a87435b](https://github.com/ben-ranford/lopper/commit/a87435b5b7ce01a2a7571a856a6861d3465c22d0))
* **lang:** harden python and elixir manifest parsing ([72adaaa](https://github.com/ben-ranford/lopper/commit/72adaaa613fe1d4572f041e97fc375e1688f2a15))
* **lang:** harden python and elixir manifest parsing ([#969](https://github.com/ben-ranford/lopper/issues/969)) ([ced1ad6](https://github.com/ben-ranford/lopper/commit/ced1ad69339ee73d76f513236af9efa1ab28d4f4))
* **lang:** parse manifests with structured parsers ([7578657](https://github.com/ben-ranford/lopper/commit/75786573b9903400e823dc3a73294a55dd3a24a5))
* **lang:** scan hoisted js and go monorepo sources ([11024bd](https://github.com/ben-ranford/lopper/commit/11024bdc37af903d03030407110d868cd76bac98))
* **mcp:** align tool schemas with accepted inputs ([9f7e598](https://github.com/ben-ranford/lopper/commit/9f7e598586f2a9d9b64b4b94bb6f6567fb6d1921))
* **policy:** clear Sonar parameter-count issues ([#975](https://github.com/ben-ranford/lopper/issues/975)) ([87506b9](https://github.com/ben-ranford/lopper/commit/87506b98c39564f03785791f03b5371a010bf79b))
* **policy:** preserve explicit clears and upstream deny state ([620634f](https://github.com/ben-ranford/lopper/commit/620634f0d9fa0a9962f93157c5fef3dbf749b738))
* **policy:** preserve explicit clears and upstream deny state ([#972](https://github.com/ben-ranford/lopper/issues/972)) ([3ca5e1c](https://github.com/ben-ranford/lopper/commit/3ca5e1cec9081c39eb462098b42715bed848a257))
* **powershell:** tighten requires directive matching ([a939edb](https://github.com/ben-ranford/lopper/commit/a939edba748b4b366e0169b159fd7d8399f206cc))
* **powershell:** tighten requires parsing ([#967](https://github.com/ben-ranford/lopper/issues/967)) ([617f5d0](https://github.com/ben-ranford/lopper/commit/617f5d0c6c20fb2ddff6a80c8c6f2b3804077928))
* **release:** harden workflow release config ([6098a6b](https://github.com/ben-ranford/lopper/commit/6098a6b83928a4bb9c723e47d45eda6079a982bb))
* **release:** promote v1.6.0 flags and decouple manual publish from tags ([#1023](https://github.com/ben-ranford/lopper/issues/1023)) ([c03864d](https://github.com/ben-ranford/lopper/commit/c03864d7e4cedb80b7be5f6d1a78b7f41b48666d))
* **rust:** harden import and workspace parsing ([31fd3ca](https://github.com/ben-ranford/lopper/commit/31fd3ca75aba7575144f5748b92a3ce1bc9ea0da))
* **rust:** harden import and workspace parsing ([#971](https://github.com/ben-ranford/lopper/issues/971)) ([a27d9ef](https://github.com/ben-ranford/lopper/commit/a27d9ef2fe59199597390b69f733535a23650a95))
* **tui:** reuse loaded summary for detail open ([58cf28d](https://github.com/ben-ranford/lopper/commit/58cf28dcb3e9504f85ed6b2d1cb5bb6cb459b2b1))
* **vscode:** avoid sync filesystem reads on save ([8454dc4](https://github.com/ben-ranford/lopper/commit/8454dc4470295a863576a5719369e2ebbf8b7604))
* **vscode:** harden lopper execution and managed installs ([338ddba](https://github.com/ben-ranford/lopper/commit/338ddba88df24508deed6af75ddeb7f821dae209))
* **vscode:** parallelize codemod refresh analysis ([012a865](https://github.com/ben-ranford/lopper/commit/012a8655d8ad5abed30bf8e7907539b79c210572))


### Code Refactoring

* **analysis:** derive report metrics before formatting ([74eec6d](https://github.com/ben-ranford/lopper/commit/74eec6ddb0ca7c57c9c35c78154bc42dc6a8da16))
* **app:** split lockfile drift seams ([cc5b617](https://github.com/ben-ranford/lopper/commit/cc5b6172912e2fbf111fbcbbc10e6c5cd4e7a6b9))
* **js:** split adapter dependency seams ([ac907e1](https://github.com/ben-ranford/lopper/commit/ac907e1a6c6ca3df35a0f5db0ea875ef4f3d50d1))
* **lang:** centralize dependency report weights ([2948bc3](https://github.com/ben-ranford/lopper/commit/2948bc34ede98ea6943d2e2bd805797f805d3311))
* **lang:** delegate resolver defaults and enable dupl ([1dc5d46](https://github.com/ben-ranford/lopper/commit/1dc5d46d798cfb1f489be18d27536deab35d5128))
* **lang:** route root signals through shared helper ([cbb55eb](https://github.com/ben-ranford/lopper/commit/cbb55ebabf729d16b18ae04ee6c13164a6d617bb))
* **lang:** standardize adapter file names ([dfeee59](https://github.com/ben-ranford/lopper/commit/dfeee59c89fe4db389079ca4c637460e8a881d26))
* **language:** return report result from adapters ([f167837](https://github.com/ben-ranford/lopper/commit/f16783723f6f38fb87b7f4f1f16f35404ebac047))
* **language:** use analysis options for adapters ([240f29d](https://github.com/ben-ranford/lopper/commit/240f29d7cc13d091f5a5079f1660cfd60277dfe3))
* **policy:** collapse optional pair helpers ([87506b9](https://github.com/ben-ranford/lopper/commit/87506b98c39564f03785791f03b5371a010bf79b))
* **report:** use non-relative impact signal ([2acb8b0](https://github.com/ben-ranford/lopper/commit/2acb8b0a84bc76d6d25f4a1f747589ef7d2c6a2d))
* **report:** use text templates for table sections ([5ec24b4](https://github.com/ben-ranford/lopper/commit/5ec24b4706fd96c463de70839ee99da614c74717))
* **safeio:** introduce filesystem interface ([556adaa](https://github.com/ben-ranford/lopper/commit/556adaa768c8b732dd459b7ff7a93019c282ee83))
* **tests:** rename coverage sweep files by behavior ([03472f3](https://github.com/ben-ranford/lopper/commit/03472f3dba6098b51b76415209425132976476a1))
