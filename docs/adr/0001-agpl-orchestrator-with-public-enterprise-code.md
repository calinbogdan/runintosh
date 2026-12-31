# License the orchestrator under AGPL-3.0, with Enterprise code public in `ee/`

The orchestrator is AGPL-3.0, except `orchestrator/ee/`, which has a proprietary Enterprise licence. All of it is public in this repo from the first commit, while the CLI and the contract stay Apache-2.0. We want Community to be open source, because people trust it to manage their Macs, and we want to sell Enterprise from the same codebase and container image. Stopping others from hosting it is a preference, not a requirement.

## Considered options

- **MIT or Apache-2.0:** simplest for contributors and companies, but a rival could host a modified orchestrator without sharing the changes.
- **FSL-1.1:** blocks competing services for two years, but isn't open source.
- **Closed orchestrator, public node:** no contributor agreement and nothing for rivals to copy, but no open source Community edition.
- **Enterprise code in a private repo:** hides that code, but needs a second build and release process.

## Consequences

- Orchestrator contributions need a contributor licence agreement, because we also sell that code under the Enterprise licence. None are merged until a lawyer has checked the agreement.
- The node must never import orchestrator code. Anything they share is Apache-2.0.
- The orchestrator must build, run and pass its tests with `ee/` deleted.
- Anyone can read the licence check and patch it out, so the Enterprise licence text does most of the protecting.
- Some companies ban AGPL software. They can buy Enterprise, whose licence covers the whole orchestrator.

The full decision, including which features are Enterprise, is in [Licence boundary and contributor terms](https://github.com/calinbogdan/runintosh/issues/25).
