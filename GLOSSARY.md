# runintosh

Turns Macs into machines that run GitHub Actions jobs and coding agents, one at a time or as a group.

## Language

**Orchestrator**:
The service through which people see and manage the runners on several Macs.
_Avoid_: Control plane, server, dashboard

**Organisation**:
The people who share a set of nodes in an orchestrator. Every node connected to an orchestrator belongs to exactly one organisation, never to a person. It has no link to a GitHub organisation.
_Avoid_: Team, workspace, account; "organisation" alone where it could mean a GitHub organisation

**Role**:
What one person may see and do in one organisation: viewer, member, admin or owner, from least to most.
_Avoid_: Permission level; "owner" alone where it could mean the Mac's owner

**Agent**:
A coding agent, such as Claude Code, that does work in a sandbox.
_Avoid_: Using "agent" for runintosh itself or for the Mac it runs on; see **Node**

**Node**:
A Mac set up by runintosh. It works alone or connected to an orchestrator.
_Avoid_: Agent, host, machine, worker

**Runner**:
A GitHub Actions self-hosted runner. One node can have several.
_Avoid_: Worker, node

**Remote action**:
One of the fixed things an orchestrator may ask a node to do, such as pausing a runner.
_Avoid_: Command; "action" alone where it could mean a GitHub Action

**Remote control**:
The switch, set only on the Mac itself, for whether a node accepts remote actions. When it is off, the node only reports.
_Avoid_: Managed mode; "managed" describes an orchestrator we host

**Approved source**:
A repository or organisation that may run jobs on a node because someone added a runner for it on the Mac itself. For an organisation, this means its private repositories.
_Avoid_: Allowlist, trusted repo

**Community**:
The free, open source edition of the self-hosted orchestrator, with everything a team needs to run its own Macs.
_Avoid_: Free tier, open source version

**Enterprise**:
The paid edition of the self-hosted orchestrator. It adds what a larger company needs to control, or prove, what its people do.
_Avoid_: Pro, premium; using it for the managed service
