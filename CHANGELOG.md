# Changelog

All notable changes are documented here. Versions follow
[Semantic Versioning](https://semver.org/). Entries are generated from
Conventional Commits by release-please when a release PR is merged; do
not edit released sections by hand. See CONTRIBUTING.md, "Releases".

## [0.2.0](https://github.com/captainyugi00/wandersim-cli/compare/v0.1.0...v0.2.0) (2026-12-05)


### Features

* **api:** add the shared contract for API keys and API errors ([#159](https://github.com/captainyugi00/wandersim-cli/issues/159)) ([e980ff7](https://github.com/captainyugi00/wandersim-cli/commit/e980ff782458eda8a91ea3fa5e965ca3e5c78929)), closes [#154](https://github.com/captainyugi00/wandersim-cli/issues/154)
* **api:** fail loudly without an API key instead of using the mock ([#193](https://github.com/captainyugi00/wandersim-cli/issues/193)) ([cdd3312](https://github.com/captainyugi00/wandersim-cli/commit/cdd331263a4ba6fd0c05ebb583577e082283ca42))
* **api:** sign in with /login and explain API errors ([#164](https://github.com/captainyugi00/wandersim-cli/issues/164)) ([544e3c7](https://github.com/captainyugi00/wandersim-cli/commit/544e3c7bf9138b166483158cd00162f86a1a1f00))
* **api:** stream from the wandersim API through the wreq sidecar ([#169](https://github.com/captainyugi00/wandersim-cli/issues/169)) ([bf7ea90](https://github.com/captainyugi00/wandersim-cli/commit/bf7ea9046ccbe9524fd60ec2aea489749e81423e))
* **brand:** show the site's animated ASCII wordmark ([#209](https://github.com/captainyugi00/wandersim-cli/issues/209)) ([df18510](https://github.com/captainyugi00/wandersim-cli/commit/df18510fa88411ee8a87e7c812c2c4c6d9f2b10f))
* **browser:** provision obscura in setup and tell the model whether the browser works ([#211](https://github.com/captainyugi00/wandersim-cli/issues/211)) ([9c964a9](https://github.com/captainyugi00/wandersim-cli/commit/9c964a9b8a9d3ade9aa3c859761729031f23a064))
* **install:** one-command install with sidecar setup and doctor ([#176](https://github.com/captainyugi00/wandersim-cli/issues/176)) ([e502266](https://github.com/captainyugi00/wandersim-cli/commit/e5022662345e203f751ffde2d18c6a9689d425a2))
* **swarm:** apply a run's branch from the CLI and write readable commits ([#210](https://github.com/captainyugi00/wandersim-cli/issues/210)) ([d0dae61](https://github.com/captainyugi00/wandersim-cli/commit/d0dae61530bb397459faf649f7fc8545580445d2))
* **swarm:** let the model start swarms itself with a tool ([#206](https://github.com/captainyugi00/wandersim-cli/issues/206)) ([ea35a9d](https://github.com/captainyugi00/wandersim-cli/commit/ea35a9d2718aaed6d577aed65a42ca8c7b58cb7f))
* **swarm:** run several swarms at once with their own identity ([#179](https://github.com/captainyugi00/wandersim-cli/issues/179)) ([596f7d7](https://github.com/captainyugi00/wandersim-cli/commit/596f7d77a95f60871fbe34cebf5491d41a822f79))
* **swarm:** run swarms beside the conversation and show their world live ([#221](https://github.com/captainyugi00/wandersim-cli/issues/221)) ([452a6a9](https://github.com/captainyugi00/wandersim-cli/commit/452a6a93926b47a45ae44aab330cf46931aaed02))
* **tui:** add /workflows, a full screen of every swarm and its agents ([#180](https://github.com/captainyugi00/wandersim-cli/issues/180)) ([d69c4bd](https://github.com/captainyugi00/wandersim-cli/commit/d69c4bd32b110059188da177bfbf2868ba9ef31f))
* **tui:** always show command output under shell calls ([#220](https://github.com/captainyugi00/wandersim-cli/issues/220)) ([1f3c458](https://github.com/captainyugi00/wandersim-cli/commit/1f3c458a6b677045064028e626085ae24ff33ba0))
* **tui:** list running swarms, agents and commands in a dock under the prompt ([#185](https://github.com/captainyugi00/wandersim-cli/issues/185)) ([9208340](https://github.com/captainyugi00/wandersim-cli/commit/9208340fd028d13dafe689dbd7492d8ad5e79265))
* **tui:** queue messages during a turn and send one instantly ([#177](https://github.com/captainyugi00/wandersim-cli/issues/177)) ([a983d3d](https://github.com/captainyugi00/wandersim-cli/commit/a983d3db70fe3978285dae8cc6dc207244b1b622))
* **tui:** rebuild the dock as a plain thread list under the prompt ([#192](https://github.com/captainyugi00/wandersim-cli/issues/192)) ([fd832b2](https://github.com/captainyugi00/wandersim-cli/commit/fd832b2b2b22070027790919ca538bb1c439eb4b))
* **tui:** run slash commands instantly while the model works ([#218](https://github.com/captainyugi00/wandersim-cli/issues/218)) ([204eacf](https://github.com/captainyugi00/wandersim-cli/commit/204eacf23c94a8cadf44aaa5ae5daf1e5c329662))
* **tui:** show the current configuration in the status bar and /status ([#178](https://github.com/captainyugi00/wandersim-cli/issues/178)) ([532d900](https://github.com/captainyugi00/wandersim-cli/commit/532d9004b12383e6a32249f111ffb291fb34a038))


### Bug Fixes

* **api:** count streamed usage once when the API repeats it ([#188](https://github.com/captainyugi00/wandersim-cli/issues/188)) ([864b808](https://github.com/captainyugi00/wandersim-cli/commit/864b8088ccefd5433b0453d31e8030a8f8227ef8))
* **chat:** ship a built-in system prompt with the environment ([#204](https://github.com/captainyugi00/wandersim-cli/issues/204)) ([137c4db](https://github.com/captainyugi00/wandersim-cli/commit/137c4dba8c3117b93d1b278f5b80e7eded031464))
* close the gaps left after v0.1.0 ([#162](https://github.com/captainyugi00/wandersim-cli/issues/162)) ([a5582c0](https://github.com/captainyugi00/wandersim-cli/commit/a5582c017ebadac31c2e4185fec02af2b890157a))
* **swarm:** plan with the real model and gate every scripted path to mock mode ([#196](https://github.com/captainyugi00/wandersim-cli/issues/196)) ([b52c787](https://github.com/captainyugi00/wandersim-cli/commit/b52c787136bd380f0df0476fe51a98398e9f24d9))
* **swarm:** step agents send requests the upstream accepts ([#225](https://github.com/captainyugi00/wandersim-cli/issues/225)) ([63d7bbf](https://github.com/captainyugi00/wandersim-cli/commit/63d7bbfa081ca76268922130f99784399a60e889))
* **swarm:** survive upstream outages instead of halting the whole layer ([#223](https://github.com/captainyugi00/wandersim-cli/issues/223)) ([0651902](https://github.com/captainyugi00/wandersim-cli/commit/06519026114dc2dfc5afee39e19c8e2e6c008823))
* **tui:** a calm working line with elapsed time and live token count ([#219](https://github.com/captainyugi00/wandersim-cli/issues/219)) ([6c0e1fb](https://github.com/captainyugi00/wandersim-cli/commit/6c0e1fb5abd8341d0b745363906f92a1d843fec3))
* **tui:** clean up the bottom of the screen ([#205](https://github.com/captainyugi00/wandersim-cli/issues/205)) ([9d4cf4d](https://github.com/captainyugi00/wandersim-cli/commit/9d4cf4d4f635da687f10a8a6084e301f63830e53))
* **tui:** keep the working animation smooth on long turns ([#203](https://github.com/captainyugi00/wandersim-cli/issues/203)) ([ef9190c](https://github.com/captainyugi00/wandersim-cli/commit/ef9190cd7d0884d3acd9738b4953ae1025f01078))
* **tui:** scroll the command palette to every command ([#175](https://github.com/captainyugi00/wandersim-cli/issues/175)) ([5aeb1b0](https://github.com/captainyugi00/wandersim-cli/commit/5aeb1b08bf4ddb69ef70668af6ea731ad226b34d))

## 0.1.0 (2026-12-03)


### Features

* **agents:** cli self-awareness toolset and runtime manual ([#128](https://github.com/captainyugi00/wandersim-cli/issues/128)) ([609abda](https://github.com/captainyugi00/wandersim-cli/commit/609abda109bb878e02069cc2c949d8f56344131d)), closes [#77](https://github.com/captainyugi00/wandersim-cli/issues/77)
* **brand:** add animated ascii wordmark splash ([#84](https://github.com/captainyugi00/wandersim-cli/issues/84)) ([40d7681](https://github.com/captainyugi00/wandersim-cli/commit/40d76817c92041cb479e6b469268f4e1d31799c3)), closes [#9](https://github.com/captainyugi00/wandersim-cli/issues/9)
* **brand:** add terminal component kit ([#83](https://github.com/captainyugi00/wandersim-cli/issues/83)) ([28ac555](https://github.com/captainyugi00/wandersim-cli/commit/28ac5552e9f8331c05ec6f78b2b80f3f0c0e1bda)), closes [#8](https://github.com/captainyugi00/wandersim-cli/issues/8)
* **brand:** add theme tokens from wandersim.lol ([#70](https://github.com/captainyugi00/wandersim-cli/issues/70)) ([8e574e7](https://github.com/captainyugi00/wandersim-cli/commit/8e574e73467cc7807aa6a4cc7d45291af8437739)), closes [#7](https://github.com/captainyugi00/wandersim-cli/issues/7)
* **browser:** agent browser tools ([#129](https://github.com/captainyugi00/wandersim-cli/issues/129)) ([0614544](https://github.com/captainyugi00/wandersim-cli/commit/0614544d0dd89c7c5e3ab811f9e0f8549b972348)), closes [#57](https://github.com/captainyugi00/wandersim-cli/issues/57)
* **browser:** browser safety and site permissions ([#133](https://github.com/captainyugi00/wandersim-cli/issues/133)) ([2c1ecb2](https://github.com/captainyugi00/wandersim-cli/commit/2c1ecb208a1897ca232d352649dc10cc61f35403)), closes [#58](https://github.com/captainyugi00/wandersim-cli/issues/58)
* **browser:** cdp client and browser port ([#127](https://github.com/captainyugi00/wandersim-cli/issues/127)) ([a24bc0c](https://github.com/captainyugi00/wandersim-cli/commit/a24bc0c5a79cd4fbc6dbd3fdeba83108b4c8121b)), closes [#56](https://github.com/captainyugi00/wandersim-cli/issues/56)
* **browser:** obscura process manager ([#123](https://github.com/captainyugi00/wandersim-cli/issues/123)) ([86f5a48](https://github.com/captainyugi00/wandersim-cli/commit/86f5a4851aedbe352e4896a6f1a7f2dc30be6582)), closes [#55](https://github.com/captainyugi00/wandersim-cli/issues/55)
* **commands:** /model ([#101](https://github.com/captainyugi00/wandersim-cli/issues/101)) ([16f6cba](https://github.com/captainyugi00/wandersim-cli/commit/16f6cba7d5ccd89d7bb1d1919e9970d306096dc4)), closes [#24](https://github.com/captainyugi00/wandersim-cli/issues/24)
* **commands:** add /btw for side questions ([#112](https://github.com/captainyugi00/wandersim-cli/issues/112)) ([82fcbfa](https://github.com/captainyugi00/wandersim-cli/commit/82fcbfad136594f8b20a8932ee73a1c96413e0df)), closes [#27](https://github.com/captainyugi00/wandersim-cli/issues/27)
* **commands:** add /compact and automatic compaction ([#108](https://github.com/captainyugi00/wandersim-cli/issues/108)) ([d5cec77](https://github.com/captainyugi00/wandersim-cli/commit/d5cec7751264152df4ff61e723dbe4ef6f7d96a3)), closes [#30](https://github.com/captainyugi00/wandersim-cli/issues/30)
* **commands:** add /goal to keep a session goal in view ([#113](https://github.com/captainyugi00/wandersim-cli/issues/113)) ([b1a4ca9](https://github.com/captainyugi00/wandersim-cli/commit/b1a4ca93f893e7093d8553244599ea3258df2292)), closes [#36](https://github.com/captainyugi00/wandersim-cli/issues/36)
* **commands:** add /loop for repeating prompts ([#111](https://github.com/captainyugi00/wandersim-cli/issues/111)) ([aa12189](https://github.com/captainyugi00/wandersim-cli/commit/aa1218911e594219237533ee5e43adde49373033)), closes [#26](https://github.com/captainyugi00/wandersim-cli/issues/26)
* **commands:** add /mcp to manage MCP servers ([#142](https://github.com/captainyugi00/wandersim-cli/issues/142)) ([9113596](https://github.com/captainyugi00/wandersim-cli/commit/911359661cef8c9d27f35e07ecf979893b1166e5)), closes [#37](https://github.com/captainyugi00/wandersim-cli/issues/37)
* **commands:** add /permissions to manage tool rules ([#114](https://github.com/captainyugi00/wandersim-cli/issues/114)) ([ac326d2](https://github.com/captainyugi00/wandersim-cli/commit/ac326d2724bd379bb4cfe8bb17d25982efa31632)), closes [#38](https://github.com/captainyugi00/wandersim-cli/issues/38)
* **commands:** add /resume to reopen past sessions ([#110](https://github.com/captainyugi00/wandersim-cli/issues/110)) ([1228bde](https://github.com/captainyugi00/wandersim-cli/commit/1228bde29c0add8a73ef44e5f17d70aaaee0891f)), closes [#25](https://github.com/captainyugi00/wandersim-cli/issues/25)
* **commands:** add /rewind for conversation and file edits ([#115](https://github.com/captainyugi00/wandersim-cli/issues/115)) ([fc2696e](https://github.com/captainyugi00/wandersim-cli/commit/fc2696e4141e4c615eedcefda7f0199b3f4e7a75)), closes [#39](https://github.com/captainyugi00/wandersim-cli/issues/39)
* **commands:** add the /clear command ([#105](https://github.com/captainyugi00/wandersim-cli/issues/105)) ([d9c9115](https://github.com/captainyugi00/wandersim-cli/commit/d9c9115587e257903e09315071235b420702087f)), closes [#29](https://github.com/captainyugi00/wandersim-cli/issues/29)
* **commands:** add the /color theme switcher ([#103](https://github.com/captainyugi00/wandersim-cli/issues/103)) ([8aeb76a](https://github.com/captainyugi00/wandersim-cli/commit/8aeb76ad4fa5e93eb56a5a5fa0964213a4cb7808)), closes [#32](https://github.com/captainyugi00/wandersim-cli/issues/32)
* **commands:** add the /config settings form ([#109](https://github.com/captainyugi00/wandersim-cli/issues/109)) ([3cee06d](https://github.com/captainyugi00/wandersim-cli/commit/3cee06d0f7c0e651b21f69ddd87622dc67a26f12)), closes [#31](https://github.com/captainyugi00/wandersim-cli/issues/31)
* **commands:** add the /context grid ([#107](https://github.com/captainyugi00/wandersim-cli/issues/107)) ([1bbea79](https://github.com/captainyugi00/wandersim-cli/commit/1bbea790baf6945109ee0ed5718fa40bc07259c5)), closes [#34](https://github.com/captainyugi00/wandersim-cli/issues/34)
* **commands:** add the /effort command ([#102](https://github.com/captainyugi00/wandersim-cli/issues/102)) ([2d51dd3](https://github.com/captainyugi00/wandersim-cli/commit/2d51dd367299798f0bda592a26d2c3264c853af7)), closes [#35](https://github.com/captainyugi00/wandersim-cli/issues/35)
* **commands:** add the /rename command ([#104](https://github.com/captainyugi00/wandersim-cli/issues/104)) ([dcc492a](https://github.com/captainyugi00/wandersim-cli/commit/dcc492a59b408f27e1cd1f4446788fd6b07333b9)), closes [#33](https://github.com/captainyugi00/wandersim-cli/issues/33)
* **commands:** add the live /usage panel ([#106](https://github.com/captainyugi00/wandersim-cli/issues/106)) ([38259c3](https://github.com/captainyugi00/wandersim-cli/commit/38259c3f91aebdb56f4c0b5cbcd411725df83e0d)), closes [#28](https://github.com/captainyugi00/wandersim-cli/issues/28)
* **commands:** command framework and palette ([#100](https://github.com/captainyugi00/wandersim-cli/issues/100)) ([aee76b9](https://github.com/captainyugi00/wandersim-cli/commit/aee76b9af81db2d658b2faab47987865539f3c9f)), closes [#23](https://github.com/captainyugi00/wandersim-cli/issues/23)
* **config:** add typed config with embedded defaults and layered loading ([#64](https://github.com/captainyugi00/wandersim-cli/issues/64)) ([3f7e9e5](https://github.com/captainyugi00/wandersim-cli/commit/3f7e9e5916775ca3dacf57f11a1089b08d882d77)), closes [#51](https://github.com/captainyugi00/wandersim-cli/issues/51)
* **domain:** add typed domain model and ports ([#65](https://github.com/captainyugi00/wandersim-cli/issues/65)) ([2a0c393](https://github.com/captainyugi00/wandersim-cli/commit/2a0c393f57a9e357b311bd0a1c651179d7a959dd)), closes [#52](https://github.com/captainyugi00/wandersim-cli/issues/52)
* **mw:** add file i/o broker ([#89](https://github.com/captainyugi00/wandersim-cli/issues/89)) ([f93bbc9](https://github.com/captainyugi00/wandersim-cli/commit/f93bbc90d5ebd6ca7e344894927b787ae67fa8a9)), closes [#12](https://github.com/captainyugi00/wandersim-cli/issues/12)
* **mw:** add non-blocking typed event bus ([#85](https://github.com/captainyugi00/wandersim-cli/issues/85)) ([1be104a](https://github.com/captainyugi00/wandersim-cli/commit/1be104a314c919c5715158a54c8a6a7e48a89635)), closes [#13](https://github.com/captainyugi00/wandersim-cli/issues/13)
* **mw:** add resource governor ([#88](https://github.com/captainyugi00/wandersim-cli/issues/88)) ([9d71646](https://github.com/captainyugi00/wandersim-cli/commit/9d716465a32b62f75f1c72904fe403fd7dd52595))
* **mw:** add stateless sessions and resource metering ([#90](https://github.com/captainyugi00/wandersim-cli/issues/90)) ([9598f4c](https://github.com/captainyugi00/wandersim-cli/commit/9598f4c62ff969f13e85f96f4e0d7253db611323)), closes [#14](https://github.com/captainyugi00/wandersim-cli/issues/14)
* **mw:** agent liveness, stale detection and reaping ([#119](https://github.com/captainyugi00/wandersim-cli/issues/119)) ([5bce35d](https://github.com/captainyugi00/wandersim-cli/commit/5bce35d8a1563529059af512072caf375e590409)), closes [#78](https://github.com/captainyugi00/wandersim-cli/issues/78)
* **mw:** resilient realtime streaming with retries and resumption ([#93](https://github.com/captainyugi00/wandersim-cli/issues/93)) ([9059647](https://github.com/captainyugi00/wandersim-cli/commit/9059647e5ba7ee048d015177f2366e7a4584dc38)), closes [#82](https://github.com/captainyugi00/wandersim-cli/issues/82)
* **prompts:** add a system prompt library with per-model assignment ([#120](https://github.com/captainyugi00/wandersim-cli/issues/120)) ([f1f5385](https://github.com/captainyugi00/wandersim-cli/commit/f1f5385f233dc8fe1bf48d1773234e9e2c00562e)), closes [#80](https://github.com/captainyugi00/wandersim-cli/issues/80)
* **prompts:** alert when a model has no system prompt ([#148](https://github.com/captainyugi00/wandersim-cli/issues/148)) ([0fa641b](https://github.com/captainyugi00/wandersim-cli/commit/0fa641bf5605b61444a52c0f12c18439adbf5012)), closes [#81](https://github.com/captainyugi00/wandersim-cli/issues/81)
* **provider:** add deterministic mock provider ([#92](https://github.com/captainyugi00/wandersim-cli/issues/92)) ([8ef91b4](https://github.com/captainyugi00/wandersim-cli/commit/8ef91b44f5e212c7c22266070729b94c7d3cc68f)), closes [#16](https://github.com/captainyugi00/wandersim-cli/issues/16)
* **registry:** add generic typed registry ([#63](https://github.com/captainyugi00/wandersim-cli/issues/63)) ([1165ceb](https://github.com/captainyugi00/wandersim-cli/commit/1165cebe3b51b492efb5fc6d84f943569abc21c7)), closes [#50](https://github.com/captainyugi00/wandersim-cli/issues/50)
* **swarm:** add agent mailboxes and joining a conversation ([#143](https://github.com/captainyugi00/wandersim-cli/issues/143)) ([c1a0e2e](https://github.com/captainyugi00/wandersim-cli/commit/c1a0e2ebb86c0b3ea7ef41fe7bf0640b8de8b008)), closes [#75](https://github.com/captainyugi00/wandersim-cli/issues/75)
* **swarm:** add the layer executor with self-verification ([#126](https://github.com/captainyugi00/wandersim-cli/issues/126)) ([4581d76](https://github.com/captainyugi00/wandersim-cli/commit/4581d7677e8f317df7327f445b8d9a5213da68d6)), closes [#43](https://github.com/captainyugi00/wandersim-cli/issues/43)
* **swarm:** add the layered planner ([#117](https://github.com/captainyugi00/wandersim-cli/issues/117)) ([c6bc52f](https://github.com/captainyugi00/wandersim-cli/commit/c6bc52f0eae9d5a58b0e36dd679670e4dd5cdf0a)), closes [#42](https://github.com/captainyugi00/wandersim-cli/issues/42)
* **swarm:** add the pixel-art swarm world ([#124](https://github.com/captainyugi00/wandersim-cli/issues/124)) ([7b05787](https://github.com/captainyugi00/wandersim-cli/commit/7b057873eb7facb1fbefc5b28c18dd84f5ada154)), closes [#45](https://github.com/captainyugi00/wandersim-cli/issues/45)
* **swarm:** add the verifier toolkit ([#122](https://github.com/captainyugi00/wandersim-cli/issues/122)) ([ede1e73](https://github.com/captainyugi00/wandersim-cli/commit/ede1e73799150a2728dcbf54f527c3d9cfa61189)), closes [#44](https://github.com/captainyugi00/wandersim-cli/issues/44)
* **swarm:** give writing step agents their own worktrees ([#146](https://github.com/captainyugi00/wandersim-cli/issues/146)) ([db3d69c](https://github.com/captainyugi00/wandersim-cli/commit/db3d69c286bc0e1b8f9e7f65db0a0447d54b840b))
* **swarm:** route agentic prompts to the swarm after consent ([#138](https://github.com/captainyugi00/wandersim-cli/issues/138)) ([bc528e0](https://github.com/captainyugi00/wandersim-cli/commit/bc528e00d9d0d837d51215dd4f4717a8af90442f)), closes [#41](https://github.com/captainyugi00/wandersim-cli/issues/41)
* **tools:** core coding tools ([#99](https://github.com/captainyugi00/wandersim-cli/issues/99)) ([fca974e](https://github.com/captainyugi00/wandersim-cli/commit/fca974e4203844ac13af48b09304288d36fd03d1)), closes [#98](https://github.com/captainyugi00/wandersim-cli/issues/98)
* **transport:** add wreq-python sidecar ([#91](https://github.com/captainyugi00/wandersim-cli/issues/91)) ([3e2d335](https://github.com/captainyugi00/wandersim-cli/commit/3e2d3354a31c71e7617d3a12125be062f5f6ab0d))
* **tui:** add the live agent focus view ([#147](https://github.com/captainyugi00/wandersim-cli/issues/147)) ([c937f9a](https://github.com/captainyugi00/wandersim-cli/commit/c937f9a9710d78199f1352e3002d75cd312d9b24)), closes [#76](https://github.com/captainyugi00/wandersim-cli/issues/76)
* **tui:** add the worktrees panel and diff viewer ([#131](https://github.com/captainyugi00/wandersim-cli/issues/131)) ([02ff1a4](https://github.com/captainyugi00/wandersim-cli/commit/02ff1a4d0ea58f07a8235ae5ccc9bd82edfbecbd)), closes [#74](https://github.com/captainyugi00/wandersim-cli/issues/74)
* **tui:** live page view ([#137](https://github.com/captainyugi00/wandersim-cli/issues/137)) ([5cf7fdb](https://github.com/captainyugi00/wandersim-cli/commit/5cf7fdbdac2ddba7517a19df4f86425b6102a4b9)), closes [#59](https://github.com/captainyugi00/wandersim-cli/issues/59)
* **tui:** permission prompts ([#97](https://github.com/captainyugi00/wandersim-cli/issues/97)) ([7eb44ca](https://github.com/captainyugi00/wandersim-cli/commit/7eb44ca6ab194275c88a4af685708046862a461a)), closes [#21](https://github.com/captainyugi00/wandersim-cli/issues/21)
* **tui:** render markdown in answers ([#144](https://github.com/captainyugi00/wandersim-cli/issues/144)) ([a1a60d1](https://github.com/captainyugi00/wandersim-cli/commit/a1a60d11bb124f27a7fa1d243d092999f13eef8b)), closes [#140](https://github.com/captainyugi00/wandersim-cli/issues/140)
* **tui:** repl shell layout ([#95](https://github.com/captainyugi00/wandersim-cli/issues/95)) ([45ba728](https://github.com/captainyugi00/wandersim-cli/commit/45ba728fbaf0de966c0d2fb2315fb8e29a4656cb)), closes [#19](https://github.com/captainyugi00/wandersim-cli/issues/19)
* **tui:** streaming transcript with thinking view ([#96](https://github.com/captainyugi00/wandersim-cli/issues/96)) ([df96384](https://github.com/captainyugi00/wandersim-cli/commit/df96384575af265d09dbb0a7c96d12d03e9411fc))
* **update:** update check against github releases ([#125](https://github.com/captainyugi00/wandersim-cli/issues/125)) ([9165c81](https://github.com/captainyugi00/wandersim-cli/commit/9165c815981cb3ec462ce4246dfd15e1e628c20e)), closes [#68](https://github.com/captainyugi00/wandersim-cli/issues/68)
* **update:** verified self-update with rollback ([#132](https://github.com/captainyugi00/wandersim-cli/issues/132)) ([38c4335](https://github.com/captainyugi00/wandersim-cli/commit/38c4335fd61a708ec14ea48298429f61d1a43f13)), closes [#69](https://github.com/captainyugi00/wandersim-cli/issues/69)
* **worktree:** add a worktree manager in the middleware ([#121](https://github.com/captainyugi00/wandersim-cli/issues/121)) ([e87ebf2](https://github.com/captainyugi00/wandersim-cli/commit/e87ebf25b2bfc6129708e5567439639ba8c13312))
* **worktree:** track live diffs for every worktree ([#130](https://github.com/captainyugi00/wandersim-cli/issues/130)) ([0ee6828](https://github.com/captainyugi00/wandersim-cli/commit/0ee6828151f9c661bfcdea782c2a58d69807aea9)), closes [#73](https://github.com/captainyugi00/wandersim-cli/issues/73)


### Bug Fixes

* **app:** pass the repo flag to newSwarmRig in the agents test ([#152](https://github.com/captainyugi00/wandersim-cli/issues/152)) ([d29851d](https://github.com/captainyugi00/wandersim-cli/commit/d29851db98f34ba347d480ced23d8ebd3d13ac99)), closes [#151](https://github.com/captainyugi00/wandersim-cli/issues/151)
* **release:** start versioning at 0.1.0 ([#136](https://github.com/captainyugi00/wandersim-cli/issues/136)) ([279a7ee](https://github.com/captainyugi00/wandersim-cli/commit/279a7ee43873afa80d00f6b7e1e4e91e3d49209f)), closes [#135](https://github.com/captainyugi00/wandersim-cli/issues/135)
* **tui:** make world sprites read as distinct little people ([#145](https://github.com/captainyugi00/wandersim-cli/issues/145)) ([31c32a8](https://github.com/captainyugi00/wandersim-cli/commit/31c32a8ac472c52225b906388faa09af8e1cdcb9)), closes [#141](https://github.com/captainyugi00/wandersim-cli/issues/141)
* **tui:** seat world workers beside the monitor ([#150](https://github.com/captainyugi00/wandersim-cli/issues/150)) ([4b918c4](https://github.com/captainyugi00/wandersim-cli/commit/4b918c4c92b2f3d87be09ff7e6d0f754d32abf46)), closes [#149](https://github.com/captainyugi00/wandersim-cli/issues/149)


### Refactoring

* **enum:** extract shared generic enum package ([#87](https://github.com/captainyugi00/wandersim-cli/issues/87)) ([03dce3e](https://github.com/captainyugi00/wandersim-cli/commit/03dce3e03d8d57335dc41c45d51a49c990983312)), closes [#86](https://github.com/captainyugi00/wandersim-cli/issues/86)

## 0.0.0 (scaffold)

### Added
- Go module scaffold, composition root and build tooling (#2)
- CI: build and race tests on three OSes, lint, flow checks (#3)
- Contributing guide, issue forms and PR template (#4)
- Architecture decision records and depguard layering (#5)
- Agent guides (AGENTS.md, CLAUDE.md) and project docs (#46)
