# Changelog

Every release of Jidoka, newest first. Release-please writes each section from the Conventional Commit titles of the pull requests merged since the last release.

## [0.3.0](https://github.com/LeonBerner/jidoka/compare/v0.2.0...v0.3.0) (2026-12-12)


### ⚠ BREAKING CHANGES

* **mcp:** generate the MCP tools from the API contract and run them as Connect procedures ([#143](https://github.com/LeonBerner/jidoka/issues/143))
* rename ticket to job and preset to pipeline everywhere, and start job IDs with j_ ([#138](https://github.com/LeonBerner/jidoka/issues/138))

### Features

* **agentrunner:** give each runner slot a step user of its own ([#265](https://github.com/LeonBerner/jidoka/issues/265)) ([188943f](https://github.com/LeonBerner/jidoka/commit/188943f133720c2de325bde4256ce6c67c868cfb))
* **api:** define the public API in a protobuf contract, starting with runners ([#107](https://github.com/LeonBerner/jidoka/issues/107)) ([c5de673](https://github.com/LeonBerner/jidoka/commit/c5de6731be40133068cd99d21e086fb54071f0b3))
* **api:** move automations, pipelines and agents onto the contract ([#109](https://github.com/LeonBerner/jidoka/issues/109)) ([b0f73ff](https://github.com/LeonBerner/jidoka/commit/b0f73ff9a2f0adaf23d1302cedd003eaf4d14a36))
* **api:** move identity, settings and insights onto the contract and delete api.js ([#110](https://github.com/LeonBerner/jidoka/issues/110)) ([bfdff2d](https://github.com/LeonBerner/jidoka/commit/bfdff2d1c145ec9c3769acd728164629cb7de5a7))
* **api:** move jobs and runs onto the contract ([#108](https://github.com/LeonBerner/jidoka/issues/108)) ([ca35912](https://github.com/LeonBerner/jidoka/commit/ca35912aeef728a810f818bee4a40adedc33644f))
* **archtest:** limit file size, require module guides and give every tested package a tier ([#145](https://github.com/LeonBerner/jidoka/issues/145)) ([cd7843c](https://github.com/LeonBerner/jidoka/commit/cd7843ca210ac28711104ce1aa5913efa5276ac1))
* **cli:** give jidoka reload a short-lived loopback-only token ([#200](https://github.com/LeonBerner/jidoka/issues/200)) ([8cd2fff](https://github.com/LeonBerner/jidoka/commit/8cd2fff53e878b4f41d65819f793f5de6ac86183))
* **controlplane:** make the API tier stateless and prove it behind a load balancer ([#174](https://github.com/LeonBerner/jidoka/issues/174)) ([c5bd289](https://github.com/LeonBerner/jidoka/commit/c5bd28918b66083e00710821c851d7647b4fe4b5))
* **controlplane:** run the control plane as separate roles from one binary ([#172](https://github.com/LeonBerner/jidoka/issues/172)) ([515791d](https://github.com/LeonBerner/jidoka/commit/515791d20fca64e192bf8f986ed9c6ede606cf31))
* **deploy:** add a runner image with Chromium for Playwright ([#266](https://github.com/LeonBerner/jidoka/issues/266)) ([6b4101e](https://github.com/LeonBerner/jidoka/commit/6b4101eed53b91a46e5468b8e63decca22d603cc))
* **docker:** run Jidoka in one container ([#255](https://github.com/LeonBerner/jidoka/issues/255)) ([3f1ca7e](https://github.com/LeonBerner/jidoka/commit/3f1ca7e0db6388dabb76df1f05f850ed0e82e258))
* **e2brunner:** run each run in its own E2B sandbox with e2brunner.Connector ([#199](https://github.com/LeonBerner/jidoka/issues/199)) ([f4355ee](https://github.com/LeonBerner/jidoka/commit/f4355ee242d7c3c22aa86321932fad308939534d))
* **engine:** cap how many jobs a project runs at once ([#241](https://github.com/LeonBerner/jidoka/issues/241)) ([52f189a](https://github.com/LeonBerner/jidoka/commit/52f189a4f7869becd6d0ce7b11ee536fb7f4b454))
* **engine:** delete a job's screenshots branch once nothing shows it ([#271](https://github.com/LeonBerner/jidoka/issues/271)) ([d7fd5db](https://github.com/LeonBerner/jidoka/commit/d7fd5dbc55d6e3b7d0742582540e03a1b2b4c763))
* **engine:** fail a job whose run waits too long for a runner ([#238](https://github.com/LeonBerner/jidoka/issues/238)) ([6adbddd](https://github.com/LeonBerner/jidoka/commit/6adbdddd42b41e128fe04c2977a23f49c67c0d3f))
* **engine:** make the durable orchestrator the only one ([#169](https://github.com/LeonBerner/jidoka/issues/169)) ([7532f84](https://github.com/LeonBerner/jidoka/commit/7532f845c3bad9d1cf5724d2990ee2acec0f7251))
* **engine:** persist content-addressed factory snapshots per run ([#103](https://github.com/LeonBerner/jidoka/issues/103)) ([3a17932](https://github.com/LeonBerner/jidoka/commit/3a17932fb0e1f1aa18452ceaf5c3d14559a9ef32))
* **engine:** run each job as a durable DBOS workflow ([#164](https://github.com/LeonBerner/jidoka/issues/164)) ([145e2aa](https://github.com/LeonBerner/jidoka/commit/145e2aa46dffef2e929a492d34a6f6b88244130e))
* **engine:** run the merge gate as a run of its own ([#192](https://github.com/LeonBerner/jidoka/issues/192)) ([6e4cb2c](https://github.com/LeonBerner/jidoka/commit/6e4cb2c9fe45e26259363cc1fc04341c87881167))
* **engine:** send triggers, issue messages and the webhook through a transactional outbox ([#152](https://github.com/LeonBerner/jidoka/issues/152)) ([c530a2e](https://github.com/LeonBerner/jidoka/commit/c530a2ecc7bb42fc1f01fd4207f84334e0997e16))
* **engine:** wake a linked job's workflow on every trigger delivery ([#167](https://github.com/LeonBerner/jidoka/issues/167)) ([6b3af7e](https://github.com/LeonBerner/jidoka/commit/6b3af7e47b55db91d1aa20504545cf20e8b4e4e4))
* **eval:** replay past jobs with a candidate factory and compare them ([#159](https://github.com/LeonBerner/jidoka/issues/159)) ([127eac2](https://github.com/LeonBerner/jidoka/commit/127eac2651c6fecf82d6c7c15603d2a40c5bf08a))
* **factory:** let a project overlay the factory's prompts and skills ([#294](https://github.com/LeonBerner/jidoka/issues/294)) ([5cd2422](https://github.com/LeonBerner/jidoka/commit/5cd24223807f684c840cde7b3ca124b2948ad40b))
* **factory:** ship skills/ in the binary and index them for every agent ([#231](https://github.com/LeonBerner/jidoka/issues/231)) ([5b7a151](https://github.com/LeonBerner/jidoka/commit/5b7a151a9b01bedbf6622ce898d24deb5d1bc1a0))
* **forge:** add a Forgejo code-host adapter ([#43](https://github.com/LeonBerner/jidoka/issues/43)) ([976c196](https://github.com/LeonBerner/jidoka/commit/976c1960a9356026cc19a503e16747d751741944))
* **forge:** read a pull request's review comments and commits ([#291](https://github.com/LeonBerner/jidoka/issues/291)) ([0489b53](https://github.com/LeonBerner/jidoka/commit/0489b53b06c7ad5285959bda5c068b2cfef16946))
* **harness:** run Claude Code through ACP when its adapter is installed ([#171](https://github.com/LeonBerner/jidoka/issues/171)) ([0b0e493](https://github.com/LeonBerner/jidoka/commit/0b0e493453fad0091903aa90c7fd0e1508b8cc8f))
* **identity:** give each token an owner and revoke a user's tokens when they are disabled ([#201](https://github.com/LeonBerner/jidoka/issues/201)) ([fe3cf3b](https://github.com/LeonBerner/jidoka/commit/fe3cf3b7b722ebed02d12be6114dccb0ad4e9977))
* **insights:** replace the Dashboard with Insights ([#303](https://github.com/LeonBerner/jidoka/issues/303)) ([22aefff](https://github.com/LeonBerner/jidoka/commit/22aefff4fa8dbf5c7fcacfb738ebabfc0d15feeb))
* **insights:** show the context tokens of each run ([#296](https://github.com/LeonBerner/jidoka/issues/296)) ([2ba6e7d](https://github.com/LeonBerner/jidoka/commit/2ba6e7d3a38fbdc060c75967a220fbd8f286b639))
* **job:** lay out the job page as runs, steps and the picked step ([#301](https://github.com/LeonBerner/jidoka/issues/301)) ([a044bd7](https://github.com/LeonBerner/jidoka/commit/a044bd72c79e42eb9aeea72e469eb243067882b6))
* **jobs:** append a versioned event to a gapless per-job log on every change ([#146](https://github.com/LeonBerner/jidoka/issues/146)) ([b39e21b](https://github.com/LeonBerner/jidoka/commit/b39e21bf8013e423cac6928925ac1a7666605ed8))
* **jobs:** export a job's event log as JSON lines and import it with ImportEvents ([#160](https://github.com/LeonBerner/jidoka/issues/160)) ([c29182c](https://github.com/LeonBerner/jidoka/commit/c29182cd6d7a4dda0f49b016af2dcbe58097f08a))
* **jobs:** rebuild the job tables from the event log ([#150](https://github.com/LeonBerner/jidoka/issues/150)) ([331f498](https://github.com/LeonBerner/jidoka/commit/331f498cd3813bbdcfb951cb2025ce2793304756))
* **jobs:** retry a lost runner, a failed run and failed checks by RetryPolicy ([#165](https://github.com/LeonBerner/jidoka/issues/165)) ([3da1c98](https://github.com/LeonBerner/jidoka/commit/3da1c9866d9b0464d75f41e1b11fdcedf729d605))
* **jobs:** stream live job updates over Connect and stop polling the job and board pages ([#149](https://github.com/LeonBerner/jidoka/issues/149)) ([cc71f94](https://github.com/LeonBerner/jidoka/commit/cc71f949880eb3fa787f2eaef6593ee65eaeb235))
* **lessons:** collect corrections and keep candidate lessons ([#295](https://github.com/LeonBerner/jidoka/issues/295)) ([988604b](https://github.com/LeonBerner/jidoka/commit/988604bbc9bc13698b05d67e4e86d7360174a177))
* **lessons:** propose factory rules in a weekly pass ([#298](https://github.com/LeonBerner/jidoka/issues/298)) ([bf76ef4](https://github.com/LeonBerner/jidoka/commit/bf76ef4eb46b72a06bff1fd035bbc5cec7d983cc))
* **retention:** compact old step output and empty old event snapshots in ApplyRetention ([#161](https://github.com/LeonBerner/jidoka/issues/161)) ([c759f43](https://github.com/LeonBerner/jidoka/commit/c759f43d0f81e312d236c00ff456f1192dbbbec5))
* **runner:** add the runner conformance suite and the Go runner SDK ([#173](https://github.com/LeonBerner/jidoka/issues/173)) ([72d11c9](https://github.com/LeonBerner/jidoka/commit/72d11c9ec02cd63945ac2f698b10659087f9f872))
* **runner:** allow login mode with the Seatbelt sandbox through a seeded private home ([#151](https://github.com/LeonBerner/jidoka/issues/151)) ([a357d60](https://github.com/LeonBerner/jidoka/commit/a357d601818bcfdfa98731a338bc0f7dee4a2a1d))
* **runner:** match pipelines to runners by isolation level ([#182](https://github.com/LeonBerner/jidoka/issues/182)) ([2d64f34](https://github.com/LeonBerner/jidoka/commit/2d64f346212d1c2e058e9d83d3ecda325bb8429e))
* **runner:** replace the runner routes with one Connect stream per runner ([#170](https://github.com/LeonBerner/jidoka/issues/170)) ([eaa3eb6](https://github.com/LeonBerner/jidoka/commit/eaa3eb66ebf92500469b056099a7ec4510bbb5d7))
* **runner:** sandbox local steps with macOS Seatbelt ([#48](https://github.com/LeonBerner/jidoka/issues/48)) ([237c58f](https://github.com/LeonBerner/jidoka/commit/237c58f0b8ca905d88326bf8ff865a6f23ab0521))
* **runner:** share one jittered reconnect wait across a runner's slots ([#237](https://github.com/LeonBerner/jidoka/issues/237)) ([ab71784](https://github.com/LeonBerner/jidoka/commit/ab71784995d3b3edaaf782dadd4767ad34d3198b))
* **runner:** show sandbox denials and local (seatbelt) runners ([#54](https://github.com/LeonBerner/jidoka/issues/54)) ([31cefbd](https://github.com/LeonBerner/jidoka/commit/31cefbd74754c91513de9e47b5d24244d0aeacc0))
* **runners:** show each runner as a card with its slots and labels on one line ([#302](https://github.com/LeonBerner/jidoka/issues/302)) ([b1692a4](https://github.com/LeonBerner/jidoka/commit/b1692a4264284510e5b0727ccbadef6fbe8a61fc))
* **sandbox:** sandbox local steps on Linux with bubblewrap ([#185](https://github.com/LeonBerner/jidoka/issues/185)) ([27af442](https://github.com/LeonBerner/jidoka/commit/27af442e0742903b99cea2c2c6f276a423fd3520))
* **settings:** cut Settings to five pages and show setup problems on Home ([#306](https://github.com/LeonBerner/jidoka/issues/306)) ([ab3aa76](https://github.com/LeonBerner/jidoka/commit/ab3aa767c276d366f0630790fc38d071eda271b0))
* **ship:** add jidoka verify and hold merges that break formal checks ([#240](https://github.com/LeonBerner/jidoka/issues/240)) ([51a48db](https://github.com/LeonBerner/jidoka/commit/51a48db16c39355272b9ec7f370ff6c144443f36))
* **ship:** keep a job's screenshots on a hidden ref that outlives the job ([#308](https://github.com/LeonBerner/jidoka/issues/308)) ([6e14c5c](https://github.com/LeonBerner/jidoka/commit/6e14c5cbb000ced8a8b2528af6a4cf7f2324d3b7))
* **ship:** show a run's screenshots in its pull request ([#269](https://github.com/LeonBerner/jidoka/issues/269)) ([5fa7cb1](https://github.com/LeonBerner/jidoka/commit/5fa7cb198b3b0af7bb5f09f9eceac1919a0290e5))
* **skills:** a core router skill people can install as a plugin ([#226](https://github.com/LeonBerner/jidoka/issues/226)) ([f8217f2](https://github.com/LeonBerner/jidoka/commit/f8217f24be2ab78537ae0ce3ef7ee6bbe2619b83))
* **skills:** add a Frontend playbook that looks at the changed screens ([#268](https://github.com/LeonBerner/jidoka/issues/268)) ([286e484](https://github.com/LeonBerner/jidoka/commit/286e484b98f9563b6579e7c1d478787b529c7399))
* **skills:** add the attack-the-premise principle ([#227](https://github.com/LeonBerner/jidoka/issues/227)) ([a259094](https://github.com/LeonBerner/jidoka/commit/a259094e6c9c689ba408066edca720dafc46257d))
* **skills:** route each implement run to a playbook and show it in the PR ([#239](https://github.com/LeonBerner/jidoka/issues/239)) ([af3fad8](https://github.com/LeonBerner/jidoka/commit/af3fad8582740c5f1213a5fa01d4f3f1a4bfbc3c))
* take work from Forgejo issues ([#45](https://github.com/LeonBerner/jidoka/issues/45)) ([e395b61](https://github.com/LeonBerner/jidoka/commit/e395b61b6caf464ef32142ed42c62bd66bb407e0))
* **traces:** export each job as one OpenTelemetry trace ([#155](https://github.com/LeonBerner/jidoka/issues/155)) ([140ae3d](https://github.com/LeonBerner/jidoka/commit/140ae3db17f2f6733e7e169d9e052337c6f58ccf))
* **tracker:** send tracker reports through the outbox and show failed deliveries on the job page ([#153](https://github.com/LeonBerner/jidoka/issues/153)) ([c0251a3](https://github.com/LeonBerner/jidoka/commit/c0251a33f6570de454639ee9174601e69361eeae))
* **updater:** verify the release signature and refuse downgrades ([#189](https://github.com/LeonBerner/jidoka/issues/189)) ([c712ad7](https://github.com/LeonBerner/jidoka/commit/c712ad756e23d53c6e49407555727d7bf5ecb301))
* **web:** add design tokens, light theme and UI primitives ([#49](https://github.com/LeonBerner/jidoka/issues/49)) ([d8c56f9](https://github.com/LeonBerner/jidoka/commit/d8c56f9fd4647afb5a0aab85af404cc1d9b64e80))
* **web:** add waiting-on-me inbox, command palette and new app shell ([#52](https://github.com/LeonBerner/jidoka/issues/52)) ([f86e356](https://github.com/LeonBerner/jidoka/commit/f86e3567a77d945c0d0ee779579e8dac6c2e9580))
* **web:** build Home around what needs you and what is on the line ([#300](https://github.com/LeonBerner/jidoka/issues/300)) ([3fdf7cc](https://github.com/LeonBerner/jidoka/commit/3fdf7cc1347d7ea80246b25e59893fa9eb92c680))
* **web:** draw empty states with Hairline figures ([#305](https://github.com/LeonBerner/jidoka/issues/305)) ([0d1aaa8](https://github.com/LeonBerner/jidoka/commit/0d1aaa895433a2c5cfcd7b2bbd28d41cc6b53e5d))
* **web:** draw hairline figures in empty states and sign-in ([#51](https://github.com/LeonBerner/jidoka/issues/51)) ([4451f27](https://github.com/LeonBerner/jidoka/commit/4451f27b85a6788b527d06690322ddbb72f8e92e))
* **web:** load server state through Connect-Query ([#136](https://github.com/LeonBerner/jidoka/issues/136)) ([e9b3c75](https://github.com/LeonBerner/jidoka/commit/e9b3c751bd14f4632cc765ddac178e77c8af3dfd))
* **web:** move pipelines, agents and automations into a Factory section ([#304](https://github.com/LeonBerner/jidoka/issues/304)) ([22cb5f4](https://github.com/LeonBerner/jidoka/commit/22cb5f4d715703f59398f018f9026117dfbea64f))
* **web:** move the design system to the Ledger direction, in light and dark ([#292](https://github.com/LeonBerner/jidoka/issues/292)) ([1d47aa1](https://github.com/LeonBerner/jidoka/commit/1d47aa198637b4db8bb28eceb8a8ee4fe465dd9a))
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
* **web:** replace the shell and navigation with the redesign's sections ([#297](https://github.com/LeonBerner/jidoka/issues/297)) ([e9e2672](https://github.com/LeonBerner/jidoka/commit/e9e2672b92eed4a9a3cf9ed2a2f0d8b009e1dc51))
* **web:** show Jobs as a list beside a preview ([#299](https://github.com/LeonBerner/jidoka/issues/299)) ([f3e83d7](https://github.com/LeonBerner/jidoka/commit/f3e83d71bffa707fcc4618b3ec318186efaa0462))


### Fixes

* **config:** turn auto-merge off unless config.yaml turns it on ([#222](https://github.com/LeonBerner/jidoka/issues/222)) ([0c723e5](https://github.com/LeonBerner/jidoka/commit/0c723e55e4092b69c0769b913ad1b9de17cf7529))
* **conformance:** count a long-poll ready once as its run is held ([#219](https://github.com/LeonBerner/jidoka/issues/219)) ([f60c3aa](https://github.com/LeonBerner/jidoka/commit/f60c3aabec5f5941dcdc39cb50ed9e2aef95d143))
* **controlplane:** clear a stream message's write deadline once send writes it ([#190](https://github.com/LeonBerner/jidoka/issues/190)) ([f60199b](https://github.com/LeonBerner/jidoka/commit/f60199b8834aaa035b775fc9397bca33bc9cddc6))
* **controlplane:** end a watch once its caller may no longer watch ([#229](https://github.com/LeonBerner/jidoka/issues/229)) ([29f4f07](https://github.com/LeonBerner/jidoka/commit/29f4f07ab13cb9f244e0f22c3a8dda713356e98e))
* **controlplane:** end token sessions when token sign-in is turned off ([#196](https://github.com/LeonBerner/jidoka/issues/196)) ([a44d523](https://github.com/LeonBerner/jidoka/commit/a44d5236e5b3134fdaf97abe87787085749c8177))
* **controlplane:** harden automations, evals, runner streams and step triggers ([#262](https://github.com/LeonBerner/jidoka/issues/262)) ([74e3d63](https://github.com/LeonBerner/jidoka/commit/74e3d63479e3c7715847a1d5bc2e08e10c5303dc))
* **controlplane:** small API and identity hardening ([#209](https://github.com/LeonBerner/jidoka/issues/209)) ([314fce8](https://github.com/LeonBerner/jidoka/commit/314fce88c8370104daca184fef9cf0152add3678))
* **controlplane:** support an internet-facing control plane over HTTPS only ([#223](https://github.com/LeonBerner/jidoka/issues/223)) ([eb60c10](https://github.com/LeonBerner/jidoka/commit/eb60c10aa5d1c9e816e3477ecd1abdde08aaa117))
* **database:** keep SQLite's -wal and -shm files private ([#187](https://github.com/LeonBerner/jidoka/issues/187)) ([619d979](https://github.com/LeonBerner/jidoka/commit/619d979d8efc6423560c2e4140aff22de05380da))
* **database:** require verified TLS for a remote PostgreSQL host ([#188](https://github.com/LeonBerner/jidoka/issues/188)) ([2191ac6](https://github.com/LeonBerner/jidoka/commit/2191ac69319434f1f612802a3a2503647353339d))
* **deploy:** sandbox the VM runner's steps and install its agents as root ([#220](https://github.com/LeonBerner/jidoka/issues/220)) ([def3921](https://github.com/LeonBerner/jidoka/commit/def39210538264ae2e0dc86aa480dd80ef67b933))
* **engine:** add a job's runs_on to its pipeline's ([#217](https://github.com/LeonBerner/jidoka/issues/217)) ([be59c9a](https://github.com/LeonBerner/jidoka/commit/be59c9a6508aa74fc7bd3e34249bbae758670a64))
* **engine:** escape &, &lt; and &gt; in webhook text ([#186](https://github.com/LeonBerner/jidoka/issues/186)) ([0d94e95](https://github.com/LeonBerner/jidoka/commit/0d94e95034db679591cec1d3f11ddef399d40dea))
* **engine:** send an outbox row only while its claim holds ([#249](https://github.com/LeonBerner/jidoka/issues/249)) ([e10d1e5](https://github.com/LeonBerner/jidoka/commit/e10d1e5a725c6c5e943604ffdb9e366306f096d0))
* **engine:** watch the head the merge gate run judged, not the one it reported ([#242](https://github.com/LeonBerner/jidoka/issues/242)) ([83b1fef](https://github.com/LeonBerner/jidoka/commit/83b1fef2c4d162facf1f4d872f61f576988471ee))
* **fleet:** let a runner claim no more than its first hello ([#224](https://github.com/LeonBerner/jidoka/issues/224)) ([9d61ed4](https://github.com/LeonBerner/jidoka/commit/9d61ed45ba8d40a080a4a559549098a735797ec2))
* **forgejo:** ignore a label put on before it took its current name ([#221](https://github.com/LeonBerner/jidoka/issues/221)) ([4121967](https://github.com/LeonBerner/jidoka/commit/4121967b007458930ce8615f5d7c8f10085eda21))
* harden merging, the runner sandbox and the VM deploy ([#60](https://github.com/LeonBerner/jidoka/issues/60)) ([85102cb](https://github.com/LeonBerner/jidoka/commit/85102cb76200282d65f6b9dc5a88fde593ac9112))
* **harness:** load only the runner's own Claude Code settings ([#216](https://github.com/LeonBerner/jidoka/issues/216)) ([509ba10](https://github.com/LeonBerner/jidoka/commit/509ba108edef3632727c0ae6f744535e49454411))
* **identity:** identify people by forge user ID ([#210](https://github.com/LeonBerner/jidoka/issues/210)) ([91e4840](https://github.com/LeonBerner/jidoka/commit/91e4840635d65e3a7fa2576b76bc0a605d66abfa))
* **identity:** revoke the tokens a demoted user's new role cannot hold ([#218](https://github.com/LeonBerner/jidoka/issues/218)) ([8960382](https://github.com/LeonBerner/jidoka/commit/8960382f96fbc05d6af0a9958e4f11782d921cd7))
* **jobs:** claim the first free queued run instead of waiting on one job lock ([#184](https://github.com/LeonBerner/jidoka/issues/184)) ([fe2de29](https://github.com/LeonBerner/jidoka/commit/fe2de2907469acd133a598d789a75b04efee4b25))
* **otlp:** keep the collector's address out of a delivery error ([#228](https://github.com/LeonBerner/jidoka/issues/228)) ([0c29195](https://github.com/LeonBerner/jidoka/commit/0c291951e74143537fb80f98d4f40253f29e6d30))
* **runner:** mask secrets in run output, reports and tracker posts ([#225](https://github.com/LeonBerner/jidoka/issues/225)) ([7ae7a1f](https://github.com/LeonBerner/jidoka/commit/7ae7a1f15e9b888a2c7994e436f78bfeeb5fa500))
* **runner:** run host-side git without workspace-configured programs ([#46](https://github.com/LeonBerner/jidoka/issues/46)) ([c9ad9ac](https://github.com/LeonBerner/jidoka/commit/c9ad9ac37c17c50b8f74e74223ec10f5d3c49fda))
* **runner:** search only the last maxHeld bytes for a secret's start ([#272](https://github.com/LeonBerner/jidoka/issues/272)) ([22e66b5](https://github.com/LeonBerner/jidoka/commit/22e66b5824d33242092901c7e1d1f58b2cfcaa99))
* **runner:** take the merge hand-off only from the merge step ([#65](https://github.com/LeonBerner/jidoka/issues/65)) ([56d7202](https://github.com/LeonBerner/jidoka/commit/56d720284892208a23c4167b6d0a1d8a22f7e47a))
* **ship:** adopt a branch update only when the pull request's diff is unchanged ([#267](https://github.com/LeonBerner/jidoka/issues/267)) ([7923c4a](https://github.com/LeonBerner/jidoka/commit/7923c4a5c4f66b02d6aa5bd60609313e9ccbb23a))
* **ship:** check a branch update's parents and read whole Forgejo lists ([#264](https://github.com/LeonBerner/jidoka/issues/264)) ([455a6d0](https://github.com/LeonBerner/jidoka/commit/455a6d09d895b16509805cde4cb3230227a8af67))
* **sources:** read who gave a Linear issue only from a certain history ([#197](https://github.com/LeonBerner/jidoka/issues/197)) ([355258d](https://github.com/LeonBerner/jidoka/commit/355258def5b97ad4393d49cfa63decafcd242a46))
* **sources:** take a pipeline label only from someone who may start jobs ([#215](https://github.com/LeonBerner/jidoka/issues/215)) ([9541596](https://github.com/LeonBerner/jidoka/commit/95415965909168aac7bcac6fd6646b2fa08dfe1d))
* **traces:** send the subtree of a run cancelled while it runs ([#168](https://github.com/LeonBerner/jidoka/issues/168)) ([fdac40a](https://github.com/LeonBerner/jidoka/commit/fdac40a6efe50351523423464e6bd56f30cfb42e))
* **web:** open a gate's job from the command palette instead of approving it ([#193](https://github.com/LeonBerner/jidoka/issues/193)) ([738991c](https://github.com/LeonBerner/jidoka/commit/738991cd70d0f101b54bc2808c0d954b6e58fb23))


### Refactoring

* **mcp:** generate the MCP tools from the API contract and run them as Connect procedures ([#143](https://github.com/LeonBerner/jidoka/issues/143)) ([459f764](https://github.com/LeonBerner/jidoka/commit/459f764d26ac372e11dd22401b5ba648c3e5c7ff))
* rename ticket to job and preset to pipeline everywhere, and start job IDs with j_ ([#138](https://github.com/LeonBerner/jidoka/issues/138)) ([6ed5545](https://github.com/LeonBerner/jidoka/commit/6ed5545c57a7509438d2b2d5db4ff6479f9293b4))

## [0.2.0](https://github.com/LeonBerner/jidoka/compare/v0.1.0...v0.2.0) (2026-12-03)


### Features

* put code-host operations behind a Forge seam ([#13](https://github.com/LeonBerner/jidoka/issues/13)) ([ca648f3](https://github.com/LeonBerner/jidoka/commit/ca648f31a9b27b54d6286dafbacb9485b4053edb))


### Fixes

* **runner:** say when a failed run saves no checkpoint ([#42](https://github.com/LeonBerner/jidoka/issues/42)) ([5d5652c](https://github.com/LeonBerner/jidoka/commit/5d5652cb40fbdbef5ac7a5cefb90a66fbba7c84e))

## [0.1.0](https://github.com/LeonBerner/jidoka/releases/tag/v0.1.0) (2026-12-03)

First public release.
