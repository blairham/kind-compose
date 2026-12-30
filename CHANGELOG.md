# Changelog

All notable changes to kind-compose are recorded here. A release's notes are its section here.
release-please writes every section from the Conventional Commit titles of the pull requests it
carries (see CONTRIBUTING.md); edit a title, not this file.

The project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html). Pre-stable
releases (`v0.x.y`) make no API-stability promise.

## [0.22.0](https://github.com/blairham/kind-compose/compare/v0.21.0...v0.22.0) (2026-12-30)


### ⚠ BREAKING CHANGES

* on a cluster or vcluster a kind-aws file adopts, or a kind-aws cluster made before this release without an ALB, TLS data services (RDS for PostgreSQL or with IAM database authentication, ElastiCache with transit encryption, MSK over TLS) now need cert-manager installed on it (or recreate the cluster); kind-compose no longer installs it there. Clusters the kind-aws provider makes from now on are unchanged.

### Added

* **plugins:** trusted namespaces are configurable ([#181](https://github.com/blairham/kind-compose/issues/181)) ([dfd4b7a](https://github.com/blairham/kind-compose/commit/dfd4b7a45f86ef794df40629a3f1cb1f6db24569)), closes [#180](https://github.com/blairham/kind-compose/issues/180)
* run provider kind-aws through localcloud-io's plugins ([#184](https://github.com/blairham/kind-compose/issues/184)) ([5836be0](https://github.com/blairham/kind-compose/commit/5836be03867e4a8b47d320ef6db4e96832ab4d9d)), closes [#183](https://github.com/blairham/kind-compose/issues/183)

## [0.21.0](https://github.com/blairham/kind-compose/compare/v0.20.1...v0.21.0) (2026-12-29)


### Added

* build stack.yaml images through the engine plugin, covered by E2E ([#178](https://github.com/blairham/kind-compose/issues/178)) ([882a7a4](https://github.com/blairham/kind-compose/commit/882a7a4c1a2ab0477b51a4fb25987482e7720bef))

## [0.20.1](https://github.com/blairham/kind-compose/compare/v0.20.0...v0.20.1) (2026-12-28)


### Fixed

* **deps:** update cluster-providers to v0.9.0 so the docker provider follows the docker context ([#175](https://github.com/blairham/kind-compose/issues/175)) ([e1854f9](https://github.com/blairham/kind-compose/commit/e1854f9b2aa71e01cb22dc21a470cd8e1121b851))

## [0.20.0](https://github.com/blairham/kind-compose/compare/v0.19.0...v0.20.0) (2026-12-28)


### ⚠ BREAKING CHANGES

* up no longer adds a new shared kind cluster's context to your kubeconfig. Use up --export-kubeconfig or kind-compose kubeconfig --export, or point tools at the file kind-compose kubeconfig prints.
* kind-compose.yml's `fragments:`, `presets:`, `patches:` and `requires.sources`, and `kind-compose.local.yml`, are refused. The `-preset`, `-set` and `-feature` options, the `FRAGMENT_<INSTANCE>_<OUTPUT>` variables, `kind-compose fragments list|show|why|diff`, `pkg/plugin` (the source plugin protocol) and the `kindcompose` fragment API are removed. To move a project: replace each `fragments:` instance with a `use:` entry for the same fragment's stack fragment, moving its inputs under `with:`; add a `registries:` entry for where it is published; delete `requires.sources`, `presets:`, `patches:` and `kind-compose.local.yml`; run `kind-compose init`, then any command, and commit `kind-compose.lock` and `stack-fragments.lock`. See docs/reference/kind-compose-yml.md, "Stack fragments: use".

### Added

* clusters and add-ons through the cluster-providers runtime; k3s, eks, the vcluster layer and chaosmesh are now signed plugins, so working offline needs one `kind-compose init` first ([#167](https://github.com/blairham/kind-compose/issues/167)) ([bc3f796](https://github.com/blairham/kind-compose/commit/bc3f7963364d714abefa97c5ef026b63997c6d0b))
* engines are plugins ([#168](https://github.com/blairham/kind-compose/issues/168)) ([5fad489](https://github.com/blairham/kind-compose/commit/5fad489872aa0fdc558cf1c08564cbf945a2d98f))
* never touch ~/.kube/config unless asked ([#170](https://github.com/blairham/kind-compose/issues/170)) ([abaae27](https://github.com/blairham/kind-compose/commit/abaae27ee126c564acaa313070d7dd96f624be51))
* remove the source plugin kind and fragments: ([#162](https://github.com/blairham/kind-compose/issues/162)) ([d58e313](https://github.com/blairham/kind-compose/commit/d58e313c548b7edbe36600e7c4d97e8a41cb58aa)), closes [#161](https://github.com/blairham/kind-compose/issues/161)


### Fixed

* adopt a vcluster from a kind-aws file again ([#169](https://github.com/blairham/kind-compose/issues/169)) ([6476da3](https://github.com/blairham/kind-compose/commit/6476da3de85c4c60c89c480f35eb0be7a1cd563d))

## [0.19.0](https://github.com/blairham/kind-compose/compare/v0.18.0...v0.19.0) (2026-12-28)


### Added

* use: resolves stack fragments through the resolver plugin ([#157](https://github.com/blairham/kind-compose/issues/157)) ([7062c02](https://github.com/blairham/kind-compose/commit/7062c02aaea8888fb521d23269117018e65b1481))

## [0.18.0](https://github.com/blairham/kind-compose/compare/v0.17.1...v0.18.0) (2026-12-27)


### ⚠ BREAKING CHANGES

* pkg/plugin no longer serves target providers (Serve, Open, Launched, Handshake and the targetv1 stubs are gone), and pkg/vcluster is removed; its HostName lives in cluster-providers' vcluster package. A provider: target other than kind-aws is refused. So is one that an earlier release set up through its plugin: tear it down with kind-compose 0.17 first.

### Added

* remove the target provider plugin contract and pkg/vcluster ([#141](https://github.com/blairham/kind-compose/issues/141)) ([8928dda](https://github.com/blairham/kind-compose/commit/8928dda9ea9eebcc7325e2997ee56f92abf1c8f5))

## [0.17.1](https://github.com/blairham/kind-compose/compare/v0.17.0...v0.17.1) (2026-12-27)


### Fixed

* read a context target's kubeconfig from kubectl's files when none is named ([#140](https://github.com/blairham/kind-compose/issues/140)) ([977b3f4](https://github.com/blairham/kind-compose/commit/977b3f4d90c2813c1a9d8aa543576cb0cd1bd450))

## [0.17.0](https://github.com/blairham/kind-compose/compare/v0.16.0...v0.17.0) (2026-12-27)


### ⚠ BREAKING CHANGES

* down no longer stops a project's own kind cluster. Its named volumes survive as before, and down -v still deletes it.

### Added

* **engine:** a public engine API the CLI is built on ([#134](https://github.com/blairham/kind-compose/issues/134)) ([fdb68ce](https://github.com/blairham/kind-compose/commit/fdb68ce7131fb5d9f6d277ee0a8844177d16c77c))
* **engine:** kind-compose as a stack-spec engine ([#136](https://github.com/blairham/kind-compose/issues/136)) ([99b41b3](https://github.com/blairham/kind-compose/commit/99b41b3e55922ad782c3485ea00a0cd44984a075))
* make kind-aws backends cluster-only and mount the project's binds ([#138](https://github.com/blairham/kind-compose/issues/138)) ([2c90ae8](https://github.com/blairham/kind-compose/commit/2c90ae89d31625f2af7282655be795ab4ce96003))
* run a project on a cluster from cluster-providers, chosen by backends.yaml ([#137](https://github.com/blairham/kind-compose/issues/137)) ([bb2f3b1](https://github.com/blairham/kind-compose/commit/bb2f3b111b3caa2ec533b53a8e74f40a71456dc5))
* run kind-compose.yml targets as the backends they translate to ([#139](https://github.com/blairham/kind-compose/issues/139)) ([9d79dbf](https://github.com/blairham/kind-compose/commit/9d79dbfdff50a3739342fd86c663c578e1647bbb))

## [0.16.0](https://github.com/blairham/kind-compose/compare/v0.15.0...v0.16.0) (2026-12-25)


### Added

* **target:** a kind handle maps a registry name to its push address ([#123](https://github.com/blairham/kind-compose/issues/123)) ([1e52552](https://github.com/blairham/kind-compose/commit/1e52552ca027d4d0264646159c6648d2d66a67d0)), closes [#121](https://github.com/blairham/kind-compose/issues/121)
* **target:** honor the remote keys on a kind handle under isolation: vcluster ([#125](https://github.com/blairham/kind-compose/issues/125)) ([2fd3b0f](https://github.com/blairham/kind-compose/commit/2fd3b0f8c4c46d183adb35354c04c9a3dde66b02))


### Fixed

* **engine:** show a global service's runtime numbers everywhere ([#127](https://github.com/blairham/kind-compose/issues/127)) ([56da7e7](https://github.com/blairham/kind-compose/commit/56da7e7b95b82599d818a8631928d0bf3cf89e5d)), closes [#126](https://github.com/blairham/kind-compose/issues/126)
* **target:** keep a provider target's record until down -v's Delete succeeds ([#130](https://github.com/blairham/kind-compose/issues/130)) ([dae1fb4](https://github.com/blairham/kind-compose/commit/dae1fb4a430fd9158bbf6849c470af05d2aba321)), closes [#129](https://github.com/blairham/kind-compose/issues/129)

## [0.15.0](https://github.com/blairham/kind-compose/compare/v0.14.3...v0.15.0) (2026-12-24)


### Added

* **config:** let a project own extra Kubernetes objects with manifests: ([#118](https://github.com/blairham/kind-compose/issues/118)) ([d9904d7](https://github.com/blairham/kind-compose/commit/d9904d753c02a2d4180bc3cd17296fa1cfe0846e)), closes [#102](https://github.com/blairham/kind-compose/issues/102)
* **config:** let kind-compose.yml require a kind-compose version ([#119](https://github.com/blairham/kind-compose/issues/119)) ([ac2148c](https://github.com/blairham/kind-compose/commit/ac2148c5a0689feb129fe180aead099d43fa008c))
* **render:** run deploy.mode global as a DaemonSet on remote targets ([#122](https://github.com/blairham/kind-compose/issues/122)) ([2a0ac4b](https://github.com/blairham/kind-compose/commit/2a0ac4be9421cbf238663c56b05751fa8a648d97)), closes [#114](https://github.com/blairham/kind-compose/issues/114)
* **target:** honor registry, volumeSize, storageClass and publish on a provider's kind handle ([#117](https://github.com/blairham/kind-compose/issues/117)) ([dbc168e](https://github.com/blairham/kind-compose/commit/dbc168ec43b998f3d9a873e733d1f0de4fe4b874)), closes [#109](https://github.com/blairham/kind-compose/issues/109)


### Fixed

* **render:** report deploy.mode global instead of dropping it ([#115](https://github.com/blairham/kind-compose/issues/115)) ([07d5109](https://github.com/blairham/kind-compose/commit/07d5109ce292d23faa59716249f32e8eadd45ddd)), closes [#114](https://github.com/blairham/kind-compose/issues/114)

## [0.14.3](https://github.com/blairham/kind-compose/compare/v0.14.2...v0.14.3) (2026-12-23)


### Fixed

* **command:** honor -c in init, update, providers, plugin exec and dev ([#111](https://github.com/blairham/kind-compose/issues/111)) ([8e9be22](https://github.com/blairham/kind-compose/commit/8e9be22d4f6c1808a5fd0b5ede67d9e60dfbeba5)), closes [#99](https://github.com/blairham/kind-compose/issues/99)
* **target:** refuse remote-only keys on a provider's kind handle ([#108](https://github.com/blairham/kind-compose/issues/108)) ([d1d4eda](https://github.com/blairham/kind-compose/commit/d1d4eda8adf4076f7fc9a1de1f5364f9ad02eb36)), closes [#100](https://github.com/blairham/kind-compose/issues/100)

## [0.14.2](https://github.com/blairham/kind-compose/compare/v0.14.1...v0.14.2) (2026-12-22)


### Fixed

* **target:** kill the plugins when kind-compose is interrupted ([#105](https://github.com/blairham/kind-compose/issues/105)) ([22fd03a](https://github.com/blairham/kind-compose/commit/22fd03adbccc7e3702aab4a64e54dbab05a1d127)), closes [#104](https://github.com/blairham/kind-compose/issues/104)

## [0.14.1](https://github.com/blairham/kind-compose/compare/v0.14.0...v0.14.1) (2026-12-22)


### Fixed

* **fragments:** let a fragment set x-kind-compose.secretEnv ([#97](https://github.com/blairham/kind-compose/issues/97)) ([5aa31cd](https://github.com/blairham/kind-compose/commit/5aa31cd92d5328c0f9366c7bbe6323aa80da6076)), closes [#96](https://github.com/blairham/kind-compose/issues/96)

## [0.14.0](https://github.com/blairham/kind-compose/compare/v0.13.0...v0.14.0) (2026-12-22)


### Added

* **build:** pass compose build secrets to docker build ([#93](https://github.com/blairham/kind-compose/issues/93)) ([5d4ad58](https://github.com/blairham/kind-compose/commit/5d4ad58bb5cdebb64a0d22ec1cfe49c337e9ee77)), closes [#91](https://github.com/blairham/kind-compose/issues/91)
* **fragments:** secrets for capabilities, as references never values ([#95](https://github.com/blairham/kind-compose/issues/95)) ([6c9cd0e](https://github.com/blairham/kind-compose/commit/6c9cd0e2ff83c3255aad91181a1997f49212aac7))

## [0.13.0](https://github.com/blairham/kind-compose/compare/v0.12.1...v0.13.0) (2026-12-22)


### Added

* **fragments:** instances a target provides ([#89](https://github.com/blairham/kind-compose/issues/89)) ([4baf0c9](https://github.com/blairham/kind-compose/commit/4baf0c96b7d21ba2ab5d73934960292bee30112c))

## [0.12.1](https://github.com/blairham/kind-compose/compare/v0.12.0...v0.12.1) (2026-12-21)


### Fixed

* plugin-registry 0.4.1, so update stops flagging every upgrade ([#82](https://github.com/blairham/kind-compose/issues/82)) ([2571a55](https://github.com/blairham/kind-compose/commit/2571a551e2e96c1afe40a2d9840ef96f9eb9d3fd))

## [0.12.0](https://github.com/blairham/kind-compose/compare/v0.11.0...v0.12.0) (2026-12-21)


### Added

* **render:** x-kind-compose readinessHTTP, an httpGet readiness probe ([#80](https://github.com/blairham/kind-compose/issues/80)) ([718a52e](https://github.com/blairham/kind-compose/commit/718a52ed23ad69ebc6d30b51b737a16420a9d14d))

## [0.11.0](https://github.com/blairham/kind-compose/compare/v0.10.1...v0.11.0) (2026-12-21)


### Added

* trust entries take a fragmentIdentity; plugin-registry 0.4.0 ([#78](https://github.com/blairham/kind-compose/issues/78)) ([653c647](https://github.com/blairham/kind-compose/commit/653c647c99bed5858be7beddd7c7768f15df6dbd))

## [0.10.1](https://github.com/blairham/kind-compose/compare/v0.10.0...v0.10.1) (2026-12-21)


### Fixed

* fill an empty claim from the image on remote targets ([#76](https://github.com/blairham/kind-compose/issues/76)) ([9e039b7](https://github.com/blairham/kind-compose/commit/9e039b74c86da7d0a54cec06133aa638ffcfe715))

## [0.10.0](https://github.com/blairham/kind-compose/compare/v0.9.0...v0.10.0) (2026-12-21)


### Added

* fragment outputs reach the project as ${FRAGMENT_&lt;INSTANCE&gt;_&lt;OUTPUT&gt;} ([#69](https://github.com/blairham/kind-compose/issues/69)) ([ca0a9d9](https://github.com/blairham/kind-compose/commit/ca0a9d9ad03fb9bc37897a5ad564f8290a5d7c8f))


### Fixed

* fill an empty named volume from the image, as Docker does ([#73](https://github.com/blairham/kind-compose/issues/73)) ([6b50a71](https://github.com/blairham/kind-compose/commit/6b50a71c98ec87b514c8d5e85199a5c72008179f))

## [0.9.0](https://github.com/blairham/kind-compose/compare/v0.8.0...v0.9.0) (2026-12-20)


### Added

* down acts on the names every up of a fragment project recorded ([#65](https://github.com/blairham/kind-compose/issues/65)) ([1063bcb](https://github.com/blairham/kind-compose/commit/1063bcb577f30bf7f2606e4f9463dea5208a6470))
* fragments list/show/why/diff and the --preset/--set/--feature layer ([#66](https://github.com/blairham/kind-compose/issues/66)) ([6056f68](https://github.com/blairham/kind-compose/commit/6056f68e42be7b41b5016ae3051c57dc5f019c04))
* the source plugin contract, rendered fragments merged into the project ([#63](https://github.com/blairham/kind-compose/issues/63)) ([fd47eac](https://github.com/blairham/kind-compose/commit/fd47eac7918bc4c126bc50133a0d37524db856ff))
* x-kind-compose secretEnv, environment variables from a Secret's keys ([#68](https://github.com/blairham/kind-compose/issues/68)) ([9bee346](https://github.com/blairham/kind-compose/commit/9bee3462faf57aed816f8ebd2b2baba177966a87))

## [0.8.0](https://github.com/blairham/kind-compose/compare/v0.7.0...v0.8.0) (2026-12-20)


### Added

* read fragments, presets, patches and the local file, and pin fragments at init ([#59](https://github.com/blairham/kind-compose/issues/59)) ([31d764c](https://github.com/blairham/kind-compose/commit/31d764cb79d6d9e5e0ddade80886d6d1c974863c))
* the target provider contract carries the install namespace ([#61](https://github.com/blairham/kind-compose/issues/61)) ([35826b2](https://github.com/blairham/kind-compose/commit/35826b2c5f842576635b49e31ae17ada3ff72591))
* the target provider contract names the vcluster services go into ([#62](https://github.com/blairham/kind-compose/issues/62)) ([1dc235b](https://github.com/blairham/kind-compose/commit/1dc235bce7cdc295b99a84fde35d1a25f8e85230))

## [0.7.0](https://github.com/blairham/kind-compose/compare/v0.6.1...v0.7.0) (2026-12-19)


### Added

* cache prune keeps the provider binaries projects recorded ([#57](https://github.com/blairham/kind-compose/issues/57)) ([d4a23f4](https://github.com/blairham/kind-compose/commit/d4a23f45b2a440cc0c029b90a231459085ee4ae5))
* describe includes a provider target's own Describe ([#56](https://github.com/blairham/kind-compose/issues/56)) ([75eff22](https://github.com/blairham/kind-compose/commit/75eff222233f6eae149c1de598b6ab85853ecf10))
* interpolate a provider target's outputs into the compose files ([#54](https://github.com/blairham/kind-compose/issues/54)) ([f86263d](https://github.com/blairham/kind-compose/commit/f86263dd8e19221fc13b6a81146c4555e547f1a7))

## [0.6.1](https://github.com/blairham/kind-compose/compare/v0.6.0...v0.6.1) (2026-12-19)


### Fixed

* render a provider target as its handle before the first up ([#51](https://github.com/blairham/kind-compose/issues/51)) ([e701d2d](https://github.com/blairham/kind-compose/commit/e701d2d31988c763e477f8bf481adf16351ca082))

## [0.6.0](https://github.com/blairham/kind-compose/compare/v0.5.0...v0.6.0) (2026-12-18)


### Added

* pin target provider plugins in kind-compose.lock ([#45](https://github.com/blairham/kind-compose/issues/45)) ([dddca7c](https://github.com/blairham/kind-compose/commit/dddca7c759b07c6d0715fdf8923a717845680297))
* run projects on target provider plugins ([#48](https://github.com/blairham/kind-compose/issues/48)) ([1477604](https://github.com/blairham/kind-compose/commit/14776046b4a6158a468c5ba4e87583cd9d54b6ef))

## [0.5.0](https://github.com/blairham/kind-compose/compare/v0.4.0...v0.5.0) (2026-12-17)


### Added

* describe names the host cluster under a vcluster ([#35](https://github.com/blairham/kind-compose/issues/35)) ([5891949](https://github.com/blairham/kind-compose/commit/58919491fd1a4c8fec128c982322545605f1a2ae))

## [0.4.0](https://github.com/blairham/kind-compose/compare/v0.3.2...v0.4.0) (2026-12-17)


### Added

* isolation: vcluster runs a project in its own virtual cluster ([#31](https://github.com/blairham/kind-compose/issues/31)) ([8ce2628](https://github.com/blairham/kind-compose/commit/8ce262869fef314e02182d040877afc61d126ccd)), closes [#30](https://github.com/blairham/kind-compose/issues/30)
* **release:** host the homebrew bottles on GitHub Packages ([#28](https://github.com/blairham/kind-compose/issues/28)) ([fad1a02](https://github.com/blairham/kind-compose/commit/fad1a02c042186b716d314d11f91c75ba2e24598))

## [0.3.2](https://github.com/blairham/kind-compose/compare/v0.3.1...v0.3.2) (2026-12-16)


### Fixed

* -f works from a directory without a compose file ([#25](https://github.com/blairham/kind-compose/issues/25)) ([c17a5ea](https://github.com/blairham/kind-compose/commit/c17a5ea25d5d195e336c1ceb57e4ed3f34cd96b8))

## [0.3.1](https://github.com/blairham/kind-compose/compare/v0.3.0...v0.3.1) (2026-12-15)


### Fixed

* brew install links kcompose again ([#21](https://github.com/blairham/kind-compose/issues/21)) ([894cdc1](https://github.com/blairham/kind-compose/commit/894cdc1f4eebd07b4d069d785b99348aa0923572))

## [0.3.0](https://github.com/blairham/kind-compose/compare/v0.2.0...v0.3.0) (2026-12-15)


### Added

* describe prints the running project as JSON ([#17](https://github.com/blairham/kind-compose/issues/17)) ([69a3df7](https://github.com/blairham/kind-compose/commit/69a3df7107247d40b5fd463a0404059895134bde))


### Fixed

* down --rmi also removes images from a shared kind cluster's node ([#19](https://github.com/blairham/kind-compose/issues/19)) ([9489251](https://github.com/blairham/kind-compose/commit/9489251da80bf5b31e5b2d46048985f2296d0762))

## [0.2.0](https://github.com/blairham/kind-compose/compare/v0.1.0...v0.2.0) (2026-12-13)


### Added

* --dry-run, judged by the cluster's own API server ([#10](https://github.com/blairham/kind-compose/issues/10)) ([4e32dab](https://github.com/blairham/kind-compose/commit/4e32dab619b51f135232d4d1f634f73f5ebc7b44))
* GPU requests reach the scheduler ([#14](https://github.com/blairham/kind-compose/issues/14)) ([b252510](https://github.com/blairham/kind-compose/commit/b2525105e5a21c996bf357170cedc7d35ae7cf6b))
* long-running services on a remote cluster survive losing their node ([#13](https://github.com/blairham/kind-compose/issues/13)) ([c0ffe78](https://github.com/blairham/kind-compose/commit/c0ffe784f804f3748d839c3c869c726fbc25ad5f))
* placement constraints, and x-kind-compose for service accounts and tolerations ([#11](https://github.com/blairham/kind-compose/issues/11)) ([91a811d](https://github.com/blairham/kind-compose/commit/91a811dfa1b307d057f685407f2067afbff5a7a3))
* publish a remote project's ports through one cloud load balancer ([#12](https://github.com/blairham/kind-compose/issues/12)) ([3e9160d](https://github.com/blairham/kind-compose/commit/3e9160d6349db1c61d2fed0fe98f15a32a593442))
* run up on any cluster through a kube context, EKS included ([#7](https://github.com/blairham/kind-compose/issues/7)) ([06d8907](https://github.com/blairham/kind-compose/commit/06d8907e6d08363cabbe7caec933bc4afdcb90cc))
* services sharing a volume on a remote cluster share a node ([#15](https://github.com/blairham/kind-compose/issues/15)) ([05abcd9](https://github.com/blairham/kind-compose/commit/05abcd9d387666f6e0b3c4647e10cf37af52e783))


### Fixed

* never apply or delete external volumes, secrets and configs ([#9](https://github.com/blairham/kind-compose/issues/9)) ([ceef18d](https://github.com/blairham/kind-compose/commit/ceef18dd3995bba544dcd86691370b7fc03264ab))

## [0.1.0](https://github.com/blairham/kind-compose/compare/v0.0.0...v0.1.0) (2026-12-12)


### Added

* shared kind clusters, created when missing ([#5](https://github.com/blairham/kind-compose/issues/5)) ([245d639](https://github.com/blairham/kind-compose/commit/245d63941caac30c383d7a47e1b60834066010a5))

## [0.0.0](https://github.com/blairham/kind-compose/releases/tag/v0.0.0) (2026-12-12)


### Added

* run docker-compose projects on Kubernetes ([bfe5b5f](https://github.com/blairham/kind-compose/commit/bfe5b5feebcad5ef0c6778d2033959af353bbbe2))


### Fixed

* config and convert work without a container runtime ([#2](https://github.com/blairham/kind-compose/issues/2)) ([5656788](https://github.com/blairham/kind-compose/commit/5656788abc40632bd53a38c1788a82dc1e112ad9))
