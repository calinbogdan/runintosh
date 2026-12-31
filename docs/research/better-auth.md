# Better Auth for organisations, single sign-on and self-hosting

Research for [issue 21](https://github.com/calinbogdan/runintosh/issues/21), checked on 2026-12-31 against Better Auth **1.7.32**, the latest stable release (23 December 2026; [releases](https://github.com/better-auth/better-auth/releases)). It reports facts and trade-offs; the decision belongs to a later ticket.

## Answer in brief

Better Auth's MIT-licensed packages cover organisations, members, invitations, roles, GitHub login, SAML, OIDC, SCIM and machine credentials. They run on ordinary Postgres with no hosted service.

The exception is **audit logs**: the ready-made feature is a paid hosted service, so a self-hosted orchestrator needs its own. The ready-made customer setup screens for SSO and SCIM are hosted too.

SSO and SCIM are usable but young, with several serious security fixes in 2026. Shipping them commits us to prompt upgrades, including on customers' servers.

## What is provided

| Need | Status | Where | Maturity |
| --- | --- | --- | --- |
| Organisations, members, invitations, roles | Plugin, free | `better-auth` | Established; two invitation advisories in 2026 |
| GitHub login | Built in, free | `better-auth` | Established; github.com only |
| OIDC and SAML single sign-on | Plugin, free | `@better-auth/sso` | On npm since June 2025; five advisories in 2026 |
| SSO setup screens for customers | Paid, hosted | Better Auth Infrastructure | Can be built ourselves on the free plugin |
| SCIM | Plugin, free | `@better-auth/scim` | On npm since November 2025; rebuilt in August 2026 |
| SCIM setup screens for customers | Paid, hosted | Better Auth Infrastructure | Can be built ourselves on the free plugin |
| Audit logs | Hosted, limited free tier | Better Auth Infrastructure | **No self-hosted version found** |
| API keys, including organisation-owned | Plugin, free | `@better-auth/api-key` | Separate package since February 2026 |
| OAuth client credentials for machines | Plugin, free | `@better-auth/oauth-provider` | On npm since December 2025 |
| Device approval in a browser | Plugin, free | `better-auth` | Two advisories in 2026 |

Package dates come from the npm registry ([sso](https://registry.npmjs.org/@better-auth/sso), [scim](https://registry.npmjs.org/@better-auth/scim), [api-key](https://registry.npmjs.org/@better-auth/api-key), [oauth-provider](https://registry.npmjs.org/@better-auth/oauth-provider)); advisories from the [advisory list](https://github.com/better-auth/better-auth/security/advisories). "Established" is a judgement, not a claim the project makes.

## Organisations, members, invitations and roles

- The default roles are `owner`, `admin` and `member`. A user can hold several, and custom roles and permissions can be defined in code. ([access control](https://better-auth.com/docs/plugins/organization#access-control))
- Organisations can optionally create roles at runtime, and can contain teams. ([dynamic roles](https://better-auth.com/docs/plugins/organization#dynamic-access-control), [teams](https://better-auth.com/docs/plugins/organization#teams))
- We supply the function that sends invitation email, so each self-hosted customer needs a mail server or another way to deliver links. Invitations last 48 hours by default. ([invitations](https://better-auth.com/docs/plugins/organization#invitations), [options](https://better-auth.com/docs/plugins/organization#options))
- An organisation is limited to 100 members by default; this is configurable. ([options](https://better-auth.com/docs/plugins/organization#options))
- Accepting an invitation needs a session whose email matches, but not always a *verified* email. `requireEmailVerificationOnInvitation: true` closes that gap. ([docs](https://better-auth.com/docs/plugins/organization#email-verification-requirement), [advisory](https://github.com/better-auth/better-auth/security/advisories/GHSA-fmh4-wcc4-5jm3))

## GitHub login

- It works with a GitHub OAuth app or a GitHub App. A GitHub App also needs read access to email addresses. ([docs](https://better-auth.com/docs/authentication/github))
- By default it asks for `read:user` and `user:email`. That identifies a person; it does not import GitHub organisations, teams or repo permissions. ([source](https://github.com/better-auth/better-auth/blob/main/packages/core/src/social-providers/github.ts))
- The addresses are fixed to `github.com` and `api.github.com`, so the built-in provider does not support GitHub Enterprise Server (same source). The [generic OAuth plugin](https://better-auth.com/docs/plugins/generic-oauth) is a likely route, untested here.
- Each self-hosted orchestrator has its own address. With GitHub login it would normally need its own GitHub app, because the callback URL is configured there. This is an inference from the setup steps.

## Single sign-on

- One plugin covers OIDC and SAML 2.0. Connections are stored in the database, can be added at runtime, and can belong to an organisation. ([SSO](https://better-auth.com/docs/plugins/sso))
- Signing in through an organisation's connection adds the person as a member; a callback can choose `member` or `admin`. ([provisioning](https://better-auth.com/docs/plugins/sso/provisioning#organization-provisioning))
- SAML covers sign-in started from either side, single logout, encrypted assertions and replay protection. ([SAML](https://better-auth.com/docs/plugins/sso/saml), [security checks](https://better-auth.com/docs/plugins/sso/saml-security))
- **The defaults are too open for a multi-tenant service.** Any signed-in user can register up to 10 connections. Without domain verification, a connection can sign users in for domains its owner doesn't control. Restrict `providersLimit` and enable DNS domain verification. ([registration](https://better-auth.com/docs/plugins/sso#register-a-provider), [domain verification](https://better-auth.com/docs/plugins/sso/domain-verification))
- OIDC client secrets, and SAML private keys kept in a connection, are stored **unencrypted** in the database. Defining a connection in code instead keeps its SAML keys out of the database. ([schema](https://better-auth.com/docs/plugins/sso/reference#schema), [SAML keys](https://better-auth.com/docs/plugins/sso/saml#encrypted-assertions))
- Deleting a connection does not end the sessions it started or remove the memberships it created. ([managing providers](https://better-auth.com/docs/plugins/sso#manage-providers))
- I found no documented setting that makes SSO compulsory for one organisation. Assume we would enforce that ourselves.

## SCIM

- The plugin supports users, groups, and mapping groups to roles. It needs a database driver with interactive transactions. ([SCIM](https://better-auth.com/docs/plugins/scim), [groups](https://better-auth.com/docs/plugins/scim/groups-and-roles))
- It does **not** change organisation membership by itself. We write the callback that turns directory users and groups into members and roles. The hosted product includes this step. ([groups](https://better-auth.com/docs/plugins/scim/groups-and-roles), [managed directory sync](https://better-auth.com/docs/infrastructure/plugins/dashboard#managed-directory-sync))
- Deactivating someone ends their sessions but does not stop a new sign-in. Our code must block that. ([activation and deletion](https://better-auth.com/docs/plugins/scim#handle-activation-and-deletion))
- Per-customer connections and tokens can be created at runtime through server-only functions; we supply the screens and permission checks. ([managed connections](https://better-auth.com/docs/plugins/scim/reference#managed-connection-catalog))
- Limits include no nested groups, no bulk requests, no custom schema extensions, and 1,000 members per group. ([unsupported features](https://better-auth.com/docs/plugins/scim/reference#unsupported-features), [groups](https://better-auth.com/docs/plugins/scim/groups-and-roles))
- Version 1.7 rebuilt the plugin. Upgrading from 1.6 needs a maintenance window and full reprovisioning, a sign of how settled it is. ([upgrade guide](https://better-auth.com/docs/guides/1-7-upgrade-guide#scim-requires-full-reprovisioning))
- An open issue reports that parallel changes to one group can lose memberships. ([issue 13482](https://github.com/better-auth/better-auth/issues/13482))

## Audit logs

- Audit logs come from the `dash()` plugin in `@better-auth/infra`, which needs an account and API key for Better Auth Infrastructure. ([audit logs](https://better-auth.com/docs/infrastructure/plugins/audit-logs), [setup](https://better-auth.com/docs/infrastructure/getting-started))
- The package itself is MIT, but it is a client for that service. ([npm](https://registry.npmjs.org/@better-auth/infra))
- Its listed events cover authentication and organisations. Remote runner actions are not among them, so we would need our own record of those anyway. ([events](https://better-auth.com/docs/infrastructure/plugins/audit-logs#tracked-events))
- Better Auth provides hooks for organisation, member and invitation changes, which could feed our own audit table. ([organisation hooks](https://better-auth.com/docs/plugins/organization#organization-hooks), [database hooks](https://better-auth.com/docs/concepts/database#database-hooks))

## Credentials for nodes

Better Auth has no concept of a node. These are the available parts:

| Option | For | Against |
| --- | --- | --- |
| **Organisation-owned API key per node** | Simple; stored hashed; supports expiry, permissions and metadata; not tied to one person's account | A long-lived secret on a Mac whose jobs run as the same user |
| **OAuth client per node** | Short-lived tokens; the node can prove itself with a private key, so the server holds only the public key | More to set up and maintain; a self-contained token stays valid until it expires |
| **Device approval** | Good for *joining*: show a code, approve it in a browser | Alone, it returns a *person's* session, too much power to leave on a node |
| **Agent Auth plugin** | Scoped, short-lived tokens | For AI agents, and documented as [not yet stable](https://better-auth.com/docs/plugins/agent-auth) |

Sources: [organisation-owned keys](https://better-auth.com/docs/plugins/api-key/advanced#organization-owned-api-keys), [key schema](https://better-auth.com/docs/plugins/api-key/reference#schema), [OAuth clients](https://better-auth.com/docs/plugins/oauth-provider/clients), [OAuth tokens](https://better-auth.com/docs/plugins/oauth-provider/tokens), [device approval](https://better-auth.com/docs/plugins/device-authorization).

- **API keys allow only 10 checks per 24 hours by default.** A node that checks in regularly would soon be locked out, so change or disable this limit. ([source](https://github.com/better-auth/better-auth/blob/main/packages/api-key/src/index.ts); confirmed in the test below)
- By default only organisation owners can manage organisation-owned keys; other roles need explicit permission. ([docs](https://better-auth.com/docs/plugins/api-key/advanced#access-control--permissions))
- Neither option hides a node's credential from jobs, because they run as the same macOS user. Limiting what each credential can do matters more than its format. This is an inference from the project's own constraints.

A reasonable starting point for the later decision: approve joining in a browser, then issue one narrowly scoped, revocable credential per node.

## Licence and ownership

- The framework and the plugins above are MIT. ([licence](https://github.com/better-auth/better-auth/blob/main/LICENSE.md)) MIT allows use in commercial and closed-source products if its notice is kept, so it does not restrict our Community and Enterprise split.
- Vercel announced it was acquiring Better Auth on 7 July 2026. It says the library "remains free and open source under MIT" and "runs anywhere". ([Vercel](https://vercel.com/blog/vercel-acquires-better-auth), [Better Auth](https://better-auth.com/blog/better-auth-joins-vercel))
- Neither announcement commits to the future of the paid Infrastructure service. It is still documented and on sale.

## Postgres: Neon and ordinary

- Ordinary Postgres works through the standard `pg` driver, with schema creation and migration supported. ([Postgres](https://better-auth.com/docs/adapters/postgresql))
- The same `pg` code can connect to Neon with a different connection string, which best fits our one-codebase rule. This is an inference; I did not test against Neon.
- Avoid Neon's HTTP driver here: it has no interactive transactions, which SCIM requires. Neon's WebSocket `Pool` does. ([Neon driver](https://neon.com/docs/serverless/serverless-driver), [SCIM setup](https://better-auth.com/docs/plugins/scim#installation))
- Neon says to run migrations over a direct connection, not a pooled one. Its pooled connections also don't support session-level `SET`, including for `search_path`. ([pooling](https://neon.com/docs/connect/connection-pooling))
- Passing a `pg` pool directly turns transactions on. The Drizzle adapter leaves them **off** unless `transaction: true` is set. ([pool source](https://github.com/better-auth/better-auth/blob/main/packages/kysely-adapter/src/dialect.ts), [Drizzle source](https://github.com/better-auth/better-auth/blob/main/packages/drizzle-adapter/src/drizzle-adapter.ts))

## Vercel and containers

- Better Auth is a library inside our app, not a separate server. It runs wherever the app does; Next.js, for example, documents [Docker self-hosting](https://nextjs.org/docs/app/guides/self-hosting). Better Auth has no container guide that I could find.
- Rate-limit counts live in memory by default, which the docs say is unsuitable for serverless. Use the database, which works for both ways of running. ([rate limits](https://better-auth.com/docs/concepts/rate-limit#storage))
- Behind a customer's proxy, we must configure which address header to trust. Otherwise callers can fake their address or share one limit. ([IP addresses](https://better-auth.com/docs/concepts/rate-limit#connecting-ip-address))
- The public address can be set per install or checked against an allowed list, which also covers Vercel preview addresses. ([base URL](https://better-auth.com/docs/guides/dynamic-base-url))

## What ties it to a hosted service

Only optional parts:

- **Better Auth Infrastructure:** dashboard, audit logs, abuse protection, managed email and SMS, and customer setup for SSO and SCIM. ([overview](https://better-auth.com/docs/infrastructure/introduction))
- **Its prices** ([pricing](https://better-auth.com/pricing)):

  | Plan | Price | Audit events a month | Kept for | SSO and SCIM setup |
  | --- | --- | --- | --- | --- |
  | Starter | Free | 10,000 | 1 day | Not listed |
  | Pro | $20 a month | 20,000, then $0.0001 each | 7 days | One connection of each, then $50 a month per connection |
  | Enterprise | Custom | Custom | Custom | Included |

- **Vercel BotID:** one optional captcha choice needs Vercel. ([captcha](https://better-auth.com/docs/plugins/captcha))
- **Telemetry:** anonymous and off by default. ([telemetry](https://better-auth.com/docs/reference/telemetry))

## Security record and support

- In 2026 the project published advisories for SSO, SCIM, organisations and device approval. The most relevant are:
  - SSO: [server made to read internal URLs](https://github.com/better-auth/better-auth/security/advisories/GHSA-5rr4-8452-hf4v) (critical), [unproven domain claims](https://github.com/better-auth/better-auth/security/advisories/GHSA-8c5h-wx78-2cfg) (high) and [signing in as another provider's users](https://github.com/better-auth/better-auth/security/advisories/GHSA-mx9r-x6ww-qjw9) (high).
  - SCIM: [tokens could take over users](https://github.com/better-auth/better-auth/security/advisories/GHSA-rjg6-39jm-rgg4) (critical).
  - Organisations: [admins could invite an owner](https://github.com/better-auth/better-auth/security/advisories/GHSA-c85h-5mrr-mgx4) (medium).
  - Device approval: [any signed-in user could approve another person's request](https://github.com/better-auth/better-auth/security/advisories/GHSA-cq3f-vc6p-68fh) (high).
- The listed fixed versions for these are all at or below 1.7.16, so 1.7.32 includes them.
- The policy supports only the latest version. ([security policy](https://github.com/better-auth/better-auth/blob/main/SECURITY.md)) A 1.6 release did appear in November 2026, but that is not a promise.
- Releases are frequent: 1.7.17 to 1.7.32 came out between 4 November and 23 December 2026. ([releases](https://github.com/better-auth/better-auth/releases))
- Self-hosted customers who upgrade slowly will therefore run unsupported authentication code. In managed, we can patch at once; Vercel also says it added firewall protection for the November issues on its platform, which other hosts would not get. ([November release](https://better-auth.com/blog/security-release-2026-11-03))

## What I tested

I ran 1.7.32 with the organisation, SSO, SCIM and API key plugins on Node 24 and a plain local Postgres 17, with no hosted account:

- Migrations, sign-up, creating an organisation and issuing an organisation-owned key all worked.
- With default settings, 10 of 12 key checks passed, then the key was blocked for 24 hours.
- Creating a SCIM user succeeded but added no organisation member.
- A hook on the global `fetch` saw no outbound calls. That would not catch other kinds of network traffic.

## Not confirmed

- Behaviour on Neon, on Vercel or inside a container: not run.
- Real sign-ins with GitHub, Okta, Entra or another identity provider: not run.
- GitHub Enterprise Server through the generic OAuth plugin.
- What the paid "Enterprise" support offer includes. The [page](https://better-auth.com/enterprise) gives no service levels.
- The future of Better Auth Infrastructure under Vercel.

## Questions this raises

1. Which audit events do we record, how long are they kept, and are they in Community or only Enterprise?
2. How do self-hosted customers receive urgent authentication fixes, and which versions do we support?
3. How does a self-hosted orchestrator send invitations when it has no mail server?
4. Does each self-hosted customer create their own GitHub app, and must we support GitHub Enterprise Server?
5. What may a node's credential do, given that jobs on that node can read it?
