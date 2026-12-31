# GitHub permissions needed to manage runners remotely

Research for [issue 20](https://github.com/calinbogdan/runintosh/issues/20). Checked 2026-12-31 against GitHub's docs, its OpenAPI description, and the source of runner v2.339.1. Nothing was registered or changed to test it. Points marked **Inference** follow from the sources but are not stated by them; [Unconfirmed](#unconfirmed) lists what the sources don't settle.

## Short answer

- **A GitHub App fits; an OAuth login fits poorly.** An App has its own identity, chosen repositories, one-hour tokens and one webhook for everything. An OAuth login needs `repo`, `admin:org` and `workflow`: full control of every repo and organisation that user administers.
- **Register runners on the organisation where possible.** That needs only the "Self-hosted runners" organisation permission. Registering on a repository needs "Administration: write", which also allows deleting the repository.
- **Opening workflow pull requests is the other expensive permission.** It needs write access to code and workflow files. It could be kept out of the main App.
- **GitHub has no webhook for a runner going online or offline, and no organisation-wide list of jobs.** Runner state must be polled or come from the node; jobs come from webhooks.
- **A self-hosted orchestrator can create its own App in a few clicks** through GitHub's manifest flow. On GitHub Enterprise Server that is the only way.

## Permissions by task

"IAT" is an App installation token, "UAT" a user token issued through an App. Every endpoint below accepts both ([permissions reference][perms]). OAuth scopes come from the [runner API reference][runners-api].

| Task | App, organisation runner | App, repository runner | OAuth, organisation | OAuth, repository |
| --- | --- | --- | --- | --- |
| List runners, see online/busy | Self-hosted runners: read | Administration: read | `admin:org` (and `repo` if private) | `repo` |
| Create registration, removal or JIT tokens | Self-hosted runners: write | Administration: write | same | `repo` |
| Remove a runner, change its labels | Self-hosted runners: write | Administration: write | same | `repo` |
| Manage runner groups | Self-hosted runners: write | none exist | `admin:org` | none exist |
| List runs, jobs and logs | Actions: read (repository permission) | Actions: read | `repo` for private repos | `repo` |
| Receive job webhooks | Actions: read | Actions: read | `admin:org_hook` | `repo` or `write:repo_hook` |
| Read repo name and visibility | Metadata: read | Metadata: read | `repo` for private repos | `repo` |
| Read workflow files | Contents: read | Contents: read | `repo` | `repo` |
| Open a workflow pull request | Contents, Workflows and Pull requests: write | same | `repo` and `workflow` | `repo` and `workflow` |

Manifest names: `organization_self_hosted_runners`, `administration`, `actions`, `metadata`, `contents`, `workflows`, `pull_requests` ([OpenAPI, `app-permissions`][openapi]).

- **OAuth also needs the person to be an admin** of the organisation or repo ([runner API][runners-api]). A user token from an App is limited to what both the user and the App may do; an installation token depends only on the App ([choosing permissions][choose-perms]).
- **GitHub's own runner controller asks for the same.** Actions Runner Controller needs Metadata: read plus Self-hosted runners: write; Administration: write "is only required when configuring Actions Runner Controller to register at the repository scope" ([ARC authentication][arc]).
- **Enterprise-level runners can't be managed by an App** through this route ([ARC authentication][arc]). They need a token with `manage_runners:enterprise` ([runners reference][runners-ref]).

### Why the wide permissions matter

- **Administration: write** also covers deleting the repo, branch protection, deploy keys and collaborators ([permissions reference][perms]). There is no narrower repository permission for runners.
- **Actions: read** includes job logs and artifact listings, not just job status ([permissions reference][perms]).
- **Contents: write** includes pushing branches, writing files and merging pull requests ([permissions reference][perms]). "Only through a pull request" would be a rule in our code, enforced by GitHub only where the repo has branch protection.
- **An App has one permission set for all its installations.** Adding a permission needs approval from each account, and does not apply until approved; removal is immediate ([modifying an App][modify-app]). **Inference:** one App serving both organisation and repository runners must ask every organisation for Administration too. Separate Apps avoid that.
- **Tokens can be narrowed below the App's permissions**, by repository (up to 500) and by permission, when each is created ([installation tokens][iat]). This limits a leaked token, not a leaked App private key.

### Opening the workflow pull request

The CLI today creates a tree, a commit and a branch, then opens the pull request, using the user's `gh` login with the `workflow` scope (`internal/setup/workflows.go`). An App can use the same calls:

- `git/trees`, `git/commits`: Contents: write
- `git/refs`: Contents: write, plus Workflows: write when workflow files change
- `pulls`: Pull requests: write

Source: [permissions reference][perms]; editing `.github/workflows` over Git also needs Workflows ([choosing permissions][choose-perms]).

Attribution differs. With a user token the user is the author, with the App's badge ([acting for a user][on-behalf]); with an installation token it is the App. Unlike the Actions `GITHUB_TOKEN`, an App token's pull requests start workflow runs without extra approval ([GITHUB_TOKEN][gh-token]).

Ways to keep these permissions out of the main App (**inference**): a second, optional App; the connected node's `gh` login, as today; or showing the user the edit to make. Using a user token does not help, because the App must still hold the permissions.

## GitHub App or OAuth login

| | GitHub App | OAuth login |
| --- | --- | --- |
| Acts as | Itself, or a user | A user only |
| Repositories | Those chosen at installation | All the user can reach |
| Survives that person leaving | Yes | No |
| Token life | Installation token 1 hour; user token 8 hours, refresh token 6 months | 8 hours with a 6-month refresh token, or no expiry for older apps |
| Webhooks | One, for every installation, removed with the App | One per repo or organisation, left behind when access ends |
| Learns that access changed | Yes, by webhook | No |
| Primary rate limit | Per installation, grows with size | Per user, shared with their other apps |
| Organisation approval | Owner installs | Owner approves; new organisations restrict OAuth apps by default |

Sources: [App and OAuth differences][diff], [installation tokens][iat], [user tokens][uat-refresh], [OAuth tokens][oauth], [OAuth restrictions][oauth-restrict], [rate limits][rate].

- **Long-lived user tokens are ending.** From 5 January 2027, newly registered GitHub Apps and OAuth apps on GitHub.com support only expiring user tokens ([OAuth tokens][oauth]). A background service on an OAuth login must refresh and store them safely.
- **Installation tokens changed format in 2026.** They can now be about 520 characters, not 40, so treat them as opaque ([changelog][token-format]).
- **An App can also provide sign-in.** Its user authorisation uses the same flow as an OAuth app ([differences][diff]), so a separate OAuth app is not needed just for login.

### Who can install the App

- **Organisation owners.** Repository admins can install an App only if it asks for no organisation permission and no Administration permission ([installing an App][install]). Every runner-managing App asks for one of those, so an owner is always needed.
- **Members can request it.** GitHub notifies the owner ([installing an App][install]).
- **Once installed, repository admins can add their own repos**, unless the owner restricts that ([installing an App][install]).

## Registration, JIT and removal

| Credential | Lifetime | Use |
| --- | --- | --- |
| App private key | Never expires | Signs a JWT of at most 10 minutes ([keys][keys], [JWT][jwt]) |
| Installation token | 1 hour | Orchestrator's API calls ([source][iat]) |
| Registration token | 1 hour | `config.sh`, for persistent or `--ephemeral` runners ([source][runners-api]) |
| Removal token | 1 hour | `config.sh remove` on the Mac ([source][runners-api]) |
| JIT configuration | Expiry not documented | One named runner, at most one job ([secure use][secure-use]) |
| Runner's own key | Until the registration goes | Created during setup and kept on the Mac ([runner auth design][runner-auth]) |

- **A node never needs our GitHub credentials.** The registration token is used only to register; afterwards the runner uses its own key pair ([runner auth design][runner-auth]). So the orchestrator can create a one-hour token and send only that. A running runner keeps working if the orchestrator is down (**inference**).
- **JIT suits one-job runners, not today's persistent ones.** The API creates the runner record and returns `encoded_jit_config`. The call must give a name, a runner group ID and 1 to 100 labels ([runner API][runners-api]). The configuration contains the runner's credentials, which the runner writes to disk ([`Runner.cs`][runner-cs]), so treat it as a secret. Each new job needs another API call, so the orchestrator would have to be up.
- **JIT does not clean the Mac.** GitHub warns that reusing hardware can expose data from earlier jobs ([secure use][secure-use]).
- **Idle runners disappear.** GitHub removes a runner not connected for more than 14 days, or 1 day if ephemeral. JIT runners that never run a job are also removed ([removing runners][remove]). A Mac switched off for two weeks must be registered again.
- **Removing through the API leaves the Mac to clean up.** `DELETE` forces removal from GitHub ([runner API][runners-api]). A listening runner that learns of this deletes its local configuration and stops ([`Runner.cs`][runner-cs]). `config.sh remove`, with a removal token, also uninstalls the service ([removing runners][remove]), so prefer it when the node is reachable.
- **GitHub has no pause.** Its documented way is to stop the runner application, which shows the runner as offline ([removing runners][remove]). Pausing is therefore an action on the node.
- **Little can be changed remotely.** The API can change labels and the runner's group. A single runner has only `GET` and `DELETE`, no rename ([OpenAPI][openapi]).
- **Old runner versions are refused.** From 29 September 2026, github.com blocks registration below v2.329.0 and stops jobs on runners below a higher, moving minimum ([changelog][min-version]). An API gives the end dates for a version ([runners reference][runners-ref]).
- **Limit:** 1,500 registrations per 5 minutes per repo or organisation, and 10,000 runners per group ([Actions limits][limits]).

### Scale sets, an alternative

GitHub's [scale set client][scaleset] is a Go module, in public preview, that supports macOS. It long-polls GitHub for jobs, so it needs no public webhook address, and starts JIT runners on demand. It accepts an App or a personal access token, works at repo, organisation or enterprise level, and supports Enterprise Server. It is built for single-job runners, a different model from today's persistent ones, and needs a process polling continuously.

## Seeing runners and jobs

### Webhooks

| Event | Use | App needs |
| --- | --- | --- |
| `workflow_job` | Job `queued`, `waiting`, `in_progress`, `completed` | Actions: read |
| `workflow_run` | The whole run's state | Actions: read |
| `installation`, `installation_repositories` | App installed, removed, suspended; repos added or removed | Sent to every App |
| `github_app_authorization` | A user withdrew access | Sent to every App |
| `repository` | Repo made public, renamed or deleted | Metadata: read |
| `pull_request` | Workflow pull request merged or closed | Pull requests: read |

Source: [webhook events][events].

- **`workflow_job` carries what the job view needs**: labels, times, result, steps, and the runner's ID, name and group once assigned ([OpenAPI][openapi]). It covers GitHub-hosted jobs too, which a savings comparison may want.
- **No event covers runners.** None of the 278 webhook definitions in the [OpenAPI description][openapi] concerns a self-hosted runner. Online, offline and busy come from polling, or from the node itself.
- **Delivery is not guaranteed.** The receiver has 10 seconds to answer, and GitHub does not retry ([failed deliveries][failed]). Missed deliveries can be requested again for 3 days ([redelivery][redeliver]). Plan a periodic catch-up through the API.
- **The orchestrator must be reachable from GitHub**, or sit behind a proxy that is ([private systems][private]). GitHub publishes its sending addresses at `/meta`. A self-hosted orchestrator on a private network must poll instead.

### Polling

- **Runners:** one call lists an organisation's runners. For repository runners it is one call per repo.
- **Jobs:** there is no organisation-wide endpoint. List each repo's runs, then each run's jobs ([OpenAPI][openapi]).

### Rate limits

| Token | Requests per hour |
| --- | --- |
| Installation | 5,000, plus 50 per repo over 20 and 50 per user over 20, up to 12,500 |
| Installation, Enterprise Cloud organisation | 15,000 |
| User token, OAuth or App | 5,000, shared across all that user's apps |

- **Secondary limits also apply:** 100 requests at once; 900 points a minute per endpoint, where a read costs 1 and a write 5; and about 80 content-creating requests a minute.
- **Unchanged answers are free.** A conditional request answered `304` does not count against the primary limit ([best practices][rest-best]).

Source, except where noted: [rate limits][rate].

For scale: listing one organisation's runners every minute (up to 100 per page) costs 60 requests an hour. Checking 50 repos every minute costs 3,000 before looking at a single job. For the first customer, webhooks plus a slow catch-up stay far below the limit.

## Organisation or repository runners

- **Organisation runners serve many repos**; repository runners serve one ([self-hosted runners][concept]). A small team sharing Macs across repos matches the first. A repository runner needs a separate registration per repo.
- **Personal accounts have only repository runners**, because the levels are repository, organisation and enterprise ([self-hosted runners][concept]). Managing those remotely needs Administration: write.
- **An owner can forbid repository runners**, entirely or except for chosen repos. Existing ones show as "Disabled" and get no new jobs ([organisation settings][org-settings]). Reading that setting needs the organisation's Administration: read ([permissions reference][perms]).

### Runner groups and plans

- **Groups decide which repos may use a runner.** Every organisation has a default group, and new runners join it unless told otherwise. By default only private repos can use a group ([managing access][groups]).
- **Free organisations can create groups.** GitHub extended them to all plans in [October 2024][groups-free]. The docs disagree with themselves: the page header lists Team and Free, while the body says "using the GitHub Team plan" ([managing access][groups]).
- **Limiting a group to certain workflows** is documented for [Enterprise Cloud][groups-ghec] and [Enterprise Server][groups-ghes], and missing from the Free and Team page.
- **The safety check changes.** Today the CLI checks one repo's visibility before registering. For an organisation runner, what matters is the group: check that `allows_public_repositories` is false, and which repos it admits ([runner group API][groups-api]). A group's visibility defaults to `all` when created by API, so set it explicitly.

## An App for each self-hosted orchestrator

Sharing our managed App's private key with customers would let any of them act on every installation (**inference**), so each self-hosted orchestrator needs its own App.

**The manifest flow** ([source][manifest]):

1. The orchestrator sends the owner's browser to GitHub with a manifest: permissions, events, webhook address and return address.
2. The owner confirms the App's name.
3. GitHub returns a temporary code. The orchestrator exchanges it for the App ID, private key, webhook secret and client secret.
4. The owner installs the App.

- All three steps up to the exchange must finish within one hour ([source][manifest]).
- The customer owns the App. Make it private (`public: false`), so only the owning account can install it. A private App belongs to one account ([visibility][visibility]); serving several organisations needs a public App or one each.
- App names are unique across GitHub and at most 34 characters ([registering][register]), so the manifest should suggest something like "runintosh" plus the organisation's name.
- An account can own up to 100 Apps ([registering][register]).
- New versions that need new permissions can't change a customer's App through this flow. **Inference:** the owner must edit it by hand, so release notes and an in-app check are needed.

## GitHub Enterprise Server

- **Each server needs its own App.** Apps registered on github.com or on another server can't be installed. An organisation owner registers it from a manifest and installs it per organisation; there is no server-wide installation ([Apps for Enterprise Server][ghes-apps]).
- **Managed could serve it only if** the customer shares the App's credentials and lets our service through their firewall. GitHub describes that option and a self-hosted one ([Apps for Enterprise Server][ghes-apps]). Self-hosted looks the natural fit.
- **Addresses differ.** The API is at `https://HOSTNAME/api/v3`, and sign-in is under `https://HOSTNAME/login/oauth` ([Apps for Enterprise Server][ghes-apps]). Today's CLI is fixed to github.com (`GH_HOST=github.com` in `internal/github/github.go`).
- **Permissions are the same.** The runner and job endpoints need the same permissions in 3.23 as on github.com ([3.23 permissions][ghes-perms]). The runner version end-date endpoint is absent there.
- **Rate limits are off by default** and set by the administrator ([3.23 rate limits][ghes-rate]).
- **Runner updates are tighter:** with automatic updates off, 30 days, not 63 ([3.23 runners reference][ghes-runners]). The github.com minimum-version rule does not apply ([changelog][min-version]).
- **Tokens may not expire.** GitHub warns that a server may ignore `offline_access` and return no refresh token ([OAuth tokens][oauth]).
- **Versions vary.** 3.19 to 3.23 are supported today, 3.19 only until 6 January 2027, and each lasts about a year ([releases][ghes-releases]). Responses carry `x-github-enterprise-version` ([Apps for Enterprise Server][ghes-apps]).

## Options for the decision

| Option | Asks for | Trade-off |
| --- | --- | --- |
| A. Organisation App, no pull requests | Self-hosted runners: write; Actions, Metadata: read | Smallest request. No personal accounts. Workflow edits happen elsewhere |
| B. A plus workflow pull requests | A, plus Contents, Workflows, Pull requests: write | Complete, but can change code in every chosen repo |
| C. B plus repository runners | B, plus Administration: write | Covers personal accounts. Can delete repos |
| D. OAuth login | `repo`, `admin:org`, `workflow` | Quick to build. Broadest access, tied to one person |

**Recommendation:** start with A and offer workflow pull requests as a separate, optional step. Add Contents: read if the orchestrator should show which jobs could move. Consider a separate App for personal accounts if they matter. The decision belongs to a later ticket.

## Unconfirmed

- Whether one registration token can register several runners within its hour. The docs state only the expiry.
- How long an unused JIT configuration stays valid. The docs say unused JIT runners are removed, without a time.
- What happens to a running job when its runner is deleted. The API lists a `422` response without saying when it occurs.
- Whether a manifest with no webhook address is accepted, for a self-hosted orchestrator that only polls. `hook_attributes` is not marked required, but its `url` is. `active: false` is documented.
- The exact registration address for manifests on Enterprise Server. The 3.23 page still shows github.com addresses; `https://HOSTNAME/organizations/ORG/settings/apps/new` is the likely form.
- How an App that asks for organisation permissions behaves when installed on a personal account.
- None of the calls were run against a real App or runner.

[arc]: https://docs.github.com/en/actions/tutorials/use-actions-runner-controller/authenticate-to-the-api
[choose-perms]: https://docs.github.com/en/apps/creating-github-apps/registering-a-github-app/choosing-permissions-for-a-github-app
[concept]: https://docs.github.com/en/actions/concepts/runners/self-hosted-runners
[diff]: https://docs.github.com/en/apps/oauth-apps/building-oauth-apps/differences-between-github-apps-and-oauth-apps
[events]: https://docs.github.com/en/webhooks/webhook-events-and-payloads
[failed]: https://docs.github.com/en/webhooks/using-webhooks/handling-failed-webhook-deliveries
[gh-token]: https://docs.github.com/en/actions/concepts/security/github_token
[ghes-apps]: https://docs.github.com/en/apps/sharing-github-apps/making-your-github-app-available-for-github-enterprise-server
[ghes-perms]: https://docs.github.com/en/enterprise-server@3.23/rest/authentication/permissions-required-for-github-apps
[ghes-rate]: https://docs.github.com/en/enterprise-server@3.23/rest/using-the-rest-api/rate-limits-for-the-rest-api
[ghes-releases]: https://docs.github.com/en/enterprise-server@3.23/admin/all-releases
[ghes-runners]: https://docs.github.com/en/enterprise-server@3.23/actions/reference/runners/self-hosted-runners
[groups]: https://docs.github.com/en/actions/how-tos/manage-runners/self-hosted-runners/manage-access
[groups-api]: https://docs.github.com/en/rest/actions/self-hosted-runner-groups
[groups-free]: https://github.blog/changelog/2024-10-17-actions-runner-groups-now-available-for-organizations-on-free-plan/
[groups-ghec]: https://docs.github.com/en/enterprise-cloud@latest/actions/how-tos/manage-runners/self-hosted-runners/manage-access
[groups-ghes]: https://docs.github.com/en/enterprise-server@3.23/actions/how-tos/manage-runners/self-hosted-runners/manage-access
[iat]: https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/generating-an-installation-access-token-for-a-github-app
[install]: https://docs.github.com/en/apps/using-github-apps/installing-a-github-app-from-a-third-party
[jwt]: https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/generating-a-json-web-token-jwt-for-a-github-app
[keys]: https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/managing-private-keys-for-github-apps
[limits]: https://docs.github.com/en/actions/reference/limits
[manifest]: https://docs.github.com/en/apps/sharing-github-apps/registering-a-github-app-from-a-manifest
[min-version]: https://github.blog/changelog/2026-09-28-self-hosted-runner-version-enforcement-date-has-moved/
[modify-app]: https://docs.github.com/en/apps/maintaining-github-apps/modifying-a-github-app-registration
[oauth]: https://docs.github.com/en/apps/oauth-apps/building-oauth-apps/authorizing-oauth-apps
[oauth-restrict]: https://docs.github.com/en/organizations/managing-oauth-access-to-your-organizations-data/about-oauth-app-access-restrictions
[on-behalf]: https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/authenticating-with-a-github-app-on-behalf-of-a-user
[openapi]: https://github.com/github/rest-api-description/blob/f6e4f83cce295bae027f1e53bb6d36c97c945f5e/descriptions/api.github.com/api.github.com.json
[org-settings]: https://docs.github.com/en/organizations/managing-organization-settings/disabling-or-limiting-github-actions-for-your-organization
[perms]: https://docs.github.com/en/rest/authentication/permissions-required-for-github-apps
[private]: https://docs.github.com/en/webhooks/using-webhooks/delivering-webhooks-to-private-systems
[rate]: https://docs.github.com/en/rest/using-the-rest-api/rate-limits-for-the-rest-api
[redeliver]: https://docs.github.com/en/webhooks/testing-and-troubleshooting-webhooks/redelivering-webhooks
[register]: https://docs.github.com/en/apps/creating-github-apps/registering-a-github-app/registering-a-github-app
[remove]: https://docs.github.com/en/actions/how-tos/manage-runners/self-hosted-runners/remove-runners
[rest-best]: https://docs.github.com/en/rest/using-the-rest-api/best-practices-for-using-the-rest-api
[runner-auth]: https://github.com/actions/runner/blob/v2.339.1/docs/design/auth.md
[runner-cs]: https://github.com/actions/runner/blob/v2.339.1/src/Runner.Listener/Runner.cs
[runners-api]: https://docs.github.com/en/rest/actions/self-hosted-runners
[runners-ref]: https://docs.github.com/en/actions/reference/runners/self-hosted-runners
[scaleset]: https://github.com/actions/scaleset
[secure-use]: https://docs.github.com/en/actions/reference/security/secure-use
[token-format]: https://github.blog/changelog/2026-05-15-github-app-installation-tokens-per-request-override-header/
[uat-refresh]: https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/refreshing-user-access-tokens
[visibility]: https://docs.github.com/en/apps/creating-github-apps/registering-a-github-app/making-a-github-app-public-or-private
