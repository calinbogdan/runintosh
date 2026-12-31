# runintosh

Turns Macs into machines that run GitHub Actions jobs and coding agents, one at a time or as a group.

## Language

**Orchestrator**:
The service through which people see and manage the runners on several Macs.
_Avoid_: Control plane, server, dashboard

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
One of the fixed things an orchestrator may ask a node to do, such as adding or pausing a runner.
_Avoid_: Command; "action" alone where it could mean a GitHub Action

**Remote control**:
The owner's switch, on the Mac itself, for whether a node accepts remote actions. When it is off, the node only reports.
_Avoid_: Managed mode; "managed" describes an orchestrator we host

**Approved source**:
A repository or organisation that the owner has allowed, on the Mac itself, to run jobs on that node. For an organisation, this means its private repositories.
_Avoid_: Allowlist, trusted repo

**Community**:
The free, open source edition of the self-hosted orchestrator, with everything a team needs to run its own Macs.
_Avoid_: Free tier, open source version

**Enterprise**:
The paid edition of the self-hosted orchestrator. It adds what a larger company needs to control, or prove, what its people do.
_Avoid_: Pro, premium; using it for the managed service
