# How comparable products split Community and Enterprise licences

Research for [issue 22](https://github.com/calinbogdan/runintosh/issues/22). Sources read on 31 December 2026. This reports facts and trade-offs. The decision belongs to a later ticket, and nothing here is legal advice: points marked **[lawyer]** need one.

## Short answer

- **The usual shape is one public repo, a free core, and an `ee/` directory under a proprietary licence.** GitLab, PostHog, Langfuse and Fleet do this with an MIT core, Coder with an AGPL core, n8n with a source-available core. Grafana keeps its paid code out of the public repo. Sentry sells no separate edition.
- **The Enterprise licence text does most of the protecting.** Key checks sit in public source, so they can be patched out. They range from a prefix check (Langfuse) to signed tokens checked offline (Coder, Fleet) to a licence server (n8n).
- **No open source licence stops resale.** Apache-2.0 allows it freely. AGPL-3.0 allows it, but a host who modifies the code must offer users the source. FSL, ELv2 and n8n's licence restrict it, and aren't open source.
- **An Apache-2.0 node can share a repo with any of these**, if the node and orchestrator stay separate programs and the code they share is Apache-2.0.
- **Contributor terms come first.** Selling an Enterprise edition built on an AGPL core needs rights to every contribution in that core. The products here that sell such a build use a contributor licence agreement (CLA).

**Recommendation to test in the decision ticket:** AGPL-3.0 for the Community orchestrator, a proprietary `ee/` directory, Apache-2.0 for the node and shared protocol, and a CLA from the first outside contribution. Choose FSL instead if blocking resale matters more than being open source or avoiding "source-available" objections. See [Recommendation](#recommendation).

## The products

### Licences and where the paid code lives

| Product | Free part | Paid part | Paid code in the public repo? |
|---|---|---|---|
| GitLab | MIT ([LICENSE][gl-lic]) | Proprietary EE licence ([ee/LICENSE][gl-ee]) | Yes, in `ee/`. |
| PostHog | MIT ([LICENSE][ph-lic]) | Proprietary ([ee/LICENSE][ph-ee]) | Yes, in `ee/`. A separate [posthog-foss][ph-foss] repo has it [removed][ph-readme]. |
| Langfuse | MIT ([LICENSE][lf-lic]) | Proprietary, per the same file | Yes, in several `ee/` directories |
| Fleet | MIT ([LICENSE][fl-lic]) | Proprietary ([ee/LICENSE][fl-ee]) | Yes, in `ee/` |
| Coder | AGPL-3.0 ([LICENSE][co-lic]) | Proprietary ([LICENSE.enterprise][co-ee]) | Yes, in `enterprise/` |
| n8n | Sustainable Use License, source-available ([LICENSE.md][n8-lic]) | Proprietary ([LICENSE_EE.md][n8-ee]) | Yes, in files or directories with `.ee` in the name |
| Grafana | AGPL-3.0, with some directories Apache-2.0 ([LICENSING.md][gr-lic]) | Proprietary | No. The public repo has [build hooks][gr-ext]; the paid build is a [separate download][gr-key]. |
| Sentry | FSL-1.1, becoming Apache-2.0 after two years ([LICENSE.md][se-lic]) | None: [no open-core model][se-open] | Not applicable. Some AI features are [closed source and absent from self-hosted][se-self]. |
| Cal.com | Cal.diy, MIT ([LICENSE][cal-lic]) | Closed source since April 2026 | No longer. See [licence changes](#licence-changes-and-why). |
| Tart and Orchard | FSL-1.1, becoming Apache-2.0 after two years ([Tart][ta-lic], [Orchard][or-lic]) | None now | Not applicable |

The GitLab, PostHog, Fleet and n8n Enterprise licences are close to the same text. They allow production use only with a paid subscription, allow modification for development and testing, and forbid redistribution and sale. Coder's differs: it also forbids bypassing the licence key.

Two of these are especially close to runintosh:

- **Fleet** manages a customer's computers from a server, in one public repo. Its on-device agent has [its own MIT licence][fl-orbit] beside the server and `ee/`.
- **Orchard** coordinates [Tart virtual machines across a cluster of Apple silicon Macs][ta-2023].

### How the paid licence is enforced

| Product | Mechanism | When it lapses |
|---|---|---|
| GitLab | [Activation code online, or a licence file offline][gl-act]. The app [loads a public key][gl-key] to read the licence. An unlicensed EE install [runs as Free][gl-act]. | The instance becomes [read-only][gl-exp] until renewed, or until the expired licence is removed |
| Grafana | A token tied to the instance's URL, [renewed every 24 hours by default][gr-key]; offline instances must contact Grafana | [Most of Grafana keeps working][gr-key]; some paid features stop or are reduced |
| n8n | [Activation key checked with a licence server][n8-key]; a certificate for air-gapped installs | Not confirmed |
| Coder | [Signed token checked locally][co-key], with no outbound connection | Not confirmed |
| Fleet | [Signed token checked against a public key in the source][fl-key] | The loader [accepts an expired token][fl-key]; what happens next was not traced |
| Langfuse | An environment variable. The plan lookup [checks only the key's prefix][lf-key]. | Nothing in that lookup expires. Enterprise [sends limited telemetry for licence compliance][lf-doc]. |
| Cal.com, before the change | [Key sent to a Cal.com service][cal-key] | Not confirmed |
| PostHog | [Licence records with an expiry date][ph-key] remain in the code, but self-hosted licences are [no longer sold][ph-2023] | Not applicable |
| Sentry | None found; there is no paid self-hosted edition | Not applicable |

### Which features are paid

| Product | Paid for self-hosting |
|---|---|
| GitLab | Decided by [who the likely buyer is][gl-stew]: features for individual contributors are open source, the rest are paid. For example, enforcing compliance policies is in the [Ultimate tier][gl-feat]. |
| Grafana | [SAML, team sync, role-based access, data source permissions, auditing, reporting, branding and premium data sources][gr-ent] |
| n8n | [Single sign-on, sharing, team projects, environments, external secrets, log streaming, Git version control and multi-main mode][n8-ed]. Three small features are free in return for registering an email address. |
| Coder | [Audit logging, high availability, quotas, group and role sync, multi-organisation access control][co-price]. Basic OpenID Connect sign-in is free. |
| Fleet | [Zero-touch setup, disk encryption, OS updates, self-service][fl-price], at $7 per host per month |
| Langfuse | [Audit logs, SCIM, project-level roles, retention policies, data masking][lf-doc]. [Regular single sign-on is free][lf-2025]. |
| Cal.com | Removed from the free edition: [teams, organisations, workflows, SAML, insights, routing forms, booking audit][cal-tech] |

Audit logs, finer roles and directory sync are the most common paid features. Basic single sign-on is split: free at Coder and Langfuse, paid at n8n.

What they count also varies: [user seats at GitLab][gl-ee], [recently active users at Coder][co-key], [hosts at Fleet][fl-ee].

GitLab also makes a public promise that may be worth copying: [an open source feature won't move to a paid tier][gl-stew].

### Contributor terms

| Product | Terms |
|---|---|
| GitLab | [Split by directory][gl-con]: a CLA for `ee/`, and the Developer Certificate of Origin (DCO) elsewhere |
| Grafana | [CLA based on Apache's][gr-cla], updated with the AGPL move and described as covering [the right to relicense][gr-2021] |
| Coder | [CLA][co-cla] allowing any licence, including proprietary |
| n8n | [One-sentence CLA][n8-cla]: n8n may license contributions on any terms |
| Langfuse | [CLA][lf-con], checked by a bot |
| Sentry | [Text in the pull request template][se-pr] letting Sentry use contributions "under Sentry's choice of terms" |
| Cal.com, before the change | A CLA bot commented on [an outside pull request][cal-pr]. The current Cal.diy terms were not confirmed. |
| PostHog, Fleet | No CLA found. Not proof that none exists. |

The DCO only has contributors certify that they [may submit the work under the project's licence][dco]. It gives the project no extra right to relicense. That works for GitLab because its core is MIT, which already allows use inside a proprietary product. It would not do the same job for an AGPL or FSL core. **[lawyer]**

Without any stated terms, GitHub's default applies: contributions come in [under the repo's own licence][gh-tos].

## Licence changes and why

| Product | Change | Stated reason |
|---|---|---|
| **Cal.com**, April 2026 | AGPL-3.0 plus a [commercial `ee/`][cal-old] became a private codebase, with a reduced MIT edition, Cal.diy | [AI makes it easier to find vulnerabilities in public code][cal-why]. Self-hosted Enterprise customers get [access to the private repo][cal-64]. |
| **Tart**, 2023 | [AGPL-3.0 to a source-available licence][ta-2023] with paid tiers above 100 CPU cores | Few outside contributions, a need for revenue, and [many organisations' policies against AGPL][ta-2023] |
| **Tart and Orchard**, June 2026 | [Relicensed to FSL][or-commit] | The company was [joining OpenAI and stopped charging][cirrus] |
| **Grafana**, 2021 | [Apache-2.0 to AGPL-3.0][gr-2021]; plugins, agents and some libraries stayed Apache-2.0 | Balancing community with revenue, while staying open source |
| **Sentry**, 2019 and 2023 | [BSD to the Business Source License][se-2019], then [to FSL][se-2023] | Funded companies copying Sentry to compete. FSL then fixed the BSL's length and its variable terms. |
| **n8n**, 2022 | [Apache-2.0 with Commons Clause to its own licence][n8-doc] | The old wording was unclear and blocked paid consulting |
| **Langfuse**, 2025 | [Moved paid product features to MIT][lf-2025], keeping only enterprise security features paid | Trust, adoption and feedback |
| **PostHog**, 2023 | Licence unchanged, but it [stopped selling self-hosted licences][ph-2023] | Supporting 3.5% of users took an outsized share of a small team's time |
| **Elastic**, 2024 and **Redis**, 2025 | Each [added AGPL][elastic] as [an option][redis] after source-available licences | Being open source again. Both said the earlier change had pushed cloud providers onto their own forks. |

Three lessons:

1. Moving **from permissive to restrictive** is possible, but old versions stay free. Apache-2.0 grants are [perpetual and irrevocable][apache].
2. AGPL can cost adoption. Tart's makers said so directly. Grafana [expected no problem][gr-qa], and offers a free proprietary build to companies that can't use AGPL.
3. Paid self-hosting has a support cost that licensing doesn't solve. PostHog left it for that reason.

## Candidates for the Community edition

| | Apache-2.0 | AGPL-3.0 | FSL-1.1 | FCL-1.0 | ELv2 | n8n's SUL |
|---|---|---|---|---|---|---|
| Open source | Yes | [Yes][osi-agpl] | No; each version becomes Apache-2.0 or MIT after [two years][fsl] | No; same two-year conversion | No | [No][n8-doc] |
| Company runs it internally | Yes | Yes | [Yes][se-lic] | [Yes][fcl-text] | Yes | [Yes][n8-lic] |
| Someone resells it as a service | Yes, even with closed changes | Yes, but modified versions must [offer source to their users][agpl] | [No, if it competes][se-lic] | [No, if it competes][fcl-text] | [No][elv2] | [No][n8-lic] |
| Protects key-gated features itself | No | No | [No][fcl] | [Yes][fcl-text] | [Yes][elv2] | No |
| Needs a separate Enterprise licence | Yes | Yes | [Yes][fcl] | No | No | Yes; n8n uses one |

The Business Source License is left out of the table because its terms [vary by project][se-2023]. Sentry left it partly because compliance teams must review each case.

### Resale

- **Apache-2.0** gives no protection beyond the name: it [grants no trademark rights][apache].
- **AGPL-3.0** discourages closed forks, not hosting. Its network clause applies [when you modify the program][agpl], so an unmodified copy can be hosted without triggering it. Under any licence, a reseller couldn't use the Enterprise code.
- **FSL** blocks a commercial product or service that substitutes for the software or offers substantially similar functionality. It [allows professional services for licensees][se-lic]. Whether a consultancy running the orchestrator for one client competes is a question for a lawyer. **[lawyer]**

### How companies receive it

- **Apache-2.0** raises the fewest questions.
- **AGPL-3.0** is banned at some companies. Google's policy says it [must not be used][google], and that employees may not install AGPL programs without explicit authorisation. Selling a commercial licence, or offering a free proprietary build as Grafana does, is a way round.
- **FSL** is pitched at [organisations where AGPL is outside policy][fsl], though that claim comes from its authors. A company that accepts only open source licences would reject it, and the project could not call itself open source.
- The Apache Software Foundation's own projects may include [none of AGPL, BSL or FSL][asf]. This governs what its projects ship, not what companies may run.
- **Homebrew:** its main repository accepts only [open source licences][brew]. An FSL program can still ship from its own tap, [as Tart does][ta-readme]. The node stays Apache-2.0, so this affects only an orchestrator distributed through Homebrew.

### Combining with an Apache-2.0 node in one repo

- **Mixed licences in one repo are normal.** Grafana marks [Apache-2.0 directories inside an AGPL repo][gr-lic]. Fleet and GitLab mark proprietary ones inside an MIT repo.
- **Apache-2.0 code can go into an AGPL-3.0 program, but not the reverse.** The Apache Foundation says [GPLv3 software can't be included in Apache projects][asf-gpl], and AGPL-3.0 is [GPLv3 plus the network clause][fsf-list]. So a shared protocol or client package must be Apache-2.0, and the node must never import orchestrator code.
- **Talking over a network normally keeps programs separate.** The Free Software Foundation says programs communicating by [sockets are normally separate][fsf-faq], while modules in one executable are combined. It adds that very close data exchange could change that, and that courts decide. **[lawyer]**
- **FSL has the same one-way rule in practice.** Its terms apply to [all copies, modifications and derivatives][se-lic], so orchestrator code copied into the node would bring FSL terms with it.
- **A single binary holding both would blur the line.** Building the node and orchestrator as separate programs avoids the question.

### Combining with an Enterprise edition

- The copyright holder isn't bound by its own AGPL grant, and [may release the same code under other licences][fsf-faq]. Coder ships this way.
- That stops being simple once someone else's AGPL contribution is in the core, which is what a CLA solves. **[lawyer]**
- The same applies to dependencies: a third-party AGPL library couldn't go into the Enterprise or managed builds on proprietary terms.

## What this means for runintosh

- The repo is Apache-2.0 today, and GitHub lists [one contributor][contrib]. Choosing the orchestrator's licence before its code is published avoids any relicensing.
- The repo's licence file covers everything by default. A new orchestrator directory needs its own licence file, and the root should say which directory is under which licence.
- There are no stated contributor terms yet.
- Air-gapped or firewalled customers are plausible for a self-hosted product. A signed licence checked offline needs no licence server, which also means one less service to run.
- Lapse behaviour matters more here than in most products. A read-only orchestrator, as at GitLab, would stop customers managing their own Macs. Falling back to Community features is gentler.

## Recommendation

**Lead option: AGPL-3.0 Community, proprietary `ee/`, Apache-2.0 node and protocol, CLA.** Coder is the nearest precedent: a self-hosted control plane with an AGPL core, an `enterprise/` directory, offline signed licences and a CLA. It keeps the Community edition open source, and a rival hosting a modified version must offer its users the source. The costs are a blanket ban at some companies, a CLA for contributors, and no bar on hosting an unmodified copy.

**Choose FSL-1.1 (Apache-2.0 after two years) with a proprietary `ee/` if** blocking a competing hosted service is a requirement, or early customers refuse AGPL. The cost is losing the "open source" label. Tart and Orchard, the nearest products technically, now use it.

**Choose Apache-2.0 with a proprietary `ee/` if** adoption matters most and the managed service can win on convenience. It is the simplest option for contributors and buyers, and hands a rival the whole Community edition.

FCL and ELv2 would remove the need for an `ee/` directory, since one licence covers both editions. They are less widely used among the products here: none of them uses either.

## Not confirmed

- Lapse behaviour at n8n, Coder, Fleet and the old Cal.com.
- Contributor terms at PostHog, Fleet and Cal.diy.
- What PostHog's self-hosted build includes. One page calls it [the same exact product][ph-self] as its cloud; [another][ph-disc] lists many missing features.
- Cal.com's stated reason for closing its code is its own account. No independent check was made.
- How common AGPL bans are. Google's policy and Tart's account are two data points, not a survey.
- The Free Software Foundation's site refused direct requests, so its two pages were read from Internet Archive copies captured on 24 December 2026.

## For a lawyer

1. Whether the chosen node and orchestrator design keeps them separate works under AGPL-3.0.
2. The CLA text, and whether it covers proprietary and future licences.
3. The Enterprise licence text. The GitLab-style wording is widely reused, but was not written for this product.
4. Where FSL's "Competing Use" falls for consultancies and managed service providers.
5. Trademark protection for the name, which is the only brake on resale under Apache-2.0.

[gl-lic]: https://gitlab.com/gitlab-org/gitlab/-/raw/master/LICENSE
[gl-ee]: https://gitlab.com/gitlab-org/gitlab/-/raw/master/ee/LICENSE
[gl-act]: https://docs.gitlab.com/administration/license/
[gl-exp]: https://docs.gitlab.com/administration/license_file/
[gl-key]: https://gitlab.com/gitlab-org/gitlab/-/raw/master/config/initializers/0_license.rb
[gl-stew]: https://handbook.gitlab.com/handbook/company/stewardship/
[gl-feat]: https://about.gitlab.com/pricing/feature-comparison/
[gl-con]: https://gitlab.com/gitlab-org/gitlab/-/raw/master/CONTRIBUTING.md
[ph-lic]: https://github.com/PostHog/posthog/blob/master/LICENSE
[ph-ee]: https://github.com/PostHog/posthog/blob/master/ee/LICENSE
[ph-foss]: https://github.com/PostHog/posthog-foss
[ph-readme]: https://github.com/PostHog/posthog/blob/master/README.md#open-source-vs-paid
[ph-key]: https://github.com/PostHog/posthog/blob/master/ee/models/license.py
[ph-2023]: https://posthog.com/blog/sunsetting-helm-support-posthog
[ph-self]: https://posthog.com/docs/self-host
[ph-disc]: https://posthog.com/docs/self-host/open-source/disclaimer
[lf-lic]: https://github.com/langfuse/langfuse/blob/main/LICENSE
[lf-key]: https://github.com/langfuse/langfuse/blob/main/packages/shared/src/server/entitlements/getPlan.ts
[lf-doc]: https://langfuse.com/self-hosting/license-key
[lf-2025]: https://langfuse.com/blog/2025-06-04-open-sourcing-langfuse-product
[lf-con]: https://github.com/langfuse/langfuse/blob/main/CONTRIBUTING.md
[fl-lic]: https://github.com/fleetdm/fleet/blob/main/LICENSE
[fl-ee]: https://github.com/fleetdm/fleet/blob/main/ee/LICENSE
[fl-orbit]: https://github.com/fleetdm/fleet/blob/main/orbit/LICENSE
[fl-key]: https://github.com/fleetdm/fleet/blob/main/ee/server/licensing/licensing.go
[fl-price]: https://fleetdm.com/pricing
[co-lic]: https://github.com/coder/coder/blob/main/LICENSE
[co-ee]: https://github.com/coder/coder/blob/main/LICENSE.enterprise
[co-key]: https://coder.com/docs/install/prepare/licensing
[co-price]: https://coder.com/pricing
[co-cla]: https://github.com/coder/cla/blob/main/README.md
[n8-lic]: https://github.com/n8n-io/n8n/blob/master/LICENSE.md
[n8-ee]: https://github.com/n8n-io/n8n/blob/master/LICENSE_EE.md
[n8-key]: https://docs.n8n.io/deploy/host-n8n/configure-n8n/manage-your-license
[n8-ed]: https://docs.n8n.io/deploy/host-n8n/community-edition-features
[n8-cla]: https://github.com/n8n-io/n8n/blob/master/CONTRIBUTOR_LICENSE_AGREEMENT.md
[n8-doc]: https://docs.n8n.io/n8n-community-license
[gr-lic]: https://github.com/grafana/grafana/blob/main/LICENSING.md
[gr-ext]: https://github.com/grafana/grafana/blob/main/pkg/extensions/main.go
[gr-key]: https://grafana.com/docs/grafana/latest/administration/enterprise-licensing/
[gr-ent]: https://grafana.com/docs/grafana/latest/introduction/grafana-enterprise/
[gr-cla]: https://grafana.com/docs/grafana/latest/developer-resources/contribute/cla/
[gr-2021]: https://grafana.com/blog/grafana-loki-tempo-relicensing-to-agplv3/
[gr-qa]: https://grafana.com/blog/qa-with-our-ceo-on-relicensing/
[se-lic]: https://github.com/getsentry/sentry/blob/master/LICENSE.md
[se-open]: https://open.sentry.io/licensing/
[se-self]: https://develop.sentry.dev/self-hosted/
[se-pr]: https://github.com/getsentry/sentry/blob/master/.github/PULL_REQUEST_TEMPLATE.md
[se-2019]: https://blog.sentry.io/relicensing-sentry/
[se-2023]: https://blog.sentry.io/introducing-the-functional-source-license-freedom-without-free-riding/
[cal-lic]: https://github.com/calcom/cal.diy/blob/main/LICENSE
[cal-old]: https://github.com/calcom/cal.diy/blob/v6.2.0/packages/features/ee/LICENSE
[cal-key]: https://github.com/calcom/cal.diy/blob/v6.2.0/packages/features/ee/common/server/LicenseKeyService.ts
[cal-pr]: https://github.com/calcom/cal.diy/pull/28647
[cal-why]: https://cal.com/blog/cal-com-goes-closed-source-why
[cal-tech]: https://cal.com/blog/cal-diy-open-source-to-closed-source
[cal-64]: https://cal.com/blog/calcom-v6-4
[ta-lic]: https://github.com/openai/tart/blob/main/LICENSE
[ta-readme]: https://github.com/openai/tart/blob/main/README.md
[or-lic]: https://github.com/openai/orchard/blob/main/LICENSE
[or-commit]: https://github.com/openai/orchard/commit/b89876939
[ta-2023]: https://tart.run/blog/2023/02/11/changing-tart-license/
[cirrus]: https://cirruslabs.org/
[elastic]: https://www.elastic.co/blog/elasticsearch-is-open-source-again
[redis]: https://redis.io/blog/agplv3/
[dco]: https://developercertificate.org/
[gh-tos]: https://docs.github.com/en/site-policy/github-terms/github-terms-of-service#6-contributions-under-repository-license
[apache]: https://www.apache.org/licenses/LICENSE-2.0.txt
[agpl]: https://github.com/spdx/license-list-data/blob/main/text/AGPL-3.0-only.txt
[osi-agpl]: https://opensource.org/license/agpl-3-0
[fsl]: https://fsl.software/
[fcl]: https://fcl.dev/
[fcl-text]: https://github.com/keygen-sh/keygen-api/blob/master/LICENSE.md
[elv2]: https://www.elastic.co/licensing/elastic-license
[google]: https://opensource.google/documentation/reference/using/agpl-policy
[asf]: https://www.apache.org/legal/resolved.html
[asf-gpl]: https://www.apache.org/licenses/GPL-compatibility.html
[fsf-list]: https://web.archive.org/web/20261224061503/https://www.gnu.org/licenses/license-list.html
[fsf-faq]: https://web.archive.org/web/20261224061503/https://www.gnu.org/licenses/gpl-faq.html
[brew]: https://docs.brew.sh/Acceptable-Formulae
[contrib]: https://github.com/calinbogdan/runintosh/graphs/contributors
