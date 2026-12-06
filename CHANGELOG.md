# Changelog

Every release of Jidoka, newest first. Release-please writes each section from the Conventional Commit titles of the pull requests merged since the last release.

## [0.3.0](https://github.com/LeonBerner/jidoka/compare/v0.2.0...v0.3.0) (2026-12-06)


### Features

* **api:** define the public API in a protobuf contract, starting with runners ([#107](https://github.com/LeonBerner/jidoka/issues/107)) ([c5de673](https://github.com/LeonBerner/jidoka/commit/c5de6731be40133068cd99d21e086fb54071f0b3))
* **api:** move automations, pipelines and agents onto the contract ([#109](https://github.com/LeonBerner/jidoka/issues/109)) ([b0f73ff](https://github.com/LeonBerner/jidoka/commit/b0f73ff9a2f0adaf23d1302cedd003eaf4d14a36))
* **api:** move identity, settings and insights onto the contract and delete api.js ([#110](https://github.com/LeonBerner/jidoka/issues/110)) ([bfdff2d](https://github.com/LeonBerner/jidoka/commit/bfdff2d1c145ec9c3769acd728164629cb7de5a7))
* **api:** move jobs and runs onto the contract ([#108](https://github.com/LeonBerner/jidoka/issues/108)) ([ca35912](https://github.com/LeonBerner/jidoka/commit/ca35912aeef728a810f818bee4a40adedc33644f))
* **engine:** persist content-addressed factory snapshots per run ([#103](https://github.com/LeonBerner/jidoka/issues/103)) ([3a17932](https://github.com/LeonBerner/jidoka/commit/3a17932fb0e1f1aa18452ceaf5c3d14559a9ef32))
* **forge:** add a Forgejo code-host adapter ([#43](https://github.com/LeonBerner/jidoka/issues/43)) ([976c196](https://github.com/LeonBerner/jidoka/commit/976c1960a9356026cc19a503e16747d751741944))
* **runner:** sandbox local steps with macOS Seatbelt ([#48](https://github.com/LeonBerner/jidoka/issues/48)) ([237c58f](https://github.com/LeonBerner/jidoka/commit/237c58f0b8ca905d88326bf8ff865a6f23ab0521))
* **runner:** show sandbox denials and local (seatbelt) runners ([#54](https://github.com/LeonBerner/jidoka/issues/54)) ([31cefbd](https://github.com/LeonBerner/jidoka/commit/31cefbd74754c91513de9e47b5d24244d0aeacc0))
* take work from Forgejo issues ([#45](https://github.com/LeonBerner/jidoka/issues/45)) ([e395b61](https://github.com/LeonBerner/jidoka/commit/e395b61b6caf464ef32142ed42c62bd66bb407e0))
* **web:** add design tokens, light theme and UI primitives ([#49](https://github.com/LeonBerner/jidoka/issues/49)) ([d8c56f9](https://github.com/LeonBerner/jidoka/commit/d8c56f9fd4647afb5a0aab85af404cc1d9b64e80))
* **web:** add waiting-on-me inbox, command palette and new app shell ([#52](https://github.com/LeonBerner/jidoka/issues/52)) ([f86e356](https://github.com/LeonBerner/jidoka/commit/f86e3567a77d945c0d0ee779579e8dac6c2e9580))
* **web:** draw hairline figures in empty states and sign-in ([#51](https://github.com/LeonBerner/jidoka/issues/51)) ([4451f27](https://github.com/LeonBerner/jidoka/commit/4451f27b85a6788b527d06690322ddbb72f8e92e))
* **web:** load server state through Connect-Query ([#136](https://github.com/LeonBerner/jidoka/issues/136)) ([e9b3c75](https://github.com/LeonBerner/jidoka/commit/e9b3c751bd14f4632cc765ddac178e77c8af3dfd))
* **web:** rebuild Automations on design-system primitives ([#102](https://github.com/LeonBerner/jidoka/issues/102)) ([7201e5d](https://github.com/LeonBerner/jidoka/commit/7201e5d8c1f3922468e46762e1c0a780b1fec600))
* **web:** rebuild github and linear settings on design system ([#63](https://github.com/LeonBerner/jidoka/issues/63)) ([f65ebc5](https://github.com/LeonBerner/jidoka/commit/f65ebc5a723f585611283895d3c603392c56e431))
* **web:** rebuild job detail on design tokens and primitives ([#59](https://github.com/LeonBerner/jidoka/issues/59)) ([bd30269](https://github.com/LeonBerner/jidoka/commit/bd30269dfc2b01a4a7ddf9be51448836b51ecf54))
* **web:** rebuild new job on the design system primitives ([#58](https://github.com/LeonBerner/jidoka/issues/58)) ([c2eb042](https://github.com/LeonBerner/jidoka/commit/c2eb04209a980ece49cf20f0428f3f9ef00e61f3))
* **web:** rebuild Settings pipelines and agents on PipelineStrip and delete the legacy layer ([#106](https://github.com/LeonBerner/jidoka/issues/106)) ([46429b0](https://github.com/LeonBerner/jidoka/commit/46429b03f21ddbb7bd6d9afbf94bf009557f8d22))
* **web:** rebuild settings shell, overview and projects on tokens ([#55](https://github.com/LeonBerner/jidoka/issues/55)) ([eee96ef](https://github.com/LeonBerner/jidoka/commit/eee96ef799079b3ad19bd95a1815058759f1521b))
* **web:** rebuild settings team and my account on primitives ([#64](https://github.com/LeonBerner/jidoka/issues/64)) ([594fda9](https://github.com/LeonBerner/jidoka/commit/594fda9a1cda989d8eae5704436976c48edcf0bf))
* **web:** rebuild settings tokens on design-system primitives ([#68](https://github.com/LeonBerner/jidoka/issues/68)) ([60a9852](https://github.com/LeonBerner/jidoka/commit/60a985240f8fa2d7faef145c59d49d7230c2905d))
* **web:** rebuild the dashboard on the design system primitives ([#56](https://github.com/LeonBerner/jidoka/issues/56)) ([8fc22d9](https://github.com/LeonBerner/jidoka/commit/8fc22d9042d359f153cac81dff87467ae62cb27b))
* **web:** rebuild the jobs screen on design-system primitives ([#57](https://github.com/LeonBerner/jidoka/issues/57)) ([21fee28](https://github.com/LeonBerner/jidoka/commit/21fee28f8bfcffdbf5566db039f350ad38d68c55))
* **web:** rebuild the runners screen on design-system primitives ([#61](https://github.com/LeonBerner/jidoka/issues/61)) ([dc01526](https://github.com/LeonBerner/jidoka/commit/dc015260c699adf58d486754a1955026d06822b3))
* **web:** rebuild the sign-in screen on design-system primitives ([#62](https://github.com/LeonBerner/jidoka/issues/62)) ([dc7e3df](https://github.com/LeonBerner/jidoka/commit/dc7e3df7ca8becf9435e4e8dc36ac649597f9cc6))


### Fixes

* harden merging, the runner sandbox and the VM deploy ([#60](https://github.com/LeonBerner/jidoka/issues/60)) ([85102cb](https://github.com/LeonBerner/jidoka/commit/85102cb76200282d65f6b9dc5a88fde593ac9112))
* **runner:** run host-side git without workspace-configured programs ([#46](https://github.com/LeonBerner/jidoka/issues/46)) ([c9ad9ac](https://github.com/LeonBerner/jidoka/commit/c9ad9ac37c17c50b8f74e74223ec10f5d3c49fda))
* **runner:** take the merge hand-off only from the merge step ([#65](https://github.com/LeonBerner/jidoka/issues/65)) ([56d7202](https://github.com/LeonBerner/jidoka/commit/56d720284892208a23c4167b6d0a1d8a22f7e47a))

## [0.2.0](https://github.com/LeonBerner/jidoka/compare/v0.1.0...v0.2.0) (2026-12-03)


### Features

* put code-host operations behind a Forge seam ([#13](https://github.com/LeonBerner/jidoka/issues/13)) ([ca648f3](https://github.com/LeonBerner/jidoka/commit/ca648f31a9b27b54d6286dafbacb9485b4053edb))


### Fixes

* **runner:** say when a failed run saves no checkpoint ([#42](https://github.com/LeonBerner/jidoka/issues/42)) ([5d5652c](https://github.com/LeonBerner/jidoka/commit/5d5652cb40fbdbef5ac7a5cefb90a66fbba7c84e))

## [0.1.0](https://github.com/LeonBerner/jidoka/releases/tag/v0.1.0) (2026-12-03)

First public release.
