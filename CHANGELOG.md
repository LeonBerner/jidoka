# Changelog

Every release of Jidoka, newest first. Release-please writes each section from the Conventional Commit titles of the pull requests merged since the last release.

## [0.10.0](https://github.com/LeonBerner/tsune/compare/v0.9.0...v0.10.0) (2026-12-26)


### ⚠ BREAKING CHANGES

* **api:** remove the MCP server ([#933](https://github.com/LeonBerner/tsune/issues/933))
* **api:** give the options of an agent one message ([#895](https://github.com/LeonBerner/tsune/issues/895))
* **database:** keep the options of an agent in one column ([#893](https://github.com/LeonBerner/tsune/issues/893))

### Features

* **examples:** add a pipeline that learns from review comments ([#772](https://github.com/LeonBerner/tsune/issues/772)) ([701007a](https://github.com/LeonBerner/tsune/commit/701007a8be2ac5b22f6836d3e3e89757b2355252))
* **site:** replace the site with a placeholder for Tsune ([#932](https://github.com/LeonBerner/tsune/issues/932)) ([8e0cc4e](https://github.com/LeonBerner/tsune/commit/8e0cc4eeb04e7faa60c18c39564d394cdc6ec7d0))


### Fixes

* **config:** name no Go type in the message about a wrong file ([#920](https://github.com/LeonBerner/tsune/issues/920)) ([b7c5b0d](https://github.com/LeonBerner/tsune/commit/b7c5b0df3fb62d35d1d79fbf9dcd707b30ce8dcc))
* **controlplane:** report changed tracker credentials on a reload ([#756](https://github.com/LeonBerner/tsune/issues/756)) ([f264032](https://github.com/LeonBerner/tsune/commit/f264032640917d0be2229c915b6da347b52fe75a))
* **engine:** find the step after a gate in the engine ([#907](https://github.com/LeonBerner/tsune/issues/907)) ([3d6e55d](https://github.com/LeonBerner/tsune/commit/3d6e55d376e406d4ee6232e9ec297559b39f4605))
* **engine:** hide a later job that the caller may not read ([#865](https://github.com/LeonBerner/tsune/issues/865)) ([3671184](https://github.com/LeonBerner/tsune/commit/3671184a5235abe960bca2be560fa2856b579027))
* **engine:** leave the repository out of the merge order messages ([#873](https://github.com/LeonBerner/tsune/issues/873)) ([3b3ed48](https://github.com/LeonBerner/tsune/commit/3b3ed483ad0935f91c0c69e5c37f249f20dbb92b))
* **engine:** name no hidden repository when a linked job cannot start ([#872](https://github.com/LeonBerner/tsune/issues/872)) ([6d05904](https://github.com/LeonBerner/tsune/commit/6d0590474f1fafcf50aabe871a690635f20bde4f))
* **engine:** start a job again when its wake came as its workflow ended ([#794](https://github.com/LeonBerner/tsune/issues/794)) ([9ee667c](https://github.com/LeonBerner/tsune/commit/9ee667c8752d0037bd16945f42e8b63679d810c4))
* **engine:** start no second workflow for a job that just ended ([#833](https://github.com/LeonBerner/tsune/issues/833)) ([bcbc7a0](https://github.com/LeonBerner/tsune/commit/bcbc7a0c2bfb7eb7737e0b637a02895a4a43d3d7))
* **insights:** count only an exact low-risk approval as one ([#757](https://github.com/LeonBerner/tsune/issues/757)) ([61273c8](https://github.com/LeonBerner/tsune/commit/61273c850433802e74835fc5c1a8de5b105d3827))
* **jobs:** lock the jobs before retention deletes their data ([#905](https://github.com/LeonBerner/tsune/issues/905)) ([9785ec0](https://github.com/LeonBerner/tsune/commit/9785ec072f16bbc3b3309ca11888b58ba2987088))
* **mask:** keep every secret pattern in one place ([#870](https://github.com/LeonBerner/tsune/issues/870)) ([1d87927](https://github.com/LeonBerner/tsune/commit/1d87927847854b71fca95f9eccb6469c7d1151c5))
* **runner:** refuse settings that no file could give ([#925](https://github.com/LeonBerner/tsune/issues/925)) ([ea221cf](https://github.com/LeonBerner/tsune/commit/ea221cf01b7e2b5614950d2dc551a567ffe0203a))
* **runner:** try the owner scan again when ps hangs ([#929](https://github.com/LeonBerner/tsune/issues/929)) ([c46b751](https://github.com/LeonBerner/tsune/commit/c46b75108fe17b87c71ffd1c4854510928e229aa))
* **site:** serve the public site at tsune.dev ([#914](https://github.com/LeonBerner/tsune/issues/914)) ([3750d9f](https://github.com/LeonBerner/tsune/commit/3750d9f9876ebd7ae2b2ece6bfb39b5624731eea))
* **web:** keep the effort of a run on another harness ([#891](https://github.com/LeonBerner/tsune/issues/891)) ([b405747](https://github.com/LeonBerner/tsune/commit/b405747c1cfb1d34a747c3d38c4e01ecf311a1b3))
* **web:** stop the early load of pages when the app closes ([#902](https://github.com/LeonBerner/tsune/issues/902)) ([a476aa9](https://github.com/LeonBerner/tsune/commit/a476aa95f65e368e1c26e50682bf9326c871bb0c))


### Performance

* **web:** load each page of the web app from its own file ([#880](https://github.com/LeonBerner/tsune/issues/880)) ([b3e6d0b](https://github.com/LeonBerner/tsune/commit/b3e6d0bf0a08c6d3988f90d0c141cf5fd435d32c))


### Refactoring

* **api:** give the options of an agent one message ([#895](https://github.com/LeonBerner/tsune/issues/895)) ([81972f0](https://github.com/LeonBerner/tsune/commit/81972f09353a627e25396afccb48c00f5c967d15))
* **api:** remove the MCP server ([#933](https://github.com/LeonBerner/tsune/issues/933)) ([8a0e14e](https://github.com/LeonBerner/tsune/commit/8a0e14e2889ebabe3d77f353860d38f608763397))
* **database:** keep the options of an agent in one column ([#893](https://github.com/LeonBerner/tsune/issues/893)) ([ebe36f2](https://github.com/LeonBerner/tsune/commit/ebe36f2c2bab2d9244dbfe6764ce42e8bf1a17a5))

## [0.9.0](https://github.com/LeonBerner/jidoka/compare/v0.8.1...v0.9.0) (2026-12-23)


### Features

* **cli:** find the job behind a line with jidoka blame ([#631](https://github.com/LeonBerner/jidoka/issues/631)) ([175d0fb](https://github.com/LeonBerner/jidoka/commit/175d0fbbc9d7616cc9d8dd9133e576fea565af8e))
* **config:** read the GitHub App key from a command ([#656](https://github.com/LeonBerner/jidoka/issues/656)) ([2876fad](https://github.com/LeonBerner/jidoka/commit/2876fad5d7c6bf4d1d755543e9842fee983b5126))
* **controlplane:** link to the guides on the public site ([#662](https://github.com/LeonBerner/jidoka/issues/662)) ([0928e16](https://github.com/LeonBerner/jidoka/commit/0928e16d3532c1a83136069e068ac9ec94516c7e))
* **factory:** ship a pipeline that scores a merged change ([#618](https://github.com/LeonBerner/jidoka/issues/618)) ([01fdf11](https://github.com/LeonBerner/jidoka/commit/01fdf1131df4024e925b844dc8c36df8a3a3f3b3))
* **factory:** start an on_merge pipeline for only a share of merges ([#613](https://github.com/LeonBerner/jidoka/issues/613)) ([2518e05](https://github.com/LeonBerner/jidoka/commit/2518e058854e31332905eeeb67c8c2ac580c05fc))
* **forge:** let agents outside Jidoka read as their owner ([#661](https://github.com/LeonBerner/jidoka/issues/661)) ([d3123bf](https://github.com/LeonBerner/jidoka/commit/d3123bfd6c171455209c0f0bd0532fe1d9a57472))
* **insights:** keep the scores that scorer jobs give merged changes ([#617](https://github.com/LeonBerner/jidoka/issues/617)) ([6e4a55c](https://github.com/LeonBerner/jidoka/commit/6e4a55cae2b2261200f10d54c1ba6de56445e3b6))
* **jobs:** fork a job to try its work another way ([#641](https://github.com/LeonBerner/jidoka/issues/641)) ([b306145](https://github.com/LeonBerner/jidoka/commit/b306145b512b0e2d0d0e080dcd2c2f8c20e7b04a))
* **jobs:** send a job back from a gate with comments on its change ([#639](https://github.com/LeonBerner/jidoka/issues/639)) ([334a1f4](https://github.com/LeonBerner/jidoka/commit/334a1f4c7d431912a62f51eed8a225847dea266e))
* **ship:** rebase once and push again when the job's branch moved ([#603](https://github.com/LeonBerner/jidoka/issues/603)) ([1b75bb1](https://github.com/LeonBerner/jidoka/commit/1b75bb1aef0dbe6028f45ddeddc31a7e534e2f3c))
* **sources:** set a job's base branch from a base:&lt;branch&gt; label ([#582](https://github.com/LeonBerner/jidoka/issues/582)) ([3b0e6fb](https://github.com/LeonBerner/jidoka/commit/3b0e6fbf2d6c828e38b2ea88157e4d365e5872ff))


### Fixes

* **cli:** clone and stage screenshots in the object format of the source ([#581](https://github.com/LeonBerner/jidoka/issues/581)) ([6727a60](https://github.com/LeonBerner/jidoka/commit/6727a6015ea603c6fe3184dad5b2ad3aa8661c0e))
* close seven small bugs in Forgejo, the engine, the control plane and the web app ([#604](https://github.com/LeonBerner/jidoka/issues/604)) ([59fcf2c](https://github.com/LeonBerner/jidoka/commit/59fcf2ce688b62acc0c8b881322ebd2620d3fc87))
* **factory:** refuse a timeout under one second ([#612](https://github.com/LeonBerner/jidoka/issues/612)) ([f9e25f3](https://github.com/LeonBerner/jidoka/commit/f9e25f36f45875e5c716c8fa0a5e0a6acf71c74a))
* **forge:** count a required check with no run as unmet ([#590](https://github.com/LeonBerner/jidoka/issues/590)) ([09c2a76](https://github.com/LeonBerner/jidoka/commit/09c2a76ac46f56efa2871b2f494ab0722b3acba0))
* **forge:** find a job's pull request by its head and its base ([#600](https://github.com/LeonBerner/jidoka/issues/600)) ([61cf244](https://github.com/LeonBerner/jidoka/commit/61cf244c2618943f56fc163444b54d03f483be8a))
* **forge:** never skip a comment when a pull request's list moves ([#605](https://github.com/LeonBerner/jidoka/issues/605)) ([6f89582](https://github.com/LeonBerner/jidoka/commit/6f89582d885f0c219fe1242c4f72f7766ffb7f0d))
* **forge:** read a list again when it moves between two pages ([#602](https://github.com/LeonBerner/jidoka/issues/602)) ([a798580](https://github.com/LeonBerner/jidoka/commit/a7985800d6162b57d74d4f9ade05f3e18fb808ac))
* **forge:** read the pull request back when the answer to a merge is lost ([#591](https://github.com/LeonBerner/jidoka/issues/591)) ([10c826e](https://github.com/LeonBerner/jidoka/commit/10c826e8e19f126ce3a2967c4a2b3495bf2d0829))
* **harness:** price the output of the latest codex turn against the budget ([#611](https://github.com/LeonBerner/jidoka/issues/611)) ([0f3fe05](https://github.com/LeonBerner/jidoka/commit/0f3fe053b205de70386a2a8d71e693c57939dfa8))
* **insights:** leave unknown costs and commits out of the ledger's averages ([#610](https://github.com/LeonBerner/jidoka/issues/610)) ([4001d15](https://github.com/LeonBerner/jidoka/commit/4001d15db9cd3ee1f25f3546072f62823507d67f))
* **jobs:** keep a person's merge on the job before it goes to the forge ([#593](https://github.com/LeonBerner/jidoka/issues/593)) ([5709e44](https://github.com/LeonBerner/jidoka/commit/5709e4475962a922f8ea0496b46fd5388ad4844d))
* **runner:** keep secrets out of checkpoints ([#658](https://github.com/LeonBerner/jidoka/issues/658)) ([8f75069](https://github.com/LeonBerner/jidoka/commit/8f750693865afc29f92d2dd170d3c44c3ed40e3e))
* **runner:** lower the priority of a step on macOS from inside the step ([#594](https://github.com/LeonBerner/jidoka/issues/594)) ([6a0fbb5](https://github.com/LeonBerner/jidoka/commit/6a0fbb5345790387ec0957aab3d284c72e348e04))
* **runner:** mask GitHub's stateless App tokens ([#645](https://github.com/LeonBerner/jidoka/issues/645)) ([849c368](https://github.com/LeonBerner/jidoka/commit/849c368e0bb71c0dbf73a885e8850b2f00012b5e))
* **runner:** read the process table without ps, so a stop cannot kill the scan ([#588](https://github.com/LeonBerner/jidoka/issues/588)) ([3fdf3f3](https://github.com/LeonBerner/jidoka/commit/3fdf3f3f041ba0b2eb071f19909f29540b7f09b5))
* **runner:** start the owner scan again until signals stop killing it ([#663](https://github.com/LeonBerner/jidoka/issues/663)) ([9e3c242](https://github.com/LeonBerner/jidoka/commit/9e3c242c3a62f7219c9f33579fab40f997826210))
* **ship:** merge through a merge queue and count the queue's merge as Jidoka's ([#592](https://github.com/LeonBerner/jidoka/issues/592)) ([1b7af05](https://github.com/LeonBerner/jidoka/commit/1b7af0584757eb110c5e9cf4990e03e6b737343c))
* **ship:** stop the wait for a check that stays pending ([#607](https://github.com/LeonBerner/jidoka/issues/607)) ([9b8c65e](https://github.com/LeonBerner/jidoka/commit/9b8c65eab66a7dd55bfb786bffcd1acc875a8505))
* **tracker:** never take a part of a tracker's list for the whole list ([#599](https://github.com/LeonBerner/jidoka/issues/599)) ([8895060](https://github.com/LeonBerner/jidoka/commit/88950600bb13d0e7d84b3a345e567b9c4b75dce2))
* **web:** send the Project and Source filters to the control plane ([#609](https://github.com/LeonBerner/jidoka/issues/609)) ([286ff0b](https://github.com/LeonBerner/jidoka/commit/286ff0b683af00035acd1016e55e5249e2c8251c))

## [0.8.1](https://github.com/LeonBerner/jidoka/compare/v0.8.0...v0.8.1) (2026-12-21)


### Fixes

* **runner:** sign the result of a container run ([#579](https://github.com/LeonBerner/jidoka/issues/579)) ([6104d3d](https://github.com/LeonBerner/jidoka/commit/6104d3dd45e2c156a13e6164a5f11e390310402b))

## [0.8.0](https://github.com/LeonBerner/jidoka/compare/v0.7.0...v0.8.0) (2026-12-21)


### ⚠ BREAKING CHANGES

* **runner:** remove the E2B runner ([#553](https://github.com/LeonBerner/jidoka/issues/553))
* remove legacy formats, the upgrade alias and the unused GetUsage RPC ([#462](https://github.com/LeonBerner/jidoka/issues/462))

### Features

* **access:** hide jobs and automations people cannot read from writes too ([#522](https://github.com/LeonBerner/jidoka/issues/522)) ([e0abde2](https://github.com/LeonBerner/jidoka/commit/e0abde25d49b5d01d905c3254f5719fd02382abb))
* **access:** show people only the jobs of repositories they can read ([#517](https://github.com/LeonBerner/jidoka/issues/517)) ([3bf2d5b](https://github.com/LeonBerner/jidoka/commit/3bf2d5b5c0362c52cf53ea32fa5a4f78799c0858))
* **config:** let a project name its home repository ([#516](https://github.com/LeonBerner/jidoka/issues/516)) ([723efb8](https://github.com/LeonBerner/jidoka/commit/723efb8e78bd32502443f9777e6a5dec3fb047ed))
* **config:** let each project turn auto-merge on ([#520](https://github.com/LeonBerner/jidoka/issues/520)) ([0cfa536](https://github.com/LeonBerner/jidoka/commit/0cfa53686bb0004ab196b9358cd1436c50d3440f))
* **controlplane:** measure the API, the outbox and the services it calls ([#546](https://github.com/LeonBerner/jidoka/issues/546)) ([d517498](https://github.com/LeonBerner/jidoka/commit/d517498292e1c85906d46ffe30ee267909e48cbf))
* **controlplane:** serve metrics to a scraper, starting with the queue and the runners ([#544](https://github.com/LeonBerner/jidoka/issues/544)) ([0027d9f](https://github.com/LeonBerner/jidoka/commit/0027d9fd48dcda801932d9585a1443dfdff97083))
* **engine:** cap a project's and an automation's daily spend ([#541](https://github.com/LeonBerner/jidoka/issues/541)) ([d8ecdea](https://github.com/LeonBerner/jidoka/commit/d8ecdea4909744024dc82b8d12775b5c0936e670))
* **engine:** find out why a check failed before fixing it, and run a flaky one again ([#545](https://github.com/LeonBerner/jidoka/issues/545)) ([5ba61a0](https://github.com/LeonBerner/jidoka/commit/5ba61a0c9d1dfc4358ddb855aaaaa99d3a4b3eb1))
* **engine:** give PR Steward's fix run what the failed check printed ([#498](https://github.com/LeonBerner/jidoka/issues/498)) ([5a9e8be](https://github.com/LeonBerner/jidoka/commit/5a9e8be3056a04b9a72871e673e0d3f5b3466880))
* **engine:** hold a linked job's merge until the job that started it on_pr merged ([#578](https://github.com/LeonBerner/jidoka/issues/578)) ([5affe07](https://github.com/LeonBerner/jidoka/commit/5affe074d8f7dc79b9fe348b82772ccc4338fd9e))
* **engine:** let linked jobs read their sibling projects and each other's open branches ([#548](https://github.com/LeonBerner/jidoka/issues/548)) ([363f4c6](https://github.com/LeonBerner/jidoka/commit/363f4c62d220f0380e55dbba06e9072db994c4ed))
* **engine:** measure runs and steps, with an example dashboard and alerts ([#549](https://github.com/LeonBerner/jidoka/issues/549)) ([a93d765](https://github.com/LeonBerner/jidoka/commit/a93d76579b2308ee49dda61d81ac96a859b62639))
* **engine:** show linked jobs and their pull requests as one piece of work ([#543](https://github.com/LeonBerner/jidoka/issues/543)) ([8793be6](https://github.com/LeonBerner/jidoka/commit/8793be6947fffe800e0352d089011d1b5f9988d6))
* **engine:** start a linked job when another one's pull request opens or merges ([#538](https://github.com/LeonBerner/jidoka/issues/538)) ([166122c](https://github.com/LeonBerner/jidoka/commit/166122c2a84170bc3be34ec506272f190548e550))
* **examples:** add a recipe and a guide for work across a home repository's projects ([#547](https://github.com/LeonBerner/jidoka/issues/547)) ([9ae2f98](https://github.com/LeonBerner/jidoka/commit/9ae2f988439d28d6731b7e0cec2a1a42ad32814c))
* **examples:** let the planning agent list the choices it made ([#560](https://github.com/LeonBerner/jidoka/issues/560)) ([05d73d7](https://github.com/LeonBerner/jidoka/commit/05d73d70cd11ec3d084f66b8d3cbb3eb0a6d9d30))
* **factory:** plan a job as reviewable pieces before implementing it ([#459](https://github.com/LeonBerner/jidoka/issues/459)) ([82689c5](https://github.com/LeonBerner/jidoka/commit/82689c5e3f847b13c795e4597d3d1f8dfca14809))
* **factory:** price an agent's tokens from prices.yaml ([#534](https://github.com/LeonBerner/jidoka/issues/534)) ([2d0895c](https://github.com/LeonBerner/jidoka/commit/2d0895c982bbe1fd947b7f1e39bd25dc36da5614))
* **forge:** ask the forge what a person may do on a repository ([#481](https://github.com/LeonBerner/jidoka/issues/481)) ([e5cd561](https://github.com/LeonBerner/jidoka/commit/e5cd561891a3649a0918fb62f5e5f6a839392635))
* **forge:** say who wrote each pull request comment, and mark Jidoka's own ([#477](https://github.com/LeonBerner/jidoka/issues/477)) ([68cc399](https://github.com/LeonBerner/jidoka/commit/68cc39940f73ac3b692ed7b2d49cb621fb2bafae))
* **harness:** give agents the home repository's instructions, docs and skills ([#531](https://github.com/LeonBerner/jidoka/issues/531)) ([b89d86b](https://github.com/LeonBerner/jidoka/commit/b89d86b7d225f40d5c7e68e54b6d5a1cb06dcbb6))
* **harness:** set an agent's effort and advisor ([#523](https://github.com/LeonBerner/jidoka/issues/523)) ([0088509](https://github.com/LeonBerner/jidoka/commit/008850923110bf097d3b4c4963dc1ecdcfbc87b4))
* **harness:** show when an agent repeats a tool call with the same result ([#525](https://github.com/LeonBerner/jidoka/issues/525)) ([d40a30a](https://github.com/LeonBerner/jidoka/commit/d40a30a8d0e6ae62bf6f880dd450bcd8b0552a3a))
* **insights:** show how often people agree with the merge gate ([#521](https://github.com/LeonBerner/jidoka/issues/521)) ([0cfa536](https://github.com/LeonBerner/jidoka/commit/0cfa53686bb0004ab196b9358cd1436c50d3440f))
* **jobs:** cap a job's spend with a budget ([#536](https://github.com/LeonBerner/jidoka/issues/536)) ([b145efc](https://github.com/LeonBerner/jidoka/commit/b145efcb690fec7331c98c42c1d4dc3241d58ba3))
* **jobs:** let the forge decide who may have Jidoka write ([#489](https://github.com/LeonBerner/jidoka/issues/489)) ([6a099d2](https://github.com/LeonBerner/jidoka/commit/6a099d22689dbe6963111206a5b10b0ccc1820dd))
* **jobs:** wait out a harness's usage limit and resume at the step that hit it ([#535](https://github.com/LeonBerner/jidoka/issues/535)) ([0c2f93f](https://github.com/LeonBerner/jidoka/commit/0c2f93ff5bc7f3e23023c201d5ed7ce09916202a))
* **kuberunner:** keep the forge token out of steps on Kubernetes runners ([#539](https://github.com/LeonBerner/jidoka/issues/539)) ([c7fd4f0](https://github.com/LeonBerner/jidoka/commit/c7fd4f0ee8ace28e1276ba47191078319e5b3128))
* **runner:** clone a project's home repository beside the job, read-only ([#519](https://github.com/LeonBerner/jidoka/issues/519)) ([b4f43f9](https://github.com/LeonBerner/jidoka/commit/b4f43f92a86dafee1505189e09da0ec24b1a9853))
* **runner:** give agents a forge token that only reads ([#542](https://github.com/LeonBerner/jidoka/issues/542)) ([901137f](https://github.com/LeonBerner/jidoka/commit/901137fc20aaeed2392461e30ea4c961663dc631))
* **runner:** keep model keys and forge tokens out of steps ([#470](https://github.com/LeonBerner/jidoka/issues/470)) ([c7cb0e4](https://github.com/LeonBerner/jidoka/commit/c7cb0e4c86ab7a96a591e0878d1daaa8e4aafbc8))
* **runner:** keep model keys out of steps on Kubernetes ([#473](https://github.com/LeonBerner/jidoka/issues/473)) ([b20ba5c](https://github.com/LeonBerner/jidoka/commit/b20ba5cefebe783a54d145b0c952e6a45aeb2b72))
* **runner:** let a job in the home repository read its projects ([#529](https://github.com/LeonBerner/jidoka/issues/529)) ([2044e08](https://github.com/LeonBerner/jidoka/commit/2044e08e3665007b9f88f9fe24c2ef3330b84bd6))
* **runner:** let a trigger step start linked jobs a plan lists ([#533](https://github.com/LeonBerner/jidoka/issues/533)) ([940c8fa](https://github.com/LeonBerner/jidoka/commit/940c8fa5b5f203bd6e85abdb619f6a24b0009dfd))
* **runner:** remove the E2B runner ([#553](https://github.com/LeonBerner/jidoka/issues/553)) ([0fe45a5](https://github.com/LeonBerner/jidoka/commit/0fe45a5c78e44bacaad4eb0eb5141fc8b6c5345f))
* **runner:** start E2B runs from a snapshot of a warm workspace ([#474](https://github.com/LeonBerner/jidoka/issues/474)) ([1d3ea94](https://github.com/LeonBerner/jidoka/commit/1d3ea9453d4b2d43cb5e18cb4887d6cc1156557b))
* **runner:** start Kubernetes runs from an image of a warm workspace ([#478](https://github.com/LeonBerner/jidoka/issues/478)) ([91d11a9](https://github.com/LeonBerner/jidoka/commit/91d11a9f6c36fa4397737bdddff5f17197c20045))
* **ship:** act on review comments and /jidoka commands on a pull request ([#483](https://github.com/LeonBerner/jidoka/issues/483)) ([287aa20](https://github.com/LeonBerner/jidoka/commit/287aa206f3eea439cd3009001c6ef6b2684f26e7))
* **ship:** hold a push that touches protected paths, exceeds limits or carries secrets ([#471](https://github.com/LeonBerner/jidoka/issues/471)) ([0b292b2](https://github.com/LeonBerner/jidoka/commit/0b292b2d070a19b459dfb60d54b0fb62eff99e5f))
* **ship:** name who started a job on its pull request and commits ([#499](https://github.com/LeonBerner/jidoka/issues/499)) ([2be4d61](https://github.com/LeonBerner/jidoka/commit/2be4d61ae6bc3f49e66eb826ba4c5f74be80419f))
* **ship:** run the repository's checks before the push, with one repair round ([#497](https://github.com/LeonBerner/jidoka/issues/497)) ([94e2660](https://github.com/LeonBerner/jidoka/commit/94e2660c1dba1db2891b95e044031bbebbd671f3))
* **ship:** show each changed screen before and after ([#532](https://github.com/LeonBerner/jidoka/issues/532)) ([a96b393](https://github.com/LeonBerner/jidoka/commit/a96b393fd85859b3f3d5eaa14993f7f547cafd38))
* **ship:** tell a repeat review what earlier reviews found ([#511](https://github.com/LeonBerner/jidoka/issues/511)) ([e2f88c9](https://github.com/LeonBerner/jidoka/commit/e2f88c9f66ee53d0d35b2c40014d4363c1e53e0d))


### Fixes

* **controlplane:** read a runner's events while its stream looks for a run ([#524](https://github.com/LeonBerner/jidoka/issues/524)) ([020d56f](https://github.com/LeonBerner/jidoka/commit/020d56fafb2920f46b0be5dbdad8d7a42f87bd20))
* **eval:** keep waiting when the control plane is slow or briefly unreachable ([#456](https://github.com/LeonBerner/jidoka/issues/456)) ([77a5abf](https://github.com/LeonBerner/jidoka/commit/77a5abff967f600948ba1bb5759eddcafd469aec))
* **forge:** apply the 8 MiB limit to gh output ([#512](https://github.com/LeonBerner/jidoka/issues/512)) ([0198c8d](https://github.com/LeonBerner/jidoka/commit/0198c8d48c651ab529d124c71983d0da3088908b))
* **runner:** forward every runner's events through one spool that drops bad lines ([#464](https://github.com/LeonBerner/jidoka/issues/464)) ([36e65e6](https://github.com/LeonBerner/jidoka/commit/36e65e65b21f2a59e329d9ef80e80e6c62ea5339))
* **runner:** recover a local runner's lost runs when it starts again ([#480](https://github.com/LeonBerner/jidoka/issues/480)) ([affddef](https://github.com/LeonBerner/jidoka/commit/affddefa2cd3bdd57f4e0a2680c53ca13641c739))
* **runner:** run steps at a lower CPU priority so they cannot starve the control plane ([#455](https://github.com/LeonBerner/jidoka/issues/455)) ([67daf9b](https://github.com/LeonBerner/jidoka/commit/67daf9b81542e9d4df46a9d989bec7e18783db62))
* **runs:** store a run's unfinished output line as bytes ([#484](https://github.com/LeonBerner/jidoka/issues/484)) ([8454ae6](https://github.com/LeonBerner/jidoka/commit/8454ae6636f4e5fdff5144ef6a9bb42b773c3659))


### Performance

* **database:** keep every PostgreSQL connection the pool may open idle ([#552](https://github.com/LeonBerner/jidoka/issues/552)) ([c699ec8](https://github.com/LeonBerner/jidoka/commit/c699ec8da4290db51bb852f12052ed69551acc01))
* **e2e:** run the load test at the control plane's production intervals ([#551](https://github.com/LeonBerner/jidoka/issues/551)) ([34d916b](https://github.com/LeonBerner/jidoka/commit/34d916bd33d3174eee56f01ac57f203bbb66a5a1))
* **engine:** claim a burst of queued runs in batches, with few runners looking at once ([#557](https://github.com/LeonBerner/jidoka/issues/557)) ([8c5a79e](https://github.com/LeonBerner/jidoka/commit/8c5a79ee47f10b9e166a9efcc4dbcdbf49bd0365))
* **factory:** stop queues of one factory waiting on its snapshot row ([#550](https://github.com/LeonBerner/jidoka/issues/550)) ([b97ea06](https://github.com/LeonBerner/jidoka/commit/b97ea06b16fb6a0d4763bedd5f066609f296d172))


### Refactoring

* remove legacy formats, the upgrade alias and the unused GetUsage RPC ([#462](https://github.com/LeonBerner/jidoka/issues/462)) ([99115a3](https://github.com/LeonBerner/jidoka/commit/99115a3659eee86e4f9689b0b83f4b59f5b7228e))

## [0.7.0](https://github.com/LeonBerner/jidoka/compare/v0.6.0...v0.7.0) (2026-12-14)


### Features

* **skills:** reuse before writing, and comment only the why ([#454](https://github.com/LeonBerner/jidoka/issues/454)) ([462a349](https://github.com/LeonBerner/jidoka/commit/462a34992d75ce4a29762f373f69648c7fd99991))


### Fixes

* **harness:** end Claude steps that finished but were held open or failed by leftovers ([#450](https://github.com/LeonBerner/jidoka/issues/450)) ([4a4705f](https://github.com/LeonBerner/jidoka/commit/4a4705f1fd84bf56f95ee991ada6b2b3503c3d17))

## [0.6.0](https://github.com/LeonBerner/jidoka/compare/v0.5.0...v0.6.0) (2026-12-13)


### Features

* **eval:** judge evals by the held-out tests of the jobs they replay ([#408](https://github.com/LeonBerner/jidoka/issues/408)) ([1a1addc](https://github.com/LeonBerner/jidoka/commit/1a1addcef85ff6dfd9eaa4f3d3efb7cebcf14da5))


### Fixes

* **eval:** show an eval job's agent no history after its base commit ([#407](https://github.com/LeonBerner/jidoka/issues/407)) ([6a7e355](https://github.com/LeonBerner/jidoka/commit/6a7e355f6a5b6d1b745c5f0ebfd89fc04f80bfdf))

## [0.5.0](https://github.com/LeonBerner/jidoka/compare/v0.4.0...v0.5.0) (2026-12-13)


### Features

* **eval:** measure whether the router earns its place ([#395](https://github.com/LeonBerner/jidoka/issues/395)) ([1f99226](https://github.com/LeonBerner/jidoka/commit/1f992267e8a326f0aa29a6f22fb7116da4f60391))


### Fixes

* **runner:** fetch a checkpoint's base commit with the forge token ([#390](https://github.com/LeonBerner/jidoka/issues/390)) ([874d0c6](https://github.com/LeonBerner/jidoka/commit/874d0c612e58ce58aab0f20a9f512e0d9baf4770))

## [0.4.0](https://github.com/LeonBerner/jidoka/compare/v0.3.0...v0.4.0) (2026-12-13)


### ⚠ BREAKING CHANGES

* **mcp:** generate the MCP tools from the API contract and run them as Connect procedures ([#143](https://github.com/LeonBerner/jidoka/issues/143))
* rename ticket to job and preset to pipeline everywhere, and start job IDs with j_ ([#138](https://github.com/LeonBerner/jidoka/issues/138))

### Features

* add jidoka factory check and report every factory problem ([#383](https://github.com/LeonBerner/jidoka/issues/383)) ([e59fcf5](https://github.com/LeonBerner/jidoka/commit/e59fcf5b9ec6bc2fd438b3d6f2d468fcafbdc7ee))
* **agentrunner:** give each runner slot a step user of its own ([#265](https://github.com/LeonBerner/jidoka/issues/265)) ([188943f](https://github.com/LeonBerner/jidoka/commit/188943f133720c2de325bde4256ce6c67c868cfb))
* **api:** define the public API in a protobuf contract, starting with runners ([#107](https://github.com/LeonBerner/jidoka/issues/107)) ([c5de673](https://github.com/LeonBerner/jidoka/commit/c5de6731be40133068cd99d21e086fb54071f0b3))
* **api:** move automations, pipelines and agents onto the contract ([#109](https://github.com/LeonBerner/jidoka/issues/109)) ([b0f73ff](https://github.com/LeonBerner/jidoka/commit/b0f73ff9a2f0adaf23d1302cedd003eaf4d14a36))
* **api:** move identity, settings and insights onto the contract and delete api.js ([#110](https://github.com/LeonBerner/jidoka/issues/110)) ([bfdff2d](https://github.com/LeonBerner/jidoka/commit/bfdff2d1c145ec9c3769acd728164629cb7de5a7))
* **api:** move jobs and runs onto the contract ([#108](https://github.com/LeonBerner/jidoka/issues/108)) ([ca35912](https://github.com/LeonBerner/jidoka/commit/ca35912aeef728a810f818bee4a40adedc33644f))
* **archtest:** limit file size, require module guides and give every tested package a tier ([#145](https://github.com/LeonBerner/jidoka/issues/145)) ([cd7843c](https://github.com/LeonBerner/jidoka/commit/cd7843ca210ac28711104ce1aa5913efa5276ac1))
* **cli:** give jidoka reload a short-lived loopback-only token ([#200](https://github.com/LeonBerner/jidoka/issues/200)) ([8cd2fff](https://github.com/LeonBerner/jidoka/commit/8cd2fff53e878b4f41d65819f793f5de6ac86183))
* **cli:** link each pull request to its issue with a closing line ([#384](https://github.com/LeonBerner/jidoka/issues/384)) ([d277bd4](https://github.com/LeonBerner/jidoka/commit/d277bd4ba8fd2e0f93f1cfc3d62da0f635970a21))
* **config:** reach Jidoka through any VPN, tunnel or proxy, set from the environment ([#325](https://github.com/LeonBerner/jidoka/issues/325)) ([616f65a](https://github.com/LeonBerner/jidoka/commit/616f65a8831d62cb6affed3f2479ef36035d56d4))
* **controlplane:** believe only X-Forwarded-For entries a trusted proxy wrote ([#335](https://github.com/LeonBerner/jidoka/issues/335)) ([a55dc05](https://github.com/LeonBerner/jidoka/commit/a55dc05bfa915f84bd3deb54566a754c286a7f2c))
* **controlplane:** make the API tier stateless and prove it behind a load balancer ([#174](https://github.com/LeonBerner/jidoka/issues/174)) ([c5bd289](https://github.com/LeonBerner/jidoka/commit/c5bd28918b66083e00710821c851d7647b4fe4b5))
* **controlplane:** merge a held pull request from the web app with JobService.MergePullRequest ([#333](https://github.com/LeonBerner/jidoka/issues/333)) ([5be4bfb](https://github.com/LeonBerner/jidoka/commit/5be4bfba37212d1306e5daafa42259e5c3c99941))
* **controlplane:** run the control plane as separate roles from one binary ([#172](https://github.com/LeonBerner/jidoka/issues/172)) ([515791d](https://github.com/LeonBerner/jidoka/commit/515791d20fca64e192bf8f986ed9c6ede606cf31))
* **controlplane:** send a heartbeat on a watch stream quiet for 30 seconds ([#332](https://github.com/LeonBerner/jidoka/issues/332)) ([a7eefc0](https://github.com/LeonBerner/jidoka/commit/a7eefc053278076031cd274769f25a1dacfa6573))
* **controlplane:** sign members in from a header the proxy in front sets ([#336](https://github.com/LeonBerner/jidoka/issues/336)) ([753ede1](https://github.com/LeonBerner/jidoka/commit/753ede17fcd555fe21eb42ccdd66eee9a5865a25))
* **controlplane:** warn when token-only sign-in's public_url resolves to a public address ([#331](https://github.com/LeonBerner/jidoka/issues/331)) ([12967f8](https://github.com/LeonBerner/jidoka/commit/12967f811b1e5491a717facd6f4f35d0d39ed39b))
* **deploy:** add a runner image with Chromium for Playwright ([#266](https://github.com/LeonBerner/jidoka/issues/266)) ([6b4101e](https://github.com/LeonBerner/jidoka/commit/6b4101eed53b91a46e5468b8e63decca22d603cc))
* **docker:** run Jidoka in one container ([#255](https://github.com/LeonBerner/jidoka/issues/255)) ([3f1ca7e](https://github.com/LeonBerner/jidoka/commit/3f1ca7e0db6388dabb76df1f05f850ed0e82e258))
* **e2brunner:** run each run in its own E2B sandbox with e2brunner.Connector ([#199](https://github.com/LeonBerner/jidoka/issues/199)) ([f4355ee](https://github.com/LeonBerner/jidoka/commit/f4355ee242d7c3c22aa86321932fad308939534d))
* **engine:** cap how many jobs a project runs at once ([#241](https://github.com/LeonBerner/jidoka/issues/241)) ([52f189a](https://github.com/LeonBerner/jidoka/commit/52f189a4f7869becd6d0ce7b11ee536fb7f4b454))
* **engine:** close each eval job's pull request once the job ends ([#330](https://github.com/LeonBerner/jidoka/issues/330)) ([421f60d](https://github.com/LeonBerner/jidoka/commit/421f60d21c7ba1706db6fdf337956d7fb69ff69f))
* **engine:** delete a job's screenshots branch once nothing shows it ([#271](https://github.com/LeonBerner/jidoka/issues/271)) ([d7fd5db](https://github.com/LeonBerner/jidoka/commit/d7fd5dbc55d6e3b7d0742582540e03a1b2b4c763))
* **engine:** fail a job whose run waits too long for a runner ([#238](https://github.com/LeonBerner/jidoka/issues/238)) ([6adbddd](https://github.com/LeonBerner/jidoka/commit/6adbdddd42b41e128fe04c2977a23f49c67c0d3f))
* **engine:** make the durable orchestrator the only one ([#169](https://github.com/LeonBerner/jidoka/issues/169)) ([7532f84](https://github.com/LeonBerner/jidoka/commit/7532f845c3bad9d1cf5724d2990ee2acec0f7251))
* **engine:** persist content-addressed factory snapshots per run ([#103](https://github.com/LeonBerner/jidoka/issues/103)) ([3a17932](https://github.com/LeonBerner/jidoka/commit/3a17932fb0e1f1aa18452ceaf5c3d14559a9ef32))
* **engine:** run each job as a durable DBOS workflow ([#164](https://github.com/LeonBerner/jidoka/issues/164)) ([145e2aa](https://github.com/LeonBerner/jidoka/commit/145e2aa46dffef2e929a492d34a6f6b88244130e))
* **engine:** run the merge gate as a run of its own ([#192](https://github.com/LeonBerner/jidoka/issues/192)) ([6e4cb2c](https://github.com/LeonBerner/jidoka/commit/6e4cb2c9fe45e26259363cc1fc04341c87881167))
* **engine:** say why a queued job waits with Engine.Wait and GetJob's wait ([#317](https://github.com/LeonBerner/jidoka/issues/317)) ([d316d09](https://github.com/LeonBerner/jidoka/commit/d316d090b1082306d7c36f0c5d2c10d766e67f8b))
* **engine:** send triggers, issue messages and the webhook through a transactional outbox ([#152](https://github.com/LeonBerner/jidoka/issues/152)) ([c530a2e](https://github.com/LeonBerner/jidoka/commit/c530a2ecc7bb42fc1f01fd4207f84334e0997e16))
* **engine:** wake a linked job's workflow on every trigger delivery ([#167](https://github.com/LeonBerner/jidoka/issues/167)) ([6b3af7e](https://github.com/LeonBerner/jidoka/commit/6b3af7e47b55db91d1aa20504545cf20e8b4e4e4))
* **eval:** replay past jobs with a candidate factory and compare them ([#159](https://github.com/LeonBerner/jidoka/issues/159)) ([127eac2](https://github.com/LeonBerner/jidoka/commit/127eac2651c6fecf82d6c7c15603d2a40c5bf08a))
* **evals:** pick an eval's jobs, list evals and total each side ([#318](https://github.com/LeonBerner/jidoka/issues/318)) ([df4bfa8](https://github.com/LeonBerner/jidoka/commit/df4bfa820b0cedb2f4f8825b74eb30be5457283a))
* **factory:** let a project overlay the factory's prompts and skills ([#294](https://github.com/LeonBerner/jidoka/issues/294)) ([5cd2422](https://github.com/LeonBerner/jidoka/commit/5cd24223807f684c840cde7b3ca124b2948ad40b))
* **factory:** ship skills/ in the binary and index them for every agent ([#231](https://github.com/LeonBerner/jidoka/issues/231)) ([5b7a151](https://github.com/LeonBerner/jidoka/commit/5b7a151a9b01bedbf6622ce898d24deb5d1bc1a0))
* **factory:** show the factory directory's changes and reload them from the web app ([#319](https://github.com/LeonBerner/jidoka/issues/319)) ([cca6fcc](https://github.com/LeonBerner/jidoka/commit/cca6fccc70757821015d8bc7b0fa33587fa95d72))
* **forge:** add a Forgejo code-host adapter ([#43](https://github.com/LeonBerner/jidoka/issues/43)) ([976c196](https://github.com/LeonBerner/jidoka/commit/976c1960a9356026cc19a503e16747d751741944))
* **forge:** read a pull request's review comments and commits ([#291](https://github.com/LeonBerner/jidoka/issues/291)) ([0489b53](https://github.com/LeonBerner/jidoka/commit/0489b53b06c7ad5285959bda5c068b2cfef16946))
* **harness:** run any agent that speaks the Agent Client Protocol ([#379](https://github.com/LeonBerner/jidoka/issues/379)) ([4199412](https://github.com/LeonBerner/jidoka/commit/41994122d853f5e0b8d0ca777ed907927f9e6854))
* **harness:** run Claude Code through ACP when its adapter is installed ([#171](https://github.com/LeonBerner/jidoka/issues/171)) ([0b0e493](https://github.com/LeonBerner/jidoka/commit/0b0e493453fad0091903aa90c7fd0e1508b8cc8f))
* **identity:** give each token an owner and revoke a user's tokens when they are disabled ([#201](https://github.com/LeonBerner/jidoka/issues/201)) ([fe3cf3b](https://github.com/LeonBerner/jidoka/commit/fe3cf3b7b722ebed02d12be6114dccb0ad4e9977))
* **identity:** link people to their forge accounts (forge_accounts, Settings) ([#357](https://github.com/LeonBerner/jidoka/issues/357)) ([6e158e8](https://github.com/LeonBerner/jidoka/commit/6e158e8aa0ff56a66997b4da6ec247f22e1ec4b4))
* **insights:** replace the Dashboard with Insights ([#303](https://github.com/LeonBerner/jidoka/issues/303)) ([22aefff](https://github.com/LeonBerner/jidoka/commit/22aefff4fa8dbf5c7fcacfb738ebabfc0d15feeb))
* **insights:** show the context tokens of each run ([#296](https://github.com/LeonBerner/jidoka/issues/296)) ([2ba6e7d](https://github.com/LeonBerner/jidoka/commit/2ba6e7d3a38fbdc060c75967a220fbd8f286b639))
* **job:** lay out the job page as runs, steps and the picked step ([#301](https://github.com/LeonBerner/jidoka/issues/301)) ([a044bd7](https://github.com/LeonBerner/jidoka/commit/a044bd72c79e42eb9aeea72e469eb243067882b6))
* **jobs:** append a versioned event to a gapless per-job log on every change ([#146](https://github.com/LeonBerner/jidoka/issues/146)) ([b39e21b](https://github.com/LeonBerner/jidoka/commit/b39e21bf8013e423cac6928925ac1a7666605ed8))
* **jobs:** export a job's event log as JSON lines and import it with ImportEvents ([#160](https://github.com/LeonBerner/jidoka/issues/160)) ([c29182c](https://github.com/LeonBerner/jidoka/commit/c29182cd6d7a4dda0f49b016af2dcbe58097f08a))
* **jobs:** keep a run's route.json as Run.route and show it in a Route tab ([#311](https://github.com/LeonBerner/jidoka/issues/311)) ([8964789](https://github.com/LeonBerner/jidoka/commit/8964789ec27b858801afabab2455766ec9f425ed))
* **jobs:** rebuild the job tables from the event log ([#150](https://github.com/LeonBerner/jidoka/issues/150)) ([331f498](https://github.com/LeonBerner/jidoka/commit/331f498cd3813bbdcfb951cb2025ce2793304756))
* **jobs:** refuse rerun or reply when another job holds the issue ([#377](https://github.com/LeonBerner/jidoka/issues/377)) ([c8622e9](https://github.com/LeonBerner/jidoka/commit/c8622e9cf391084132e457c17ff9314a6780731c))
* **jobs:** reply to a job from the web app without stopping its run ([#309](https://github.com/LeonBerner/jidoka/issues/309)) ([4beba58](https://github.com/LeonBerner/jidoka/commit/4beba58a994b706de26c4eda6ef06da8c245e974))
* **jobs:** retry a lost runner, a failed run and failed checks by RetryPolicy ([#165](https://github.com/LeonBerner/jidoka/issues/165)) ([3da1c98](https://github.com/LeonBerner/jidoka/commit/3da1c9866d9b0464d75f41e1b11fdcedf729d605))
* **jobs:** stream live job updates over Connect and stop polling the job and board pages ([#149](https://github.com/LeonBerner/jidoka/issues/149)) ([cc71f94](https://github.com/LeonBerner/jidoka/commit/cc71f949880eb3fa787f2eaef6593ee65eaeb235))
* **lessons:** collect corrections and keep candidate lessons ([#295](https://github.com/LeonBerner/jidoka/issues/295)) ([988604b](https://github.com/LeonBerner/jidoka/commit/988604bbc9bc13698b05d67e4e86d7360174a177))
* **lessons:** propose factory rules in a weekly pass ([#298](https://github.com/LeonBerner/jidoka/issues/298)) ([bf76ef4](https://github.com/LeonBerner/jidoka/commit/bf76ef4eb46b72a06bff1fd035bbc5cec7d983cc))
* put code-host operations behind a Forge seam ([#13](https://github.com/LeonBerner/jidoka/issues/13)) ([ca648f3](https://github.com/LeonBerner/jidoka/commit/ca648f31a9b27b54d6286dafbacb9485b4053edb))
* **retention:** compact old step output and empty old event snapshots in ApplyRetention ([#161](https://github.com/LeonBerner/jidoka/issues/161)) ([c759f43](https://github.com/LeonBerner/jidoka/commit/c759f43d0f81e312d236c00ff456f1192dbbbec5))
* **runner:** add the runner conformance suite and the Go runner SDK ([#173](https://github.com/LeonBerner/jidoka/issues/173)) ([72d11c9](https://github.com/LeonBerner/jidoka/commit/72d11c9ec02cd63945ac2f698b10659087f9f872))
* **runner:** allow login mode with the Seatbelt sandbox through a seeded private home ([#151](https://github.com/LeonBerner/jidoka/issues/151)) ([a357d60](https://github.com/LeonBerner/jidoka/commit/a357d601818bcfdfa98731a338bc0f7dee4a2a1d))
* **runner:** match pipelines to runners by isolation level ([#182](https://github.com/LeonBerner/jidoka/issues/182)) ([2d64f34](https://github.com/LeonBerner/jidoka/commit/2d64f346212d1c2e058e9d83d3ecda325bb8429e))
* **runner:** replace the runner routes with one Connect stream per runner ([#170](https://github.com/LeonBerner/jidoka/issues/170)) ([eaa3eb6](https://github.com/LeonBerner/jidoka/commit/eaa3eb66ebf92500469b056099a7ec4510bbb5d7))
* **runner:** sandbox local steps with macOS Seatbelt ([#48](https://github.com/LeonBerner/jidoka/issues/48)) ([237c58f](https://github.com/LeonBerner/jidoka/commit/237c58f0b8ca905d88326bf8ff865a6f23ab0521))
* **runner:** share one jittered reconnect wait across a runner's slots ([#237](https://github.com/LeonBerner/jidoka/issues/237)) ([ab71784](https://github.com/LeonBerner/jidoka/commit/ab71784995d3b3edaaf782dadd4767ad34d3198b))
* **runner:** show sandbox denials and local (seatbelt) runners ([#54](https://github.com/LeonBerner/jidoka/issues/54)) ([31cefbd](https://github.com/LeonBerner/jidoka/commit/31cefbd74754c91513de9e47b5d24244d0aeacc0))
* **runners:** show each runner as a card with its slots and labels on one line ([#302](https://github.com/LeonBerner/jidoka/issues/302)) ([b1692a4](https://github.com/LeonBerner/jidoka/commit/b1692a4264284510e5b0727ccbadef6fbe8a61fc))
* **runner:** start runs from a warm workspace built by .jidoka/setup.yaml ([#389](https://github.com/LeonBerner/jidoka/issues/389)) ([777a426](https://github.com/LeonBerner/jidoka/commit/777a4267e36a928b22e13a0f24237f02e9a4f131))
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
* **tracker:** claim issues and move their status as the job goes ([#388](https://github.com/LeonBerner/jidoka/issues/388)) ([881d0f4](https://github.com/LeonBerner/jidoka/commit/881d0f4f817b11e0b610a69d9aa760406c13237d))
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
* **web:** name and document agents that speak the Agent Client Protocol ([#380](https://github.com/LeonBerner/jidoka/issues/380)) ([aa11b42](https://github.com/LeonBerner/jidoka/commit/aa11b422020959d8e9aad5659419df902d76e46e))
* **web:** read an agent step's log as a Transcript tab ([#310](https://github.com/LeonBerner/jidoka/issues/310)) ([1df382a](https://github.com/LeonBerner/jidoka/commit/1df382a3f76ed32553984420b9399b4a4d7746f4))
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
* **web:** show evals and run one of the factory directory's changes ([#322](https://github.com/LeonBerner/jidoka/issues/322)) ([55299b3](https://github.com/LeonBerner/jidoka/commit/55299b3a8cb8f9d3926719cc1dd71c70f09f6019))
* **web:** show Jobs as a list beside a preview ([#299](https://github.com/LeonBerner/jidoka/issues/299)) ([f3e83d7](https://github.com/LeonBerner/jidoka/commit/f3e83d71bffa707fcc4618b3ec318186efaa0462))
* **web:** show why a queued job waits in a Why it waits panel ([#320](https://github.com/LeonBerner/jidoka/issues/320)) ([155a39c](https://github.com/LeonBerner/jidoka/commit/155a39c71ebc18eeed202515b3fbfd12f76bbf34))


### Fixes

* **config/identity:** count NAT64 addresses as the IPv4 they carry ([#385](https://github.com/LeonBerner/jidoka/issues/385)) ([ba536bf](https://github.com/LeonBerner/jidoka/commit/ba536bff19ff0feeb6b1a1ed89a594aedd80f241))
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
* **factory:** title pull requests in the repository's convention ([#393](https://github.com/LeonBerner/jidoka/issues/393)) ([02071b9](https://github.com/LeonBerner/jidoka/commit/02071b9356cc197306a025d361aa14344e8040bf))
* **fleet:** let a runner claim no more than its first hello ([#224](https://github.com/LeonBerner/jidoka/issues/224)) ([9d61ed4](https://github.com/LeonBerner/jidoka/commit/9d61ed45ba8d40a080a4a559549098a735797ec2))
* **forgejo:** ignore a label put on before it took its current name ([#221](https://github.com/LeonBerner/jidoka/issues/221)) ([4121967](https://github.com/LeonBerner/jidoka/commit/4121967b007458930ce8615f5d7c8f10085eda21))
* harden merging, the runner sandbox and the VM deploy ([#60](https://github.com/LeonBerner/jidoka/issues/60)) ([85102cb](https://github.com/LeonBerner/jidoka/commit/85102cb76200282d65f6b9dc5a88fde593ac9112))
* **harness:** fail a claude step whose background work was stopped ([#386](https://github.com/LeonBerner/jidoka/issues/386)) ([e374db0](https://github.com/LeonBerner/jidoka/commit/e374db0ecabeb0d047bbc413a666c30250732993))
* **harness:** load only the runner's own Claude Code settings ([#216](https://github.com/LeonBerner/jidoka/issues/216)) ([509ba10](https://github.com/LeonBerner/jidoka/commit/509ba108edef3632727c0ae6f744535e49454411))
* **identity:** identify people by forge user ID ([#210](https://github.com/LeonBerner/jidoka/issues/210)) ([91e4840](https://github.com/LeonBerner/jidoka/commit/91e4840635d65e3a7fa2576b76bc0a605d66abfa))
* **identity:** revoke the tokens a demoted user's new role cannot hold ([#218](https://github.com/LeonBerner/jidoka/issues/218)) ([8960382](https://github.com/LeonBerner/jidoka/commit/8960382f96fbc05d6af0a9958e4f11782d921cd7))
* **insights:** count only Jidoka's own merge as merged without a person ([#376](https://github.com/LeonBerner/jidoka/issues/376)) ([06c3c4e](https://github.com/LeonBerner/jidoka/commit/06c3c4e437962adb3f6630d06a3f284f7da215c5))
* **jobs:** claim the first free queued run instead of waiting on one job lock ([#184](https://github.com/LeonBerner/jidoka/issues/184)) ([fe2de29](https://github.com/LeonBerner/jidoka/commit/fe2de2907469acd133a598d789a75b04efee4b25))
* **otlp:** keep the collector's address out of a delivery error ([#228](https://github.com/LeonBerner/jidoka/issues/228)) ([0c29195](https://github.com/LeonBerner/jidoka/commit/0c291951e74143537fb80f98d4f40253f29e6d30))
* **runner:** log Codex in with OPENAI_API_KEY before the first step ([#387](https://github.com/LeonBerner/jidoka/issues/387)) ([4cee40d](https://github.com/LeonBerner/jidoka/commit/4cee40daccfc5dc059906bbe8a3cea62e0e44373))
* **runner:** mask secrets in run output, reports and tracker posts ([#225](https://github.com/LeonBerner/jidoka/issues/225)) ([7ae7a1f](https://github.com/LeonBerner/jidoka/commit/7ae7a1f15e9b888a2c7994e436f78bfeeb5fa500))
* **runner:** run host-side git without workspace-configured programs ([#46](https://github.com/LeonBerner/jidoka/issues/46)) ([c9ad9ac](https://github.com/LeonBerner/jidoka/commit/c9ad9ac37c17c50b8f74e74223ec10f5d3c49fda))
* **runner:** say when a failed run saves no checkpoint ([#42](https://github.com/LeonBerner/jidoka/issues/42)) ([5d5652c](https://github.com/LeonBerner/jidoka/commit/5d5652cb40fbdbef5ac7a5cefb90a66fbba7c84e))
* **runner:** search only the last maxHeld bytes for a secret's start ([#272](https://github.com/LeonBerner/jidoka/issues/272)) ([22e66b5](https://github.com/LeonBerner/jidoka/commit/22e66b5824d33242092901c7e1d1f58b2cfcaa99))
* **runner:** take the merge hand-off only from the merge step ([#65](https://github.com/LeonBerner/jidoka/issues/65)) ([56d7202](https://github.com/LeonBerner/jidoka/commit/56d720284892208a23c4167b6d0a1d8a22f7e47a))
* **ship:** adopt a branch update only when the pull request's diff is unchanged ([#267](https://github.com/LeonBerner/jidoka/issues/267)) ([7923c4a](https://github.com/LeonBerner/jidoka/commit/7923c4a5c4f66b02d6aa5bd60609313e9ccbb23a))
* **ship:** check a branch update's parents and read whole Forgejo lists ([#264](https://github.com/LeonBerner/jidoka/issues/264)) ([455a6d0](https://github.com/LeonBerner/jidoka/commit/455a6d09d895b16509805cde4cb3230227a8af67))
* **sources:** read who gave a Linear issue only from a certain history ([#197](https://github.com/LeonBerner/jidoka/issues/197)) ([355258d](https://github.com/LeonBerner/jidoka/commit/355258def5b97ad4393d49cfa63decafcd242a46))
* **sources:** take a pipeline label only from someone who may start jobs ([#215](https://github.com/LeonBerner/jidoka/issues/215)) ([9541596](https://github.com/LeonBerner/jidoka/commit/95415965909168aac7bcac6fd6646b2fa08dfe1d))
* **traces:** send the subtree of a run cancelled while it runs ([#168](https://github.com/LeonBerner/jidoka/issues/168)) ([fdac40a](https://github.com/LeonBerner/jidoka/commit/fdac40a6efe50351523423464e6bd56f30cfb42e))
* **updater:** trust the new release signing key ([#391](https://github.com/LeonBerner/jidoka/issues/391)) ([aceb2ac](https://github.com/LeonBerner/jidoka/commit/aceb2acb0e2972653c53e262fedb6eef8eb68879))
* **web:** open a gate's job from the command palette instead of approving it ([#193](https://github.com/LeonBerner/jidoka/issues/193)) ([738991c](https://github.com/LeonBerner/jidoka/commit/738991cd70d0f101b54bc2808c0d954b6e58fb23))


### Refactoring

* **mcp:** generate the MCP tools from the API contract and run them as Connect procedures ([#143](https://github.com/LeonBerner/jidoka/issues/143)) ([459f764](https://github.com/LeonBerner/jidoka/commit/459f764d26ac372e11dd22401b5ba648c3e5c7ff))
* rename ticket to job and preset to pipeline everywhere, and start job IDs with j_ ([#138](https://github.com/LeonBerner/jidoka/issues/138)) ([6ed5545](https://github.com/LeonBerner/jidoka/commit/6ed5545c57a7509438d2b2d5db4ff6479f9293b4))

## [0.3.0](https://github.com/LeonBerner/jidoka/compare/v0.2.0...v0.3.0) (2026-12-13)


### ⚠ BREAKING CHANGES

* **mcp:** generate the MCP tools from the API contract and run them as Connect procedures ([#143](https://github.com/LeonBerner/jidoka/issues/143))
* rename ticket to job and preset to pipeline everywhere, and start job IDs with j_ ([#138](https://github.com/LeonBerner/jidoka/issues/138))

### Features

* add jidoka factory check and report every factory problem ([#383](https://github.com/LeonBerner/jidoka/issues/383)) ([e59fcf5](https://github.com/LeonBerner/jidoka/commit/e59fcf5b9ec6bc2fd438b3d6f2d468fcafbdc7ee))
* **agentrunner:** give each runner slot a step user of its own ([#265](https://github.com/LeonBerner/jidoka/issues/265)) ([188943f](https://github.com/LeonBerner/jidoka/commit/188943f133720c2de325bde4256ce6c67c868cfb))
* **api:** define the public API in a protobuf contract, starting with runners ([#107](https://github.com/LeonBerner/jidoka/issues/107)) ([c5de673](https://github.com/LeonBerner/jidoka/commit/c5de6731be40133068cd99d21e086fb54071f0b3))
* **api:** move automations, pipelines and agents onto the contract ([#109](https://github.com/LeonBerner/jidoka/issues/109)) ([b0f73ff](https://github.com/LeonBerner/jidoka/commit/b0f73ff9a2f0adaf23d1302cedd003eaf4d14a36))
* **api:** move identity, settings and insights onto the contract and delete api.js ([#110](https://github.com/LeonBerner/jidoka/issues/110)) ([bfdff2d](https://github.com/LeonBerner/jidoka/commit/bfdff2d1c145ec9c3769acd728164629cb7de5a7))
* **api:** move jobs and runs onto the contract ([#108](https://github.com/LeonBerner/jidoka/issues/108)) ([ca35912](https://github.com/LeonBerner/jidoka/commit/ca35912aeef728a810f818bee4a40adedc33644f))
* **archtest:** limit file size, require module guides and give every tested package a tier ([#145](https://github.com/LeonBerner/jidoka/issues/145)) ([cd7843c](https://github.com/LeonBerner/jidoka/commit/cd7843ca210ac28711104ce1aa5913efa5276ac1))
* **cli:** give jidoka reload a short-lived loopback-only token ([#200](https://github.com/LeonBerner/jidoka/issues/200)) ([8cd2fff](https://github.com/LeonBerner/jidoka/commit/8cd2fff53e878b4f41d65819f793f5de6ac86183))
* **cli:** link each pull request to its issue with a closing line ([#384](https://github.com/LeonBerner/jidoka/issues/384)) ([d277bd4](https://github.com/LeonBerner/jidoka/commit/d277bd4ba8fd2e0f93f1cfc3d62da0f635970a21))
* **config:** reach Jidoka through any VPN, tunnel or proxy, set from the environment ([#325](https://github.com/LeonBerner/jidoka/issues/325)) ([616f65a](https://github.com/LeonBerner/jidoka/commit/616f65a8831d62cb6affed3f2479ef36035d56d4))
* **controlplane:** believe only X-Forwarded-For entries a trusted proxy wrote ([#335](https://github.com/LeonBerner/jidoka/issues/335)) ([a55dc05](https://github.com/LeonBerner/jidoka/commit/a55dc05bfa915f84bd3deb54566a754c286a7f2c))
* **controlplane:** make the API tier stateless and prove it behind a load balancer ([#174](https://github.com/LeonBerner/jidoka/issues/174)) ([c5bd289](https://github.com/LeonBerner/jidoka/commit/c5bd28918b66083e00710821c851d7647b4fe4b5))
* **controlplane:** merge a held pull request from the web app with JobService.MergePullRequest ([#333](https://github.com/LeonBerner/jidoka/issues/333)) ([5be4bfb](https://github.com/LeonBerner/jidoka/commit/5be4bfba37212d1306e5daafa42259e5c3c99941))
* **controlplane:** run the control plane as separate roles from one binary ([#172](https://github.com/LeonBerner/jidoka/issues/172)) ([515791d](https://github.com/LeonBerner/jidoka/commit/515791d20fca64e192bf8f986ed9c6ede606cf31))
* **controlplane:** send a heartbeat on a watch stream quiet for 30 seconds ([#332](https://github.com/LeonBerner/jidoka/issues/332)) ([a7eefc0](https://github.com/LeonBerner/jidoka/commit/a7eefc053278076031cd274769f25a1dacfa6573))
* **controlplane:** sign members in from a header the proxy in front sets ([#336](https://github.com/LeonBerner/jidoka/issues/336)) ([753ede1](https://github.com/LeonBerner/jidoka/commit/753ede17fcd555fe21eb42ccdd66eee9a5865a25))
* **controlplane:** warn when token-only sign-in's public_url resolves to a public address ([#331](https://github.com/LeonBerner/jidoka/issues/331)) ([12967f8](https://github.com/LeonBerner/jidoka/commit/12967f811b1e5491a717facd6f4f35d0d39ed39b))
* **deploy:** add a runner image with Chromium for Playwright ([#266](https://github.com/LeonBerner/jidoka/issues/266)) ([6b4101e](https://github.com/LeonBerner/jidoka/commit/6b4101eed53b91a46e5468b8e63decca22d603cc))
* **docker:** run Jidoka in one container ([#255](https://github.com/LeonBerner/jidoka/issues/255)) ([3f1ca7e](https://github.com/LeonBerner/jidoka/commit/3f1ca7e0db6388dabb76df1f05f850ed0e82e258))
* **e2brunner:** run each run in its own E2B sandbox with e2brunner.Connector ([#199](https://github.com/LeonBerner/jidoka/issues/199)) ([f4355ee](https://github.com/LeonBerner/jidoka/commit/f4355ee242d7c3c22aa86321932fad308939534d))
* **engine:** cap how many jobs a project runs at once ([#241](https://github.com/LeonBerner/jidoka/issues/241)) ([52f189a](https://github.com/LeonBerner/jidoka/commit/52f189a4f7869becd6d0ce7b11ee536fb7f4b454))
* **engine:** close each eval job's pull request once the job ends ([#330](https://github.com/LeonBerner/jidoka/issues/330)) ([421f60d](https://github.com/LeonBerner/jidoka/commit/421f60d21c7ba1706db6fdf337956d7fb69ff69f))
* **engine:** delete a job's screenshots branch once nothing shows it ([#271](https://github.com/LeonBerner/jidoka/issues/271)) ([d7fd5db](https://github.com/LeonBerner/jidoka/commit/d7fd5dbc55d6e3b7d0742582540e03a1b2b4c763))
* **engine:** fail a job whose run waits too long for a runner ([#238](https://github.com/LeonBerner/jidoka/issues/238)) ([6adbddd](https://github.com/LeonBerner/jidoka/commit/6adbdddd42b41e128fe04c2977a23f49c67c0d3f))
* **engine:** make the durable orchestrator the only one ([#169](https://github.com/LeonBerner/jidoka/issues/169)) ([7532f84](https://github.com/LeonBerner/jidoka/commit/7532f845c3bad9d1cf5724d2990ee2acec0f7251))
* **engine:** persist content-addressed factory snapshots per run ([#103](https://github.com/LeonBerner/jidoka/issues/103)) ([3a17932](https://github.com/LeonBerner/jidoka/commit/3a17932fb0e1f1aa18452ceaf5c3d14559a9ef32))
* **engine:** run each job as a durable DBOS workflow ([#164](https://github.com/LeonBerner/jidoka/issues/164)) ([145e2aa](https://github.com/LeonBerner/jidoka/commit/145e2aa46dffef2e929a492d34a6f6b88244130e))
* **engine:** run the merge gate as a run of its own ([#192](https://github.com/LeonBerner/jidoka/issues/192)) ([6e4cb2c](https://github.com/LeonBerner/jidoka/commit/6e4cb2c9fe45e26259363cc1fc04341c87881167))
* **engine:** say why a queued job waits with Engine.Wait and GetJob's wait ([#317](https://github.com/LeonBerner/jidoka/issues/317)) ([d316d09](https://github.com/LeonBerner/jidoka/commit/d316d090b1082306d7c36f0c5d2c10d766e67f8b))
* **engine:** send triggers, issue messages and the webhook through a transactional outbox ([#152](https://github.com/LeonBerner/jidoka/issues/152)) ([c530a2e](https://github.com/LeonBerner/jidoka/commit/c530a2ecc7bb42fc1f01fd4207f84334e0997e16))
* **engine:** wake a linked job's workflow on every trigger delivery ([#167](https://github.com/LeonBerner/jidoka/issues/167)) ([6b3af7e](https://github.com/LeonBerner/jidoka/commit/6b3af7e47b55db91d1aa20504545cf20e8b4e4e4))
* **eval:** replay past jobs with a candidate factory and compare them ([#159](https://github.com/LeonBerner/jidoka/issues/159)) ([127eac2](https://github.com/LeonBerner/jidoka/commit/127eac2651c6fecf82d6c7c15603d2a40c5bf08a))
* **evals:** pick an eval's jobs, list evals and total each side ([#318](https://github.com/LeonBerner/jidoka/issues/318)) ([df4bfa8](https://github.com/LeonBerner/jidoka/commit/df4bfa820b0cedb2f4f8825b74eb30be5457283a))
* **factory:** let a project overlay the factory's prompts and skills ([#294](https://github.com/LeonBerner/jidoka/issues/294)) ([5cd2422](https://github.com/LeonBerner/jidoka/commit/5cd24223807f684c840cde7b3ca124b2948ad40b))
* **factory:** ship skills/ in the binary and index them for every agent ([#231](https://github.com/LeonBerner/jidoka/issues/231)) ([5b7a151](https://github.com/LeonBerner/jidoka/commit/5b7a151a9b01bedbf6622ce898d24deb5d1bc1a0))
* **factory:** show the factory directory's changes and reload them from the web app ([#319](https://github.com/LeonBerner/jidoka/issues/319)) ([cca6fcc](https://github.com/LeonBerner/jidoka/commit/cca6fccc70757821015d8bc7b0fa33587fa95d72))
* **forge:** add a Forgejo code-host adapter ([#43](https://github.com/LeonBerner/jidoka/issues/43)) ([976c196](https://github.com/LeonBerner/jidoka/commit/976c1960a9356026cc19a503e16747d751741944))
* **forge:** read a pull request's review comments and commits ([#291](https://github.com/LeonBerner/jidoka/issues/291)) ([0489b53](https://github.com/LeonBerner/jidoka/commit/0489b53b06c7ad5285959bda5c068b2cfef16946))
* **harness:** run any agent that speaks the Agent Client Protocol ([#379](https://github.com/LeonBerner/jidoka/issues/379)) ([4199412](https://github.com/LeonBerner/jidoka/commit/41994122d853f5e0b8d0ca777ed907927f9e6854))
* **harness:** run Claude Code through ACP when its adapter is installed ([#171](https://github.com/LeonBerner/jidoka/issues/171)) ([0b0e493](https://github.com/LeonBerner/jidoka/commit/0b0e493453fad0091903aa90c7fd0e1508b8cc8f))
* **identity:** give each token an owner and revoke a user's tokens when they are disabled ([#201](https://github.com/LeonBerner/jidoka/issues/201)) ([fe3cf3b](https://github.com/LeonBerner/jidoka/commit/fe3cf3b7b722ebed02d12be6114dccb0ad4e9977))
* **identity:** link people to their forge accounts (forge_accounts, Settings) ([#357](https://github.com/LeonBerner/jidoka/issues/357)) ([6e158e8](https://github.com/LeonBerner/jidoka/commit/6e158e8aa0ff56a66997b4da6ec247f22e1ec4b4))
* **insights:** replace the Dashboard with Insights ([#303](https://github.com/LeonBerner/jidoka/issues/303)) ([22aefff](https://github.com/LeonBerner/jidoka/commit/22aefff4fa8dbf5c7fcacfb738ebabfc0d15feeb))
* **insights:** show the context tokens of each run ([#296](https://github.com/LeonBerner/jidoka/issues/296)) ([2ba6e7d](https://github.com/LeonBerner/jidoka/commit/2ba6e7d3a38fbdc060c75967a220fbd8f286b639))
* **job:** lay out the job page as runs, steps and the picked step ([#301](https://github.com/LeonBerner/jidoka/issues/301)) ([a044bd7](https://github.com/LeonBerner/jidoka/commit/a044bd72c79e42eb9aeea72e469eb243067882b6))
* **jobs:** append a versioned event to a gapless per-job log on every change ([#146](https://github.com/LeonBerner/jidoka/issues/146)) ([b39e21b](https://github.com/LeonBerner/jidoka/commit/b39e21bf8013e423cac6928925ac1a7666605ed8))
* **jobs:** export a job's event log as JSON lines and import it with ImportEvents ([#160](https://github.com/LeonBerner/jidoka/issues/160)) ([c29182c](https://github.com/LeonBerner/jidoka/commit/c29182cd6d7a4dda0f49b016af2dcbe58097f08a))
* **jobs:** keep a run's route.json as Run.route and show it in a Route tab ([#311](https://github.com/LeonBerner/jidoka/issues/311)) ([8964789](https://github.com/LeonBerner/jidoka/commit/8964789ec27b858801afabab2455766ec9f425ed))
* **jobs:** rebuild the job tables from the event log ([#150](https://github.com/LeonBerner/jidoka/issues/150)) ([331f498](https://github.com/LeonBerner/jidoka/commit/331f498cd3813bbdcfb951cb2025ce2793304756))
* **jobs:** refuse rerun or reply when another job holds the issue ([#377](https://github.com/LeonBerner/jidoka/issues/377)) ([c8622e9](https://github.com/LeonBerner/jidoka/commit/c8622e9cf391084132e457c17ff9314a6780731c))
* **jobs:** reply to a job from the web app without stopping its run ([#309](https://github.com/LeonBerner/jidoka/issues/309)) ([4beba58](https://github.com/LeonBerner/jidoka/commit/4beba58a994b706de26c4eda6ef06da8c245e974))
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
* **tracker:** claim issues and move their status as the job goes ([#388](https://github.com/LeonBerner/jidoka/issues/388)) ([881d0f4](https://github.com/LeonBerner/jidoka/commit/881d0f4f817b11e0b610a69d9aa760406c13237d))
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
* **web:** name and document agents that speak the Agent Client Protocol ([#380](https://github.com/LeonBerner/jidoka/issues/380)) ([aa11b42](https://github.com/LeonBerner/jidoka/commit/aa11b422020959d8e9aad5659419df902d76e46e))
* **web:** read an agent step's log as a Transcript tab ([#310](https://github.com/LeonBerner/jidoka/issues/310)) ([1df382a](https://github.com/LeonBerner/jidoka/commit/1df382a3f76ed32553984420b9399b4a4d7746f4))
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
* **web:** show evals and run one of the factory directory's changes ([#322](https://github.com/LeonBerner/jidoka/issues/322)) ([55299b3](https://github.com/LeonBerner/jidoka/commit/55299b3a8cb8f9d3926719cc1dd71c70f09f6019))
* **web:** show Jobs as a list beside a preview ([#299](https://github.com/LeonBerner/jidoka/issues/299)) ([f3e83d7](https://github.com/LeonBerner/jidoka/commit/f3e83d71bffa707fcc4618b3ec318186efaa0462))
* **web:** show why a queued job waits in a Why it waits panel ([#320](https://github.com/LeonBerner/jidoka/issues/320)) ([155a39c](https://github.com/LeonBerner/jidoka/commit/155a39c71ebc18eeed202515b3fbfd12f76bbf34))


### Fixes

* **config/identity:** count NAT64 addresses as the IPv4 they carry ([#385](https://github.com/LeonBerner/jidoka/issues/385)) ([ba536bf](https://github.com/LeonBerner/jidoka/commit/ba536bff19ff0feeb6b1a1ed89a594aedd80f241))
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
* **harness:** fail a claude step whose background work was stopped ([#386](https://github.com/LeonBerner/jidoka/issues/386)) ([e374db0](https://github.com/LeonBerner/jidoka/commit/e374db0ecabeb0d047bbc413a666c30250732993))
* **harness:** load only the runner's own Claude Code settings ([#216](https://github.com/LeonBerner/jidoka/issues/216)) ([509ba10](https://github.com/LeonBerner/jidoka/commit/509ba108edef3632727c0ae6f744535e49454411))
* **identity:** identify people by forge user ID ([#210](https://github.com/LeonBerner/jidoka/issues/210)) ([91e4840](https://github.com/LeonBerner/jidoka/commit/91e4840635d65e3a7fa2576b76bc0a605d66abfa))
* **identity:** revoke the tokens a demoted user's new role cannot hold ([#218](https://github.com/LeonBerner/jidoka/issues/218)) ([8960382](https://github.com/LeonBerner/jidoka/commit/8960382f96fbc05d6af0a9958e4f11782d921cd7))
* **insights:** count only Jidoka's own merge as merged without a person ([#376](https://github.com/LeonBerner/jidoka/issues/376)) ([06c3c4e](https://github.com/LeonBerner/jidoka/commit/06c3c4e437962adb3f6630d06a3f284f7da215c5))
* **jobs:** claim the first free queued run instead of waiting on one job lock ([#184](https://github.com/LeonBerner/jidoka/issues/184)) ([fe2de29](https://github.com/LeonBerner/jidoka/commit/fe2de2907469acd133a598d789a75b04efee4b25))
* **otlp:** keep the collector's address out of a delivery error ([#228](https://github.com/LeonBerner/jidoka/issues/228)) ([0c29195](https://github.com/LeonBerner/jidoka/commit/0c291951e74143537fb80f98d4f40253f29e6d30))
* **runner:** log Codex in with OPENAI_API_KEY before the first step ([#387](https://github.com/LeonBerner/jidoka/issues/387)) ([4cee40d](https://github.com/LeonBerner/jidoka/commit/4cee40daccfc5dc059906bbe8a3cea62e0e44373))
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
